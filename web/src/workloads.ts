import { plot, stamp, type Sample } from "./history";
import { sections } from "./security";

type Limit = number | "max" | null;
type Point = { observed_at: string; current_bytes: number; max_bytes: Limit };
type State = { alias: string; state: string; restarts: number | null };
export type Workloads = {
  freshness: "fresh" | "stale" | "missing";
  memory_at: string | null;
  warning: boolean;
  items: Point[];
  latest: null | {
    observed_at: string;
    memory: null | {
      current_bytes: number | null;
      max_bytes: Limit;
      high_bytes: Limit;
      swap_current_bytes: number | null;
      some_avg10: number | null;
      full_avg10: number | null;
      oom_kill_delta: number | null;
    };
    docker: string;
    services: State[] | null;
    containers: State[] | null;
  };
};

const gib = (n: number) => n / 2 ** 30;
const amount = (n: Limit | undefined) =>
  n === "max"
    ? "Unlimited"
    : n == null
      ? "Unavailable"
      : gib(n).toFixed(2) + " GiB";
const psi = (n: number | null | undefined) =>
  n == null ? "Unavailable" : n.toFixed(2) + "%";

export function renderWorkloads(
  data: Workloads,
  history: { from: string; to: string; items: Sample[] },
  host: Sample | null,
  now: string,
) {
  const agent = data.latest,
    memory = agent?.memory;
  const sources = document.getElementById("sources")!;
  sources.replaceChildren();
  function card(label: string, value: string, detail: string) {
    const panel = document.createElement("article");
    panel.className = "panel";
    for (const [tag, text] of [
      ["h2", label],
      ["b", value],
      ["small", detail],
    ]) {
      const node = document.createElement(tag);
      node.textContent = text;
      panel.append(node);
    }
    sources.append(panel);
  }
  const age = (iso: string | null) =>
    iso
      ? Math.max(0, Math.floor((Date.parse(now) - Date.parse(iso)) / 60000)) +
        " min ago · " +
        stamp(iso)
      : "No readings received";
  card(
    "Host available",
    amount(host?.memory_available_bytes),
    "Total · " + amount(host?.memory_total_bytes),
  );
  card(
    data.freshness === "stale" ? "Agent used · Stale" : "Agent used",
    amount(memory?.current_bytes),
    age(data.memory_at),
  );
  card(
    "Agent maximum",
    amount(memory?.max_bytes),
    "High · " + amount(memory?.high_bytes),
  );

  const root = document.getElementById("checks")!;
  root.replaceChildren();
  const section = sections(root);
  const status = section("Agent · Advisory");
  status("Collector", data.freshness, age(agent?.observed_at ?? null));
  status(
    "Memory alert",
    data.warning ? "warning" : "No open warning",
    "New OOM kills · " + (memory?.oom_kill_delta ?? "Unavailable"),
  );
  status(
    "Pressure · 10 s",
    "Some " + psi(memory?.some_avg10),
    "Full " + psi(memory?.full_avg10),
  );
  status("Swap used", amount(memory?.swap_current_bytes), "Last observation");
  const workloads = section("User services and rootless Docker");
  const fresh = data.freshness === "fresh";
  const rows = (kind: string, states: State[] | null | undefined) => {
    for (const item of states ?? [])
      workloads(
        kind + " · " + item.alias,
        item.state,
        "Restarts · " + (item.restarts ?? "Unavailable"),
      );
  };
  if (fresh) rows("Service", agent?.services);
  workloads(
    "Docker",
    fresh ? (agent?.docker ?? "unknown") : "unknown",
    fresh
      ? "Rootless engine"
      : data.freshness === "stale"
        ? "Stale agent data"
        : "No agent data",
  );
  if (fresh) rows("Container", agent?.containers);

  const step = 300000,
    min = Date.parse(history.from),
    max = Date.parse(history.to);
  const slot = (iso: string) => Math.floor(Date.parse(iso) / step);
  const hosts = new Map(history.items.map((s) => [slot(s.observed_at), s]));
  const agents = new Map(data.items.map((s) => [slot(s.observed_at), s]));
  const points = [];
  for (let i = Math.floor(min / step); i * step < max; i++) {
    const h = hosts.get(i),
      a = agents.get(i);
    points.push({
      x: Math.max(min, i * step),
      readings: [
        h ? gib(h.memory_total_bytes - h.memory_available_bytes) : null,
        a ? gib(a.current_bytes) : null,
        typeof a?.max_bytes === "number" ? gib(a.max_bytes) : null,
      ],
    });
  }
  document.getElementById("coverage")!.textContent =
    hosts.size + " host · " + agents.size + " agent readings";
  plot(points, ["Host used", "Agent used", "Agent maximum"], " GiB", min, max);
}
