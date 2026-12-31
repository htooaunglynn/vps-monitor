import { stamp } from "./history";

type Run = {
  scheduled_at: string;
  started_at: string;
  finished_at: string;
  exit_status: number;
  findings: number;
  fixes_available: number;
  complete: boolean;
  error_category: string;
  packages?: { name: string; fix_available: boolean }[];
};
type Job = {
  source: string;
  state: string;
  scheduled_at: string;
  next_at: string;
  latest?: Run;
  overdue: boolean;
  enabled?: boolean;
};
export type Security = {
  health: string;
  complete: boolean;
  checked_at: string | null;
  services: { name: string; state: string }[];
  jobs: Job[];
  daily: { title: string; text: string }[];
};
export function renderSecurity(data: Security, maintenance: boolean) {
  const root = document.getElementById("checks")!;
  root.replaceChildren();
  const section = sections(root);
  if (maintenance) {
    const jobs = section("Scheduled jobs · Myanmar time");
    for (const j of data.jobs) {
      const r = j.latest;
      jobs(
        j.source,
        j.state +
          (j.overdue && j.state !== "overdue" ? " · overdue" : "") +
          (j.enabled === false ? " · timer disabled" : ""),
        "Due " + stamp(j.scheduled_at) + " · Next " + stamp(j.next_at),
      );
      if (r)
        jobs(
          "Last result · " + stamp(r.scheduled_at),
          "Exit " +
            r.exit_status +
            " · " +
            (r.complete ? "complete" : "incomplete") +
            " · " +
            r.error_category,
          "Started " +
            stamp(r.started_at) +
            " · Finished " +
            stamp(r.finished_at),
        );
    }
    const daily = section("Daily report preview");
    for (const s of data.daily) daily(s.title, "", s.text);
    return;
  }
  const checks = section("Service checks");
  for (const s of data.services)
    checks(
      s.name,
      s.state,
      data.checked_at
        ? "Checked " + stamp(data.checked_at)
        : "Waiting for first sample",
    );
  const scan = section("Malware scan");
  const audit = section("Vulnerability audit");
  for (const j of data.jobs) {
    const r = j.latest;
    if (j.source === "vps-malware-scan") {
      scan(
        "Scanner",
        j.state,
        r ? "Last result · " + stamp(r.finished_at) : "No result",
      );
      if (r)
        scan(
          r.findings + " detections",
          r.complete ? "Complete" : "Incomplete",
          "Error category · " + r.error_category,
        );
    }
    if (j.source === "vps-vulnerability-audit") {
      audit(
        "Packages",
        j.state,
        r ? "Last result · " + stamp(r.finished_at) : "No result",
      );
      if (r) {
        audit(
          r.findings + " affected",
          "Fixes available · " + r.fixes_available,
          r.complete ? "Complete" : "Incomplete",
        );
        if (r.findings && !r.packages?.length)
          audit("Package details", "Unavailable", "");
        for (const p of r.packages ?? [])
          audit(
            p.name,
            p.fix_available ? "Fix available" : "No fix available",
            "",
          );
      }
    }
  }
}

export function sections(root: HTMLElement) {
  return function section(title: string) {
    const panel = document.createElement("section");
    panel.className = "panel records";
    const h = document.createElement("h2");
    h.textContent = title;
    panel.append(h);
    root.append(panel);
    return (label: string, state: string, detail: string) => {
      const row = document.createElement("div");
      row.className = "record";
      if (!state) row.classList.add("summary-row");
      if (
        [
          "inactive",
          "stale",
          "exited",
          "failed",
          "overdue",
          "warning",
          "unknown",
          "unavailable",
        ].includes(state)
      )
        row.classList.add("attention");
      for (const text of [label, state, detail]) {
        const span = document.createElement("span");
        span.textContent = text;
        row.append(span);
      }
      panel.append(row);
    };
  };
}
