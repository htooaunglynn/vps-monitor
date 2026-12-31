import { test, expect } from "@playwright/test";
import { execFileSync } from "node:child_process";
import http from "node:http";

test("virtual passkey, local approval, private read and sign-out", async ({
  page,
}) => {
  const dir = "/tmp/vps-web-" + process.env.VPS_TEST_ID;
  function admin(...args: string[]) {
    return JSON.parse(
      execFileSync(dir + "/monitor", ["auth-test", dir, ...args], {
        encoding: "utf8",
        timeout: 4000,
      }),
    );
  }
  const client = await page.context().newCDPSession(page);
  await client.send("WebAuthn.enable");
  await client.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  // Keep the test HTTPS origin in Chromium and forward only to our local Go server.
  await page.route("https://monitor.test/**", async (route) => {
    const r = route.request();
    const headers = await r.allHeaders();
    const { pathname, search } = new URL(r.url());
    const path = pathname + search;
    const response = await new Promise<http.IncomingMessage>(
      (resolve, reject) => {
        const req = http.request(
          {
            host: "127.0.0.1",
            port: 8080,
            path,
            method: r.method(),
            headers: { ...headers, host: "monitor.test" },
          },
          resolve,
        );
        req.on("error", reject);
        req.end(r.postDataBuffer());
      },
    );
    const parts = [];
    for await (const chunk of response) parts.push(chunk);
    const outgoing: Record<string, string> = {};
    for (const [name, value] of Object.entries(response.headers)) {
      if (value !== undefined)
        outgoing[name] = Array.isArray(value) ? value.join("\n") : value;
    }
    await route.fulfill({
      status: response.statusCode!,
      headers: outgoing,
      body: Buffer.concat(parts),
    });
  });
  await page.goto("https://monitor.test/invitation/");
  await page.locator("#invite").fill(admin("invite").invitation);
  await page.getByRole("button", { name: "Create passkey" }).click();
  await expect(page.getByText(/Pending approval/)).toBeVisible();
  const id = admin("pending").keys[0].ID;
  expect((await page.locator("#message").innerText()).endsWith(id)).toBe(true);
  admin("approve", id);
  await page.getByText("Back to sign in").click();
  await page.getByRole("button", { name: "Sign in with passkey" }).click();
  await expect(page.getByText("fixture-host")).toBeVisible();
  for (const width of [1240, 375]) {
    await page.setViewportSize({ width, height: 820 });
    await page.getByRole("link", { name: "Workloads" }).click();
    await expect(page.getByText("Container · worker")).toBeVisible();
    await expect(page.locator("#coverage")).toHaveText(
      /28[78] host · 28[12] agent readings/,
    );
    await expect(page.locator(".legend")).toContainText("Agent maximum");
    await expect(page.getByText("warning", { exact: true })).toBeVisible();
    await expect(page.locator("#empty")).toBeHidden();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    await page.getByRole("link", { name: "Security" }).click();
    await expect(page.getByText("sample-lib")).toBeVisible();
    await expect(page.getByText("No fix available")).toBeVisible();
    await expect(page.getByText("Error category · decoder")).toBeVisible();
    await expect(page.getByText("inactive", { exact: true })).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    await page.getByRole("link", { name: "Maintenance" }).click();
    await expect(page.getByText("Daily report preview")).toBeVisible();
    await expect(
      page.getByText(/2 affected · fixes available 1/),
    ).toBeVisible();
    await expect(page.getByText(/sample-lib/)).toHaveCount(0);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    await page.getByRole("link", { name: "History" }).click();
    await expect(page.locator("#private")).toBeVisible();
    await page.getByRole("button", { name: "Swap" }).click();
    await expect(page.locator(".legend")).toContainText("MiB");
    await page.getByRole("button", { name: "Network" }).click();
    await expect(page.locator(".legend")).toContainText("B/s");
    await expect(page.locator("#empty")).toBeHidden();
    await page.getByRole("link", { name: "Alerts" }).click();
    await expect(page.getByText("memory pressure · Agent")).toBeVisible();
    await expect(page.getByText(/scanner error/)).toBeVisible();
    await expect(page.getByText(/sustained load/)).toBeVisible();
  }
  await page.getByText("Sign out").click();
  await expect(page).toHaveURL("https://monitor.test/login/");
  await page.goto("https://monitor.test/overview/");
  await expect(page.getByText(/session ended/)).toBeVisible();
});
