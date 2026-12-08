import { formatBytes } from "./types";
// A device's past week as a grid: a row for each day, a column for each ten
// minutes. Lit where it was heard, dim where Wirewake was listening and heard
// nothing, and empty where Wirewake was not running, which says nothing either way.
type Runs = [number, number][];
export interface Presence { slot: number; now: number; heard: Runs; listened: Runs; usage?: [number, number][] }

const COLUMNS = 144; // ten minutes each
const DAYS = 7;
const NS = "http://www.w3.org/2000/svg";
const REFRESH = 60_000;

const covers = (runs: Runs, n: number) => {
  let lo = 0, hi = runs.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (runs[mid][1] < n) lo = mid + 1;
    else if (runs[mid][0] > n) hi = mid - 1;
    else return true;
  }
  return false;
};

const clock = (t: number) => new Date(t * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

// The start of each of the last seven local days, oldest first.
function days(now: number): number[] {
  const out: number[] = [];
  for (let i = DAYS - 1; i >= 0; i--) {
    const d = new Date(now * 1000);
    d.setHours(0, 0, 0, 0);
    d.setDate(d.getDate() - i);
    out.push(d.getTime() / 1000);
  }
  return out;
}

type State = "heard" | "quiet" | "unwatched" | "future";

function stateAt(p: Presence, t: number): State {
  if (t > p.now) return "future";
  const n = Math.floor(t / p.slot);
  return covers(p.heard, n) ? "heard" : covers(p.listened, n) ? "quiet" : "unwatched";
}

const rect = (x: number, y: number, w: number, cls: string) => {
  const r = document.createElementNS(NS, "rect");
  r.setAttribute("x", String(x));
  r.setAttribute("y", String(y));
  r.setAttribute("width", String(w));
  r.setAttribute("height", "7");
  r.setAttribute("class", cls);
  return r;
};

function build(p: Presence): HTMLElement {
  const box = document.createElement("div");
  box.className = "week";
  const starts = days(p.now);
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", `0 0 ${COLUMNS} ${DAYS * 9}`);
  svg.setAttribute("preserveAspectRatio", "none");
  svg.setAttribute("role", "img");
  let heardDays = 0, listenedDays = 0;
  starts.forEach((start, row) => {
    let any = false, listening = false;
    // Runs of equal state are drawn as one bar.
    for (let c = 0; c < COLUMNS; ) {
      const st = stateAt(p, start + c * p.slot);
      let end = c + 1;
      while (end < COLUMNS && stateAt(p, start + end * p.slot) === st) end++;
      if (st !== "future") svg.append(rect(c, row * 9 + 1, end - c, st));
      if (st === "heard") any = listening = true;
      else if (st === "quiet") listening = true;
      c = end;
    }
    heardDays += any ? 1 : 0;
    listenedDays += listening ? 1 : 0;
  });
  const side = document.createElement("div"), caption = document.createElement("div");
  side.className = "daynames";
  for (const s of starts) {
    const d = document.createElement("span");
    d.textContent = new Date(s * 1000).toLocaleDateString([], { weekday: "narrow" });
    side.append(d);
  }
  const hours = document.createElement("div");
  hours.className = "hours";
  for (const [i, h] of ["0", "6", "12", "18"].entries()) {
    const label = Object.assign(document.createElement("span"), { textContent: h });
    label.style.left = `${i * 25}%`;
    hours.append(label);
  }
  caption.className = "caption muted small";
  const summary = listenedDays
    ? `Heard on ${heardDays} of the ${listenedDays} ${listenedDays === 1 ? "day" : "days"} Wirewake was listening.`
    : "Wirewake has not been listening long enough to say.";
  caption.textContent = summary;
  svg.setAttribute("aria-label", `Past week. ${summary}`);
  svg.onpointermove = (e) => {
    const r = svg.getBoundingClientRect();
    const row = Math.min(DAYS - 1, Math.max(0, Math.floor(((e.clientY - r.top) / r.height) * DAYS)));
    const col = Math.min(COLUMNS - 1, Math.max(0, Math.floor(((e.clientX - r.left) / r.width) * COLUMNS)));
    const t = starts[row] + col * p.slot;
    const st = stateAt(p, t);
    const day = new Date(t * 1000).toLocaleDateString([], { weekday: "short" });
    caption.textContent = st === "future" ? summary
      : `${day} ${clock(t)} · ${st === "heard" ? "heard" : st === "quiet" ? "not heard" : "Wirewake was not listening"}`;
  };
  svg.onpointerleave = () => (caption.textContent = summary);
  const grid = document.createElement("div");
  grid.className = "weekgrid";
  const gap = document.createElement("span");
  grid.append(side, svg, gap, hours);
  box.append(grid, caption);
  return box;
}

// Traffic by the hour over the last week: one bar for each hour, the tallest
// filling the height. An hour with nothing is left empty.
function usageChart(p: Presence): HTMLElement | null {
  const rows = p.usage ?? [];
  if (!rows.length) return null;
  const HOURS = DAYS * 24;
  const nowHour = Math.floor(p.now / 3600);
  const byHour = new Map(rows);
  let max = 0, total = 0;
  for (let i = 0; i < HOURS; i++) {
    const v = byHour.get(nowHour - HOURS + 1 + i) ?? 0;
    max = Math.max(max, v);
    total += v;
  }
  if (!max) return null;
  const box = document.createElement("div");
  box.className = "usage";
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", `0 0 ${HOURS} 30`);
  svg.setAttribute("preserveAspectRatio", "none");
  svg.setAttribute("role", "img");
  for (let i = 0; i < HOURS; i++) {
    const v = byHour.get(nowHour - HOURS + 1 + i) ?? 0;
    if (!v) continue;
    const h = Math.max(1, (v / max) * 30);
    const r = rect(i, 30 - h, 1, "bar");
    r.setAttribute("height", String(h));
    svg.append(r);
  }
  const caption = document.createElement("div");
  caption.className = "caption muted small";
  const summary = `${formatBytes(total)} this week · busiest hour ${formatBytes(max)}`;
  caption.textContent = summary;
  svg.setAttribute("aria-label", `Traffic by the hour, past week. ${summary}`);
  svg.onpointermove = (e) => {
    const r = svg.getBoundingClientRect();
    const i = Math.min(HOURS - 1, Math.max(0, Math.floor(((e.clientX - r.left) / r.width) * HOURS)));
    const hour = nowHour - HOURS + 1 + i;
    const t = new Date(hour * 3600_000);
    caption.textContent = `${t.toLocaleDateString([], { weekday: "short" })} ${t.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })} · ${formatBytes(byHour.get(hour) ?? 0)}`;
  };
  svg.onpointerleave = () => (caption.textContent = summary);
  box.append(svg, caption);
  return box;
}

// Fetches each device's history when asked, and keeps it a minute.
export class Weeks {
  private cache = new Map<string, { at: number; data: Presence | null }>();
  private asking = new Set<string>();
  private drawn = new WeakMap<Element, number>(); // placeholder to the fetch it shows

  // Fills the placeholders under root, fetching what is missing or stale.
  sync(root: HTMLElement) {
    for (const spot of root.querySelectorAll<HTMLElement>(".presence[data-mac]")) {
      const mac = spot.dataset.mac!;
      const have = this.cache.get(mac);
      if (!have || Date.now() - have.at > REFRESH) void this.fetch(mac, root);
      if (have && this.drawn.get(spot) !== have.at) {
        this.drawn.set(spot, have.at);
        if (have.data) {
          spot.replaceChildren(Object.assign(document.createElement("h3"), { textContent: "Past week" }), build(have.data));
          const chart = usageChart(have.data);
          if (chart) spot.append(Object.assign(document.createElement("h3"), { textContent: "Traffic by the hour" }), chart);
        }
        else spot.replaceChildren();
      }
    }
  }

  private async fetch(mac: string, root: HTMLElement) {
    if (this.asking.has(mac)) return;
    this.asking.add(mac);
    let data: Presence | null = null;
    try {
      const r = await fetch(`/presence?mac=${encodeURIComponent(mac)}`);
      if (r.ok) data = (await r.json()) as Presence;
    } catch { /* leave it out */ }
    this.asking.delete(mac);
    this.cache.set(mac, { at: Date.now(), data });
    this.sync(root);
  }
}

export async function loadPresence(mac: string): Promise<Presence | null> {
  try {
    const r = await fetch(`/presence?mac=${encodeURIComponent(mac)}`);
    return r.ok ? ((await r.json()) as Presence) : null;
  } catch {
    return null;
  }
}

// On how many of the last seven days the device was heard.
export function daysHeard(p: Presence): number {
  return days(p.now).filter((start) => {
    for (let c = 0; c < COLUMNS; c++) if (stateAt(p, start + c * p.slot) === "heard") return true;
    return false;
  }).length;
}
