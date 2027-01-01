import { test, expect, type Page } from "@playwright/test";

async function fixtures(page: Page, state = "stale") {
  const end = Date.parse("2026-01-01T12:00:00Z");
  const iso = (minutes: number) =>
    new Date(end - minutes * 60000).toISOString();
  const sample = (i: number) => ({
    cpu_percent: 25 + 15 * Math.sin(i / 5) + 9 * Math.sin(i / 17),
    memory_total_bytes: 8 * 2 ** 30,
    memory_available_bytes: (3 + Math.sin(i / 42)) * 2 ** 30,
    disk_used_bytes: 87 * 2 ** 30,
    disk_available_bytes: 13 * 2 ** 30,
    observed_at: iso(i),
  });
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const send = (json: unknown) =>
      route.fulfill({
        json,
        headers: { "Cache-Control": "private, no-store" },
      });
    if (url.pathname.endsWith("/session"))
      return send({
        expires_at: new Date(Date.now() + 3600000).toISOString(),
        csrf: "fixture",
      });
    if (url.pathname.endsWith("/overview")) {
      if (state === "offline") return route.abort();
      return send({
        server_id: "test-host",
        freshness: state,
        as_of: iso(0),
        latest: state === "missing" ? null : sample(20),
      });
    }
    if (url.pathname.endsWith("/metrics")) {
      const minutes = { "1h": 60, "24h": 1440, "7d": 10080 }[
        url.searchParams.get("range")!
      ]!;
      const items = [];
      if (state !== "missing")
        for (let i = minutes; i >= 20; i -= 5)
          if (i !== 35 && (i < 460 || i > 560)) items.push(sample(i));
      return send({ from: iso(minutes), to: iso(0), items });
    }
    return send({ items: [] });
  });
}

async function fits(page: Page) {
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
}
test("empty monitor and histories", async ({ page }) => {
  await fixtures(page, "missing");
  await page.goto("/overview/");
  await expect(page.getByText("No readings received")).toBeVisible();
  await expect(page.getByText("No reading", { exact: true })).toHaveCount(3);
  await expect(page.locator("#empty")).toBeVisible();
  await expect(page.locator("meter:visible")).toHaveCount(0);
  for (const [path, label] of [
    ["alerts", "No incidents recorded"],
    ["deliveries", "No deliveries recorded"],
  ]) {
    await page.goto("/" + path + "/");
    await expect(page.getByText(label)).toBeVisible();
  }
});
test("stale history, gaps, units and ranges", async ({ page }) => {
  await fixtures(page);
  await page.goto("/history/");
  await expect(page.locator("#age")).toContainText("20 min ago");
  await expect(page.getByText("Stale")).toBeVisible();
  await expect(page.getByText("87.00 GiB of 100.00 GiB")).toBeVisible();
  await expect(page.locator("canvas")).toBeVisible();
  await fits(page);
  if (process.env.VPS_MONITOR_SCREENSHOTS === "1") {
    await page.screenshot({
      fullPage: true,
      path: test.info().outputPath("desktop.png"),
    });
  }
  await page.getByRole("button", { name: "1h" }).click();
  await expect(page.locator("#coverage")).toHaveText("8 samples · 4 missing");
  await page.locator("summary").click();
  await expect(page.getByText(/Missing sample/)).toHaveCount(4);
  await page.getByRole("button", { name: "7d" }).click();
  await expect(page.locator("#coverage")).toHaveText(
    "1991 samples · 25 missing",
  );
});
test("expired session clears readings", async ({ page }) => {
  await fixtures(page);
  await page.goto("/overview/");
  await expect(page.locator("#private")).toBeVisible();
  await page.route("**/api/v1/overview", (route) =>
    route.fulfill({ status: 401 }),
  );
  await page.getByText("Refresh").click();
  await expect(page.getByText(/Your session ended/)).toBeVisible();
  await expect(page.getByText("test-host")).toHaveCount(0);
  await page.goBack();
  await expect(page.getByText("test-host")).toHaveCount(0);
});
test("connection failure stays private", async ({ page }) => {
  await fixtures(page, "offline");
  await page.goto("/overview/");
  await expect(page.getByText(/Could not load/)).toBeVisible();
  await expect(page.locator("#private")).toBeHidden();
});
test("narrow phone, rotation and keyboard", async ({ page }) => {
  await fixtures(page);
  for (const path of [
    "login",
    "invitation",
    "overview",
    "history",
    "alerts",
    "deliveries",
  ]) {
    await page.setViewportSize({ width: 320, height: 640 });
    const res = await page.goto("/" + path + "/");
    expect(res!.headers()["cache-control"]).toContain("no-store");
    if (!["login", "invitation"].includes(path))
      await expect(page.locator("#private")).toBeVisible();
    await fits(page);
    if (process.env.VPS_MONITOR_SCREENSHOTS === "1") {
      await page.screenshot({
        path: test.info().outputPath(path + ".png"),
        fullPage: true,
      });
    }
    await page.setViewportSize({ width: 667, height: 375 });
    await fits(page);
  }
  await page.keyboard.press("Tab");
  await expect(page.locator(".brand")).toBeFocused();
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/overview/);
});

test("private content stays hidden during loading and expires without a refresh", async ({
  page,
}) => {
  await page.clock.install();
  await fixtures(page);
  let release!: () => void;
  const waiting = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/v1/auth/session", async (route) => {
    await waiting;
    await route.fulfill({
      json: {
        expires_at: new Date(Date.now() + 15000).toISOString(),
        csrf: "test",
      },
    });
  });
  await page.goto("/overview/");
  await expect(page.getByText("Loading…")).toBeVisible();
  await expect(page.locator("#private")).toBeHidden();
  release();
  await expect(page.getByText("test-host")).toBeVisible();
  expect(
    await page.evaluate(async () => [
      localStorage.length,
      sessionStorage.length,
      (await caches.keys()).length,
      (await navigator.serviceWorker.getRegistrations()).length,
    ]),
  ).toEqual([0, 0, 0, 0]);
  await page.clock.fastForward(20000);
  await expect(page.getByText(/session ended/)).toBeVisible();
});

test("untrusted incident labels and delivery status are plain text", async ({
  page,
}) => {
  await fixtures(page);
  await page.route("**/api/v1/alerts?*", (r) =>
    r.fulfill({
      json: {
        items: [
          {
            id: 1,
            rule: "disk",
            subject: "<script>test</script>",
            peak_severity: "critical",
            last_value: 89,
            opened_at: "2026-01-01T12:00:00Z",
            resolved_at: null,
          },
        ],
      },
    }),
  );
  await page.route("**/api/v1/notifications/history?*", (r) =>
    r.fulfill({
      json: {
        items: [{ id: 5, state: "pending", attempts: 2, sent_at: null }],
      },
    }),
  );
  await page.goto("/alerts/");
  await expect(
    page.getByText(/Open · Peak critical · Last 89.0%/),
  ).toBeVisible();
  await expect(page.getByText(/<script>test/)).toBeVisible();
  await page.getByText("Deliveries").click();
  await expect(page.getByText("pending · 2 attempts")).toBeVisible();
});

test("missing security evidence stays unknown on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await fixtures(page, "missing");
  await page.route("**/api/v1/security", (r) =>
    r.fulfill({
      json: {
        health: "unknown",
        complete: false,
        checked_at: null,
        services: [{ name: "UFW", state: "unknown" }],
        jobs: [{ source: "vps-malware-scan", state: "unavailable" }],
        daily: [],
      },
    }),
  );
  await page.goto("/security/");
  await expect(page.getByText("Waiting for first sample")).toBeVisible();
  await expect(page.getByText("unavailable")).toBeVisible();
  await expect(page.getByText("No result")).toBeVisible();
  await fits(page);
});

test("workloads distinguish missing and stalled telemetry from Docker failure", async ({
  page,
}) => {
  await fixtures(page, "missing");
  await page.setViewportSize({ width: 320, height: 710 });
  let data: Record<string, unknown> = {
    latest: null,
    items: [],
    freshness: "missing",
    warning: false,
    memory_at: null,
  };
  await page.route("**/api/v1/workloads", (r) => r.fulfill({ json: data }));
  await page.goto("/workloads/");
  await expect(page.locator("#empty")).toBeVisible();
  await expect(page.getByText("No agent data")).toBeVisible();
  await fits(page);
  const observed_at = "2026-01-01T11:45:00Z";
  const memory = {
    current_bytes: 2 ** 30,
    max_bytes: "max",
    oom_kill_delta: 1,
  };
  const latest = {
    observed_at,
    memory,
    docker: "inactive",
    services: [],
    containers: [{ alias: "worker", state: "exited", restarts: 1 }],
  };
  data = {
    latest,
    items: [{ observed_at, ...memory }],
    freshness: "stale",
    warning: true,
    memory_at: observed_at,
  };
  await page.getByText("Refresh").click();
  await expect(page.getByText("Stale agent data")).toBeVisible();
  await expect(page.getByText("Unlimited", { exact: true })).toBeVisible();
  await expect(page.getByText("inactive", { exact: true })).toHaveCount(0);
  await expect(page.locator("#coverage")).toHaveText(
    "0 host · 1 agent readings",
  );
  await fits(page);
  data = {
    ...data,
    freshness: "fresh",
    latest: { ...latest, observed_at: "2026-01-01T12:00:00Z" },
  };
  await page.getByText("Refresh").click();
  await expect(page.getByText("inactive", { exact: true })).toBeVisible();
  await expect(page.getByText("Container · worker")).toBeVisible();
  await fits(page);
});
