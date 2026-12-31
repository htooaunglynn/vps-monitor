import {
  Chart,
  LineController,
  LinearScale,
  PointElement,
  LineElement,
  Tooltip,
} from "chart.js";
Chart.register(LineController, LinearScale, PointElement, LineElement, Tooltip);
export type Sample = {
  observed_at: string;
  cpu_percent: number;
  swap_used_bytes?: number;
  rx_bytes_per_second?: number;
  tx_bytes_per_second?: number;
  memory_total_bytes: number;
  memory_available_bytes: number;
  disk_used_bytes: number;
  disk_available_bytes: number;
};
const timeZone = "Asia/Yangon";
const date = new Intl.DateTimeFormat("en-GB", {
  timeZone,
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});
export const stamp = (iso: string) => date.format(new Date(iso)) + " MMT";
const amount = (bytes: number) => (bytes / 2 ** 30).toFixed(2) + " GiB";
const pct = (n: number) => n.toFixed(1) + "%";
const values = (s: Sample) => [
  s.cpu_percent,
  (100 * (s.memory_total_bytes - s.memory_available_bytes)) /
    s.memory_total_bytes,
  (100 * s.disk_used_bytes) / (s.disk_used_bytes + s.disk_available_bytes),
];

export function cards(s: Sample | null) {
  const details = s
    ? [
        "1 second sample",
        amount(s.memory_total_bytes - s.memory_available_bytes) +
          " of " +
          amount(s.memory_total_bytes),
        amount(s.disk_used_bytes) +
          " of " +
          amount(s.disk_used_bytes + s.disk_available_bytes),
      ]
    : [];
  document.querySelectorAll("article").forEach((article, i) => {
    const meter = article.querySelector("meter")!;
    meter.hidden = !s;
    if (s) meter.value = values(s)[i];
    article.querySelector("b")!.textContent = s ? pct(meter.value) : "—";
    article.querySelector("small")!.textContent = details[i] ?? "No reading";
  });
}
let chart: Chart | undefined;
export function clear() {
  chart?.destroy();
  chart = undefined;
}

export function draw(
  {
    from,
    to,
    items,
  }: {
    from: string;
    to: string;
    items: Sample[];
  },
  trend = "usage",
) {
  const usage = trend === "usage",
    swap = trend === "swap";
  const labels = usage
    ? ["CPU", "Memory", "Root disk"]
    : swap
      ? ["Swap used"]
      : ["Received", "Sent"];
  const unit = usage ? "%" : swap ? " MiB" : " B/s";
  const format = (n: number) => n.toFixed(1) + unit;
  const min = Date.parse(from),
    max = Date.parse(to),
    step = 300000;
  const slots = new Map(
    items.map((s) => [Math.floor(Date.parse(s.observed_at) / step), s]),
  );
  // Include partial edge slots for plotting. Count only fully elapsed slots as missed.
  const points: { x: number; readings: (number | null)[] | null }[] = [];
  const details = document.getElementById("samples");
  details?.replaceChildren();
  let gaps = 0;
  for (let i = Math.floor(min / step); i * step < max; i++) {
    const sample = slots.get(i);
    const full = i * step >= min && (i + 1) * step <= max;
    if (!sample && !full) continue;
    if (!sample) gaps++;
    const x = sample ? Date.parse(sample.observed_at) : i * step;
    const readings = !sample
      ? null
      : usage
        ? values(sample)
        : swap
          ? [
              sample.swap_used_bytes == null
                ? null
                : sample.swap_used_bytes / 2 ** 20,
            ]
          : [
              sample.rx_bytes_per_second ?? null,
              sample.tx_bytes_per_second ?? null,
            ];
    points.push({ x, readings });
    if (details) {
      const row = document.createElement("div");
      row.className = "record";
      row.textContent =
        stamp(new Date(x).toISOString()) +
        " · " +
        (readings
          ? readings
              .map(
                (n, i) =>
                  labels[i] + " " + (n == null ? "unavailable" : format(n)),
              )
              .join(" · ")
          : "Missing sample");
      details.prepend(row);
    }
  }
  document.getElementById("coverage")!.textContent =
    items.length + " samples · " + gaps + " missing";
  plot(points, labels, unit, min, max, usage);
}

export function plot(
  points: { x: number; readings: (number | null)[] | null }[],
  labels: string[],
  unit: string,
  min: number,
  max: number,
  usage = false,
) {
  const legend = document.querySelector(".legend")!;
  legend.replaceChildren(
    ...labels.map((name) => {
      const s = document.createElement("span");
      s.textContent = name + unit;
      return s;
    }),
  );
  const canvas = document.querySelector("canvas")!;
  canvas.setAttribute(
    "aria-label",
    labels.join(", ") + " over time in " + unit,
  );
  clear();
  const format = (n: number) => n.toFixed(2) + unit;
  const available = points.some((p) => p.readings?.some((n) => n != null));
  document.getElementById("empty")!.hidden = available;
  if (!available) return;
  const ticks = new Intl.DateTimeFormat(
    "en-GB",
    max - min > 86400000
      ? { timeZone, day: "numeric", month: "short" }
      : { timeZone, hour: "2-digit", minute: "2-digit" },
  );
  chart = new Chart(document.querySelector("canvas")!, {
    type: "line",
    data: {
      datasets: labels.map((label, i) => ({
        label,
        data: points.map((p) => ({ x: p.x, y: p.readings?.[i] ?? null })),
        borderColor: ["#66edbe", "#83b1ff", "#c3a1ff"][i],
        borderWidth: 2,
        spanGaps: false,
        pointRadius: (ctx: { dataIndex: number }) =>
          points.length <= 24 ||
          points[ctx.dataIndex - 1]?.readings?.[i] == null ||
          points[ctx.dataIndex + 1]?.readings?.[i] == null
            ? 2
            : 0,
      })),
    },
    options: {
      responsive: true,
      maintainAspectRatio: false,
      animation: false,
      parsing: false,
      interaction: { mode: "index", intersect: false },
      plugins: {
        tooltip: {
          callbacks: {
            title: (rows) => stamp(new Date(rows[0].parsed.x!).toISOString()),
            label: (c) => c.dataset.label + " " + format(c.parsed.y!),
          },
        },
      },
      scales: {
        x: {
          type: "linear",
          min,
          max,
          afterBuildTicks: (axis) => {
            const intervals = axis.width < 480 ? 3 : 7;
            axis.ticks = Array.from({ length: intervals + 1 }, (_, i) => ({
              value: min + ((max - min) * i) / intervals,
            }));
          },
          grid: { display: false },
          ticks: {
            color: "#9dabbc",
            autoSkip: false,
            maxRotation: 0,
            callback: (v) => ticks.format(Number(v)),
          },
        },
        y: {
          min: 0,
          max: usage ? 100 : undefined,
          grid: { color: "#26313e" },
          ticks: {
            color: "#9dabbc",
            stepSize: usage ? 25 : undefined,
            callback: (v) => v + unit,
          },
        },
      },
    },
  });
}
