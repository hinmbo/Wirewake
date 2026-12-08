// The flat map: the same layout seen from straight above, drawn on a 2D canvas
// with no lighting or glow, so it stays cheap and crisp.
import { flatten } from "./capture";
import { Layout, WAN_RADIUS, type Placed } from "./layout3d";
import type { Filters, Selection } from "./scene3d";
import { colorOf, hostTitle, included, narrowing, type Flow, type Host, type Snapshot } from "./types";

const INK = "#d7dae0", DIM = "#979eaa", LINE = "#30353d", ALERT = "#ffb020";

interface Node { host: Host; smooth: number; alertUntil: number }
interface Edge { flow: Flow; lane: number; reverse: boolean; path: [number, number][] }

export class FlatView {
  selection: Selection = null;
  private canvas = document.createElement("canvas");
  private g = this.canvas.getContext("2d")!;
  private layout = new Layout();
  private nodes = new Map<string, Node>();
  private edges = new Map<string, Edge>();
  private screen = new Map<string, [number, number]>();
  private epoch = -1;
  private zoom = 1;
  private pan: [number, number] = [0, 0];
  private raf = 0;
  private last = 0;

  constructor(container: HTMLElement, public filters: Filters, onSelect: (s: Selection) => void,
    private insets: () => { left: number; right: number; top: number; bottom: number }) {
    container.append(this.canvas);
    let from: [number, number] | null = null, moved = 0;
    this.canvas.addEventListener("pointerdown", (e) => {
      from = [e.clientX, e.clientY];
      moved = 0;
      this.canvas.setPointerCapture(e.pointerId);
    });
    this.canvas.addEventListener("pointermove", (e) => {
      if (!from) return;
      moved += Math.abs(e.clientX - from[0]) + Math.abs(e.clientY - from[1]);
      this.pan = [this.pan[0] + e.clientX - from[0], this.pan[1] + e.clientY - from[1]];
      from = [e.clientX, e.clientY];
    });
    this.canvas.addEventListener("pointerup", (e) => {
      from = null;
      if (moved <= 5) onSelect(this.pick(e.clientX, e.clientY));
    });
    this.canvas.addEventListener("wheel", (e) => {
      e.preventDefault();
      const next = Math.max(0.5, Math.min(6, this.zoom * Math.exp(-e.deltaY * 0.0015)));
      // Keep the point under the cursor still.
      const [cx, cy] = this.centre(), k = next / this.zoom;
      this.pan = [this.pan[0] + (e.clientX - cx) * (1 - k), this.pan[1] + (e.clientY - cy) * (1 - k)];
      this.zoom = next;
    }, { passive: false });
  }

  setActive(on: boolean) {
    cancelAnimationFrame(this.raf);
    if (!on) return;
    this.last = performance.now();
    const loop = (now: number) => {
      this.draw(now, Math.min(0.05, (now - this.last) / 1000));
      this.last = now;
      this.raf = requestAnimationFrame(loop);
    };
    this.raf = requestAnimationFrame(loop);
  }

  select(s: Selection) { this.selection = s; }
  home() { this.zoom = 1; this.pan = [0, 0]; }

  apply(s: Snapshot) {
    if (s.epoch !== this.epoch) {
      this.epoch = s.epoch;
      this.nodes.clear();
      this.edges.clear();
      this.layout.reset();
    }
    this.layout.update(s.hosts, s.flows);
    const hosts = new Set(s.hosts.map((h) => h.id));
    for (const id of this.nodes.keys()) if (!hosts.has(id)) this.nodes.delete(id);
    for (const host of s.hosts) {
      const n = this.nodes.get(host.id) ?? { host, smooth: host.bps, alertUntil: 0 };
      if (host.bps > 8000 && host.bps > n.smooth * 2.5) n.alertUntil = performance.now() + 3000;
      n.smooth += (host.bps - n.smooth) * 0.15;
      n.host = host;
      this.nodes.set(host.id, n);
    }
    const flows = new Set(s.flows.map((f) => f.id));
    for (const id of this.edges.keys()) if (!flows.has(id)) this.edges.delete(id);
    for (const flow of s.flows) {
      const e = this.edges.get(flow.id) ?? { flow, lane: 0, reverse: false, path: [] };
      e.flow = flow;
      this.edges.set(flow.id, e);
    }
    for (const b of s.bursts) {
      const e = this.edges.get(b.edge_id);
      if (e) e.reverse = b.direction === "reverse";
    }
    const lanes = new Map<string, number>();
    for (const e of [...this.edges.values()].sort((a, b) => a.flow.id.localeCompare(b.flow.id, undefined, { numeric: true }))) {
      const key = [e.flow.src_node, e.flow.dst_node].sort().join("|");
      e.lane = lanes.get(key) ?? 0;
      lanes.set(key, e.lane + 1);
    }
  }

  private area() {
    const i = this.insets();
    return { x: i.left, y: i.top, w: Math.max(200, innerWidth - i.left - i.right), h: Math.max(160, innerHeight - i.top - i.bottom) };
  }

  private centre(): [number, number] {
    const a = this.area();
    return [a.x + a.w / 2 + this.pan[0], a.y + a.h / 2 + this.pan[1]];
  }

  // World to screen. The width is stretched a little to use landscape windows.
  private project() {
    const a = this.area(), [cx, cy] = this.centre();
    const sy = (a.h / (WAN_RADIUS * 2 + 14)) * this.zoom;
    const sx = Math.min((a.w / (WAN_RADIUS * 2 + 34)) * this.zoom, sy * 1.9);
    return { at: (x: number, z: number): [number, number] => [cx + x * sx, cy + z * sy], sx, sy };
  }

  private focus(): Set<string> | null {
    if (narrowing(this.filters)) {
      return new Set([...this.nodes.values()].filter((n) => included(n.host, this.filters)).map((n) => n.host.id));
    }
    const s = this.selection;
    if (!s || !this.filters.dimOthers) return null;
    if (s.kind === "flow") {
      const f = this.edges.get(s.id)?.flow;
      return f ? new Set([f.src_node, f.dst_node]) : null;
    }
    if (!this.nodes.has(s.id)) return null;
    const keep = new Set([s.id]);
    for (const { flow: f } of this.edges.values()) {
      if (f.src_node === s.id) keep.add(f.dst_node);
      if (f.dst_node === s.id) keep.add(f.src_node);
    }
    return keep;
  }

  private visible(f: Flow) {
    return !this.filters.hidden.has(f.category) && f.idle <= this.filters.maxIdle;
  }

  private pick(x: number, y: number): Selection {
    let best: Selection = null, reach = 14;
    for (const [id, [nx, ny]] of this.screen) {
      const d = Math.hypot(nx - x, ny - y);
      if (d < reach) { reach = d; best = { kind: "host", id }; }
    }
    if (best) return best;
    reach = 7;
    for (const [id, e] of this.edges) {
      if (!this.visible(e.flow)) continue;
      for (let i = 1; i < e.path.length; i++) {
        const [ax, ay] = e.path[i - 1], [bx, by] = e.path[i];
        const dx = bx - ax, dy = by - ay;
        const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / (dx * dx + dy * dy || 1)));
        const d = Math.hypot(ax + dx * t - x, ay + dy * t - y);
        if (d < reach) { reach = d; best = { kind: "flow", id }; }
      }
    }
    return best;
  }

  // The map as it is now, which the frame loop keeps drawn.
  snapshot(): Promise<HTMLCanvasElement> {
    return Promise.resolve(flatten(this.canvas));
  }

  private draw(now: number, dt: number) {
    const g = this.g, ratio = devicePixelRatio;
    const w = Math.round(innerWidth * ratio), h = Math.round(innerHeight * ratio);
    if (this.canvas.width !== w || this.canvas.height !== h) {
      this.canvas.width = w;
      this.canvas.height = h;
      this.canvas.style.width = `${innerWidth}px`;
      this.canvas.style.height = `${innerHeight}px`;
    }
    g.setTransform(ratio, 0, 0, ratio, 0, 0);
    g.clearRect(0, 0, innerWidth, innerHeight);
    this.layout.step(dt);
    const view = this.project(), focus = this.focus();
    this.screen.clear();
    for (const n of this.layout.nodes.values()) this.screen.set(n.id, view.at(n.x, n.z));
    this.drawZones(view);
    this.drawEdges(now, focus);
    this.drawNodes(now, focus);
  }

  private drawZones(view: ReturnType<FlatView["project"]>) {
    const g = this.g;
    g.lineWidth = 1;
    g.strokeStyle = LINE;
    g.fillStyle = DIM;
    g.font = "600 10px 'Space Grotesk Variable', sans-serif";
    g.textAlign = "center";
    for (const [id, a] of this.layout.anchors) {
      const wan = id === "wan";
      const radius = wan ? WAN_RADIUS : id === "multicast" ? 8 : 13;
      const [x, y] = view.at(wan ? 0 : a.x, wan ? 0 : a.z);
      g.setLineDash(wan ? [2, 6] : []);
      g.beginPath();
      g.ellipse(x, y, radius * view.sx, radius * view.sy, 0, 0, Math.PI * 2);
      g.stroke();
      g.fillText(a.label.toUpperCase(), x, y + (wan ? -radius : radius) * view.sy + (wan ? -12 : 13));
    }
    g.setLineDash([]);
  }

  private drawEdges(now: number, focus: Set<string> | null) {
    const g = this.g;
    const placed = [...this.layout.nodes.values()];
    const gateways = placed.filter((n) => n.role === "gateway");
    const via = (a: Placed, b: Placed) => {
      if ((a.zone === "wan") === (b.zone === "wan")) return;
      const lan = a.zone === "wan" ? b : a;
      if (lan.role === "gateway") return;
      return gateways.find((n) => n.zone === lan.zone) ?? gateways[0];
    };
    const narrowed = narrowing(this.filters);
    for (const [id, e] of this.edges) {
      const f = e.flow;
      const a = this.layout.nodes.get(f.src_node), b = this.layout.nodes.get(f.dst_node);
      e.path = [];
      if (!a || !b || !this.visible(f)) continue;
      const hub = via(a, b);
      const from = this.screen.get(a.id)!, to = this.screen.get(b.id)!;
      // Parallel conversations step sideways in the middle of the longer leg.
      const start = hub ? this.screen.get(hub.id)! : from;
      const offset = (e.lane % 2 ? 1 : -1) * Math.ceil(e.lane / 2) * 4;
      const len = Math.hypot(to[0] - start[0], to[1] - start[1]) || 1;
      const mid: [number, number] = [(start[0] + to[0]) / 2 - ((to[1] - start[1]) / len) * offset,
        (start[1] + to[1]) / 2 + ((to[0] - start[0]) / len) * offset];
      if (!hub) e.path = [from, mid, to];
      else if (a.zone === "wan") {
        // The WAN end comes first here, so its leg is the long one.
        const s = this.screen.get(hub.id)!;
        e.path = [from, [(from[0] + s[0]) / 2, (from[1] + s[1]) / 2], s, to];
      } else e.path = [from, start, mid, to];

      const selected = this.selection?.kind === "flow" && this.selection.id === id;
      const lit = !focus || (narrowed ? focus.has(f.src_node) || focus.has(f.dst_node)
        : this.selection?.kind === "host" ? f.src_node === this.selection.id || f.dst_node === this.selection.id
          : focus.has(f.src_node) && focus.has(f.dst_node));
      const busy = f.idle < 3;
      g.strokeStyle = colorOf(f.category);
      g.lineWidth = selected ? 4 : Math.min(3.5, 0.8 + Math.log10(1 + f.bps) * 0.45);
      g.globalAlpha = selected ? 1 : !lit ? 0.06 : busy ? 0.4 : 0.18;
      g.beginPath();
      e.path.forEach(([x, y], i) => (i ? g.lineTo(x, y) : g.moveTo(x, y)));
      g.stroke();
      if (busy && lit) {
        // Moving dashes show direction; faster means more bytes.
        const speed = 18 + Math.log10(1 + f.bps) * 16;
        g.globalAlpha = 0.95;
        g.setLineDash([5, 17]);
        g.lineDashOffset = (e.reverse ? 1 : -1) * ((now / 1000) * speed % 22);
        g.stroke();
        g.setLineDash([]);
      }
    }
    g.globalAlpha = 1;
  }

  private drawNodes(now: number, focus: Set<string> | null) {
    const g = this.g;
    const order = [...this.nodes.values()].sort((a, b) => this.rank(b, focus) - this.rank(a, focus));
    const taken: [number, number, number, number][] = [];
    const free = (x: number, y: number, w: number, h: number) =>
      !taken.some(([tx, ty, tw, th]) => x < tx + tw && x + w > tx && y < ty + th && y + h > ty);
    for (const n of order) {
      const at = this.screen.get(n.host.id);
      if (at) taken.push([at[0] - 6, at[1] - 6, 12, 12]);
    }
    g.font = "11px 'JetBrains Mono Variable', monospace";
    g.textAlign = "center";
    for (const n of order) {
      const at = this.screen.get(n.host.id);
      if (!at) continue;
      const [x, y] = at, role = n.host.role_hint;
      const dim = !!focus && !focus.has(n.host.id);
      const selected = this.selection?.kind === "host" && this.selection.id === n.host.id;
      g.globalAlpha = dim ? 0.15 : n.host.idle > 30 && role !== "gateway" ? 0.5 : 1;
      this.shape(role, x, y);
      if (selected) {
        g.strokeStyle = "#fff";
        g.lineWidth = 1.5;
        g.strokeRect(x - 12, y - 12, 24, 24);
      }
      if (now < n.alertUntil) {
        g.strokeStyle = ALERT;
        g.lineWidth = 1.5;
        const r = 14 + Math.sin(now / 130) * 2;
        g.strokeRect(x - r, y - r, r * 2, r * 2);
      }
      if (!this.filters.labels || dim) continue;
      const text = hostTitle(n.host), width = g.measureText(text).width + 6;
      // Below the node if there is room, otherwise above, otherwise left out.
      const spot = [y + 10, y - 23].find((top) => free(x - width / 2, top, width, 13));
      if (spot === undefined) continue;
      taken.push([x - width / 2, spot, width, 13]);
      g.fillStyle = "rgba(20,22,26,.85)";
      g.fillRect(x - width / 2, spot, width, 13);
      g.fillStyle = selected ? "#fff" : INK;
      g.fillText(text, x, spot + 10);
    }
    g.globalAlpha = 1;
  }

  private rank(n: Node, focus: Set<string> | null) {
    return (this.selection?.id === n.host.id ? 1e15 : 0) + (focus?.has(n.host.id) ? 1e14 : 0) +
      (n.host.role_hint === "gateway" ? 1e13 : 0) + n.host.bytes;
  }

  // Roles differ by shape; colour is left to protocols and alerts.
  private shape(role: string, x: number, y: number) {
    const g = this.g;
    g.fillStyle = INK;
    g.strokeStyle = INK;
    g.lineWidth = 1.5;
    g.beginPath();
    if (role === "gateway") {
      g.rect(x - 8, y - 8, 16, 16);
      g.fill();
      g.fillStyle = "#14161a";
      g.fillRect(x - 3, y - 3, 6, 6);
    } else if (role === "dns") {
      g.moveTo(x, y - 8); g.lineTo(x + 8, y); g.lineTo(x, y + 8); g.lineTo(x - 8, y);
      g.closePath();
      g.fill();
    } else if (role === "multicast_group") {
      g.fillStyle = "#14161a";
      g.arc(x, y, 6, 0, Math.PI * 2);
      g.fill();
      g.stroke();
    } else if (role === "wan_peer") {
      g.fillStyle = "#14161a";
      g.rect(x - 4, y - 4, 8, 8);
      g.fill();
      g.stroke();
    } else {
      g.arc(x, y, 5.5, 0, Math.PI * 2);
      g.fill();
      if (role === "mdns_chatter") {
        g.beginPath();
        g.arc(x, y, 8.5, 0, Math.PI * 2);
        g.stroke();
      }
    }
  }
}
