import {
  startRegistration,
  startAuthentication,
} from "@simplewebauthn/browser";
import type {
  PublicKeyCredentialCreationOptionsJSON,
  PublicKeyCredentialRequestOptionsJSON,
} from "@simplewebauthn/browser";
import { draw, clear, type Sample, cards, stamp } from "./history";

import { renderWorkloads, type Workloads } from "./workloads";
import { renderSecurity, type Security } from "./security";
const page = document.body.dataset.page;
const el = (id: string) => document.getElementById(id)!;
const msg = (text: string) => {
  el("message").textContent = text;
};
const guest = page === "login" || page === "invitation";
let expired = false;
function expire() {
  expired = true;
  clear();
  el("private")?.remove();
  location.replace("/login/?expired");
}
async function api<T>(path: string, body?: unknown, csrf = ""): Promise<T> {
  const response = await fetch("/api/v1/" + path, {
    cache: "no-store",
    credentials: "same-origin",
    redirect: "error",
    signal: AbortSignal.timeout(9000),
    ...(body !== undefined
      ? {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
          body: JSON.stringify(body),
        }
      : {}),
  });
  if (!response.ok) {
    if (!guest && response.status === 401) expire();
    throw new Error(String(response.status));
  }
  return response.json();
}
async function access(e: SubmitEvent) {
  e.preventDefault();
  const invite = el("invite") as HTMLInputElement | null;
  const buttons = document.querySelectorAll<HTMLButtonElement>("#access button");
  const external = e.submitter?.id === "external";
  buttons.forEach((button) => (button.disabled = true));
  msg("Waiting for your passkey…");
  try {
    if (invite) {
      // Registration consumes the code at /begin, even if the OS prompt is cancelled.
      if (
        !external &&
        (await window.PublicKeyCredential?.isUserVerifyingPlatformAuthenticatorAvailable?.()
          .catch(() => undefined)) === false
      ) {
        msg("This browser can’t create a passkey on this device. Try Safari on Mac or use a phone or security key. Your code is still valid until it expires.");
        return;
      }
      const { publicKey } = await api<{
        publicKey: PublicKeyCredentialCreationOptionsJSON;
      }>("auth/register/begin", { invitation: invite.value });
      invite.value = "";
      const key = await startRegistration({
        optionsJSON: {
          ...publicKey,
          authenticatorSelection: {
            ...publicKey.authenticatorSelection,
            authenticatorAttachment: external ? "cross-platform" : "platform",
          },
          hints: external ? ["hybrid", "security-key"] : ["client-device"],
        },
      });
      const { id } = await api<{ id: string }>("auth/register/finish", key);
      el("access").hidden = true;
      msg(
        "Pending approval. Match this ID at the local console before signing in. " +
          id,
      );
    } else {
      const { publicKey } = await api<{
        publicKey: PublicKeyCredentialRequestOptionsJSON;
      }>("auth/login/begin", {});
      const key = await startAuthentication({ optionsJSON: publicKey });
      await api("auth/login/finish", key);
      location.replace("/overview/");
    }
  } catch (error) {
    msg(
      error instanceof Error && error.message === "429"
        ? "Too many attempts. Try again in a minute."
        : invite
          ? "Registration failed. Request a new invitation and try again."
          : "Sign-in failed. Check your connection and use an approved passkey.",
    );
  } finally {
    buttons.forEach((button) => (button.disabled = false));
  }
}

type Overview = {
  server_id: string;
  as_of: string;
  latest: Sample | null;
  freshness: "fresh" | "missing" | "stale";
};
type Alert = {
  id: number;
  rule: string;
  subject: string;
  peak_severity: string;
  last_value: number;
  unit?: string;
  opened_at: string;
  resolved_at: string | null;
};
type Delivery = {
  id: number;
  state: string;
  attempts: number;
  sent_at: string | null;
};
let cursor = 0;
async function records() {
  const path = page === "alerts" ? "alerts" : "notifications/history";
  const { items } = await api<{ items: (Alert | Delivery)[] }>(
    path + "?limit=25" + (cursor ? "&before_id=" + cursor : ""),
  );
  const rows = el("rows");
  if (!cursor) rows.replaceChildren();
  if (!cursor && !items.length)
    rows.textContent =
      page === "alerts" ? "No incidents recorded" : "No deliveries recorded";
  for (const row of items) {
    const line = document.createElement("div");
    line.className = "record";
    const cells =
      "rule" in row
        ? [
            row.rule + " · " + row.subject,
            (row.resolved_at ? "Resolved" : "Open") +
              " · Peak " +
              row.peak_severity +
              (row.unit === "state"
                ? ""
                : " · Last " +
                  row.last_value.toFixed(1) +
                  (row.unit && row.unit !== "%" ? " " + row.unit : "%")),
            "Opened " +
              stamp(row.opened_at) +
              (row.resolved_at ? " · Closed " + stamp(row.resolved_at) : ""),
          ]
        : [
            "Delivery #" + row.id,
            row.state + " · " + row.attempts + " attempts",
            row.sent_at ? "Sent " + stamp(row.sent_at) : "No send time",
          ];
    for (const value of cells) {
      const cell = document.createElement("span");
      cell.textContent = value;
      line.append(cell);
    }
    rows.append(line);
    cursor = row.id;
  }
  el("more").hidden = items.length < 25;
}

let trend = "usage";
let range = "24h",
  csrf = "",
  busy = false,
  deadline = 0;
async function session() {
  const data = await api<{ csrf: string; expires_at: string }>("auth/session");
  csrf = data.csrf;
  window.clearTimeout(deadline);
  const remaining = Date.parse(data.expires_at) - Date.now();
  if (!(remaining > 0)) {
    expire();
    throw new Error("expired");
  }
  deadline = window.setTimeout(expire, remaining);
}
async function load(more = false) {
  if (busy || expired) return;
  busy = true;
  msg("Loading…");
  try {
    await session();
    if (more) {
      await records();
    } else {
      const info = await api<Overview>("overview");
      el("server").textContent = info.server_id;
      const badge = el("freshness");
      badge.dataset.state = info.freshness;
      badge.textContent = {
        fresh: "Fresh",
        stale: "Stale",
        missing: "No data",
      }[info.freshness];
      if (info.latest) {
        const minutes = Math.max(
          0,
          Math.floor(
            (Date.parse(info.as_of) - Date.parse(info.latest.observed_at)) /
              60000,
          ),
        );
        el("age").textContent =
          "Last sample " +
          (minutes ? minutes + " min ago" : "just now") +
          " · " +
          stamp(info.latest.observed_at);
      } else el("age").textContent = "No readings received";
      if (page === "history" || page === "overview" || page === "workloads") {
        const history = await api<{
          from: string;
          to: string;
          items: Sample[];
        }>(
          "servers/" +
            encodeURIComponent(info.server_id) +
            "/metrics?range=" +
            range,
        );
        if (page === "workloads") {
          const data = await api<Workloads>("workloads");
          el("private").hidden = false;
          badge.textContent = "Host · " + badge.textContent;
          renderWorkloads(data, history, info.latest, info.as_of);
        } else {
          el("private").hidden = false;
          cards(info.latest);
          draw(history, trend);
        }
        document
          .querySelectorAll<HTMLElement>("[data-range]")
          .forEach((b) =>
            b.setAttribute("aria-pressed", String(b.dataset.range === range)),
          );
      } else if (page === "security" || page === "maintenance") {
        const data = await api<Security>("security");
        badge.textContent = data.health;
        badge.dataset.state = data.health === "healthy" ? "fresh" : "stale";
        el("age").textContent =
          (data.complete ? "Complete coverage" : "Incomplete coverage") +
          " · " +
          stamp(info.as_of);
        renderSecurity(data, page === "maintenance");
      } else {
        cursor = 0;
        await records();
      }
    }
    el("private").hidden = false;
    msg("");
  } catch {
    if (!expired) {
      el("private").hidden = true;
      msg("Could not load the monitor. Check your connection and refresh.");
    }
  } finally {
    busy = false;
  }
}

if (guest) {
  if (location.search === "?expired") msg("Your session ended. Sign in again.");
  document.querySelector("form")!.addEventListener("submit", access);
  window.addEventListener("pagehide", () => {
    document.querySelector("form")!.reset();
    msg("");
  });
} else {
  el("logout").onclick = async () => {
    el("private").hidden = true;
    try {
      if (!csrf) await session();
      await api("auth/logout", {}, csrf);
      location.replace("/login/");
    } catch {
      msg("Could not confirm sign-out. Try again.");
    }
  };
  const trends = document.querySelectorAll<HTMLButtonElement>("[data-trend]");
  trends.forEach(
    (b) =>
      (b.onclick = () => {
        if (busy) return;
        trend = b.dataset.trend!;
        trends.forEach((x) => x.setAttribute("aria-pressed", String(x === b)));
        load();
      }),
  );
  el("refresh").onclick = () => load();
  if (el("more")) el("more").onclick = () => load(true);
  document.querySelectorAll<HTMLButtonElement>("[data-range]").forEach(
    (b) =>
      (b.onclick = () => {
        if (!busy) {
          range = b.dataset.range!;
          load();
        }
      }),
  );
  window.addEventListener("pagehide", () => {
    clear();
    el("private")?.remove();
  });
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) location.reload();
  });
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      el("private")?.setAttribute("hidden", "");
    } else load();
  });
  window.setInterval(() => {
    if (!document.hidden) load();
  }, 60000);
  load();
}
