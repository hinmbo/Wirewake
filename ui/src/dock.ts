// The control room's data panel: sortable tables, a traffic graph and a feed of
// what changed. It records every snapshot so switching themes loses nothing.
import { roleIcon } from "./icons";
import type { Filters, Selection } from "./scene3d";
import { press } from "./press";
import { colorOf, formatBytes, hostTitle, included, narrowing, PRIVATE_MAC, shortOrg, roleName, protocolName, type Flow, type Host, type Snapshot } from "./types";

interface Column<T> { name: string; value: (row: T) => string | number; text?: (row: T) => string; num?: boolean }
interface Change { time: number; text: string; kind: "host" | "flow"; id: string; alert: boolean; device?: boolean }

const HISTORY = 200, ROWS = 60, CHANGES = 40;

function el<K extends keyof HTMLElementTagNameMap>(tag: K, text = "", className = ""): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  e.textContent = text; // names come from the network; never parse them
  e.className = className;
  return e;
}

class Table<T extends { id: string }> {
  readonly root = el("section", "", "pane");
  private body = el("tbody");
  private heads: HTMLTableCellElement[] = [];
  private title = el("h3");
  private sort: number;
  private descending = true;
  private rows: T[] = [];

  constructor(private name: string, private kind: "host" | "flow", private columns: Column<T>[], sort: number,
    select: (s: Selection) => void, private selected: () => Selection, private icon?: (row: T) => Element) {
    this.sort = sort;
    const table = el("table"), head = el("tr");
    columns.forEach((c, i) => {
      const th = el("th", "", c.num ? "num" : "");
      const button = el("button", c.name);
      button.onclick = () => {
        this.descending = this.sort === i ? !this.descending : !!c.num;
        this.sort = i;
        this.draw();
      };
      th.append(button);
      this.heads.push(th);
      head.append(th);
    });
    const thead = el("thead");
    thead.append(head);
    table.append(thead, this.body);
    const scroll = el("div", "", "scroll");
    scroll.append(table);
    this.root.append(this.title, scroll);
    // pointerdown beats the periodic redraw; click covers the keyboard.
    const pick = (e: Event) => {
      const tr = (e.target as HTMLElement).closest<HTMLElement>("tr[data-id]");
      if (tr) select({ kind: this.kind, id: tr.dataset.id! });
    };
    press(this.body, pick);
  }

  update(rows: T[]) {
    this.rows = rows;
    this.draw();
  }

  draw() {
    const column = this.columns[this.sort], sign = this.descending ? -1 : 1;
    const sorted = [...this.rows].sort((a, b) => {
      const x = column.value(a), y = column.value(b);
      const order = typeof x === "number" ? x - (y as number) : x.localeCompare(y as string, undefined, { numeric: true });
      return sign * order || a.id.localeCompare(b.id);
    });
    this.heads.forEach((th, i) => th.setAttribute("aria-sort", i !== this.sort ? "none" : this.descending ? "descending" : "ascending"));
    this.title.textContent = `${this.name} (${this.rows.length})`;
    const current = this.selected();
    const focused = (document.activeElement as HTMLElement | null)?.closest<HTMLElement>("tr[data-id]");
    const refocus = focused?.parentElement === this.body ? focused.dataset.id : undefined;
    this.body.replaceChildren(...sorted.slice(0, ROWS).map((row) => {
      const tr = el("tr", "", current?.kind === this.kind && current.id === row.id ? "selected" : "");
      tr.dataset.id = row.id;
      this.columns.forEach((c, i) => {
        const text = c.text ? c.text(row) : String(c.value(row));
        const td = el("td", i ? text : "", c.num ? "num" : "");
        if (!i) {
          const button = el("button", text);
          if (this.icon) button.prepend(this.icon(row));
          td.append(button);
        }
        td.title = text;
        tr.append(td);
      });
      return tr;
    }));
    if (refocus) this.body.querySelector<HTMLElement>(`tr[data-id="${CSS.escape(refocus)}"] button`)?.focus();
  }
}

type HostRow = Host & { peers: number };
type FlowRow = Flow & { from: string; to: string };

export class Dock {
  private hosts: Table<HostRow>;
  private flows: Table<FlowRow>;
  private graph = document.createElement("canvas");
  private graphTitle = el("h3", "Traffic");
  private feed = el("div", "", "scroll feed");
  private history: number[] = [];
  private changes: Change[] = [];
  private seenHosts = new Set<string>();
  private seenFlows = new Set<string>();
  private smooth = new Map<string, number>();
  private seenAlerts = new Set<number>();
  private spiked = new Map<string, number>();
  private epoch = -1;
  private time = 0;
  private drawnAt = 0;
  past = false; // tables and feed show an earlier moment

  constructor(root: HTMLElement, private filters: Filters, select: (s: Selection) => void, selected: () => Selection) {
    this.hosts = new Table<HostRow>("Hosts", "host", [
      { name: "Host", value: (h) => hostTitle({ ...h, org: undefined }) }, // owner has its own column
      { name: "Role / owner", value: (h) => h.org ? `${shortOrg(h.org)}${h.country ? ` (${h.country})` : ""}` : roleName(h.role_hint) },
      { name: "Peers", value: (h) => h.peers, num: true },
      { name: "Rate", value: (h) => h.bps, text: (h) => `${formatBytes(h.bps)}/s`, num: true },
      { name: "Total", value: (h) => h.bytes, text: (h) => formatBytes(h.bytes), num: true },
    ], 4, select, selected, (h) => roleIcon(h.role_hint));
    this.flows = new Table<FlowRow>("Conversations", "flow", [
      { name: "From", value: (f) => f.from },
      { name: "To", value: (f) => f.to },
      { name: "Service", value: (f) => protocolName(f.service ?? f.protocol) },
      { name: "Rate", value: (f) => f.bps, text: (f) => `${formatBytes(f.bps)}/s`, num: true },
      { name: "Total", value: (f) => f.bytes, text: (f) => formatBytes(f.bytes), num: true },
    ], 4, select, selected);
    const side = el("section", "", "pane");
    side.append(this.graphTitle, this.graph, el("h3", "Recent changes"), this.feed);
    press(this.feed, (e) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-id]");
      if (b) select({ kind: b.dataset.kind as "host" | "flow", id: b.dataset.id! });
    });
    root.append(this.hosts.root, this.flows.root, side);
  }

  record(s: Snapshot) {
    const first = s.epoch !== this.epoch;
    if (first) {
      this.epoch = s.epoch;
      this.history = [];
      this.changes = [];
      this.seenHosts.clear();
      this.seenFlows.clear();
      this.smooth.clear();
      this.spiked.clear();
      this.seenAlerts.clear();
    }
    if (!first && s.time === this.time) return;
    this.time = s.time;
    this.history.push(s.totals.bps);
    if (this.history.length > HISTORY) this.history.shift();
    const names = new Map(s.hosts.map((h) => [h.id, hostTitle(h)]));
    const add = (kind: "host" | "flow", id: string, text: string, alert = false) =>
      this.changes.unshift({ time: s.time, kind, id, text, alert });
    // What is already there when the page opens is not news.
    for (const h of s.hosts) {
      if (!this.seenHosts.has(h.id) && !first && !s.alerts.some((a) => a.host_id === h.id)) add("host", h.id, `New host ${hostTitle(h)}`);
      this.seenHosts.add(h.id);
      const usual = this.smooth.get(h.id) ?? h.bps;
      if (h.bps > 8000 && h.bps > usual * 2.5 && s.time - (this.spiked.get(h.id) ?? 0) > 5) {
        this.spiked.set(h.id, s.time);
        add("host", h.id, `Spike at ${hostTitle(h)}: ${formatBytes(h.bps)}/s`, true);
      }
      this.smooth.set(h.id, usual + (h.bps - usual) * 0.15);
    }
    for (const f of s.flows) {
      if (!this.seenFlows.has(f.id) && !first) {
        add("flow", f.id, `${names.get(f.src_node) ?? f.src_node} → ${names.get(f.dst_node) ?? f.dst_node} · ${protocolName(f.service ?? f.protocol)}`);
      }
      this.seenFlows.add(f.id);
    }
    // Added last so they head the feed. Unlike other entries, devices found
    // before the page opened are still listed.
    for (const a of s.alerts) {
      if (this.seenAlerts.has(a.id)) continue;
      this.seenAlerts.add(a.id);
      if (a.program) continue; // no host to point at; the banner and the history have it
      this.changes.unshift({ time: a.time, kind: "host", id: a.host_id, alert: false, device: true,
        text: `${a.away ? "Back:" : "New device"} ${names.get(a.host_id) ?? a.mac}${a.random ? ` · ${PRIVATE_MAC}` : ""}` });
    }
    this.changes.length = Math.min(this.changes.length, CHANGES);
  }

  // Redraws at a readable pace unless forced by a user action.
  render(s: Snapshot, force = false) {
    const now = performance.now();
    if (!force && now - this.drawnAt < 600) return;
    this.drawnAt = now;
    const found = new Set(s.hosts.filter((h) => !narrowing(this.filters) || included(h, this.filters)).map((h) => h.id));
    const names = new Map(s.hosts.map((h) => [h.id, hostTitle(h)]));
    const peers = new Map<string, Set<string>>();
    for (const f of s.flows) {
      for (const [a, b] of [[f.src_node, f.dst_node], [f.dst_node, f.src_node]]) {
        if (!peers.has(a)) peers.set(a, new Set());
        peers.get(a)!.add(b);
      }
    }
    this.hosts.update(s.hosts.filter((h) => found.has(h.id)).map((h) => ({ ...h, peers: peers.get(h.id)?.size ?? 0 })));
    this.flows.update(s.flows
      .filter((f) => !this.filters.hidden.has(f.category) && f.idle <= this.filters.maxIdle &&
        (found.has(f.src_node) || found.has(f.dst_node)))
      .map((f) => ({ ...f, from: names.get(f.src_node) ?? f.src_node, to: names.get(f.dst_node) ?? f.dst_node })));
    // Only what had happened by the moment shown.
    const changes = this.past ? this.changes.filter((c) => c.time <= s.time + 0.5) : this.changes;
    this.feed.replaceChildren(...(changes.length ? changes.map((c) => {
      const b = el("button", "", c.device ? "change device" : c.alert ? "change alert" : "change");
      b.dataset.kind = c.kind;
      b.dataset.id = c.id;
      const age = Math.max(0, Math.round(s.time - c.time));
      b.append(el("span", `${age}s`, "muted"), el("span", c.text));
      b.title = c.text;
      const flow = c.kind === "flow" && s.flows.find((f) => f.id === c.id);
      if (flow) b.style.borderLeftColor = colorOf(flow.category);
      return b;
    }) : [el("p", this.past ? "No changes recorded by then." : "Nothing new since this page opened.", "muted")]));
    this.plot();
  }

  private plot() {
    const c = this.graph, w = c.clientWidth, h = c.clientHeight, ratio = devicePixelRatio;
    if (!w || !h) return;
    c.width = w * ratio;
    c.height = h * ratio;
    const g = c.getContext("2d")!;
    g.scale(ratio, ratio);
    const peak = Math.max(1, ...this.history);
    this.graphTitle.textContent = `${this.past ? "Live traffic" : "Traffic"} · peak ${formatBytes(Math.max(0, ...this.history))}/s`;
    g.strokeStyle = "#30353d";
    for (const y of [0.5, h / 2, h - 0.5]) { g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke(); }
    g.strokeStyle = "#d7dae0";
    g.lineWidth = 1.5;
    g.beginPath();
    this.history.forEach((v, i) => {
      const x = w - (this.history.length - 1 - i) * (w / (HISTORY - 1)), y = h - 2 - (v / peak) * (h - 6);
      if (i) g.lineTo(x, y); else g.moveTo(x, y);
    });
    g.stroke();
  }
}
