import { zoneName, type Flow, type Host } from "./types";

export interface Placed {
  id: string; zone: string; role: string;
  x: number; z: number; vx: number; vz: number;
  y: number; targetY: number;
}

interface Anchor { x: number; z: number; label: string }

export const WAN_RADIUS = 46;

// Small deterministic hash, so a host starts in the same place on every run.
function hash(s: string): number {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);
  return (h >>> 0) / 4294967296;
}

export class Layout {
  nodes = new Map<string, Placed>();
  anchors = new Map<string, Anchor>();
  private links: [Placed, Placed, number][] = [];
  private heat = 1;

  reset() { this.nodes.clear(); this.anchors.clear(); this.links = []; this.heat = 1; }

  private assignAnchors(zones: string[]) {
    const lans = zones.filter((z) => z !== "wan" && z !== "multicast").sort();
    this.anchors.clear();
    lans.forEach((zone, i) => {
      // One LAN sits at the centre; several spread on a small inner ring.
      const a = (i / lans.length) * Math.PI * 2;
      const r = lans.length === 1 ? 0 : 20;
      this.anchors.set(zone, { x: Math.cos(a) * r, z: Math.sin(a) * r, label: zoneName(zone) });
    });
    if (zones.includes("multicast")) this.anchors.set("multicast", { x: 0, z: 25, label: zoneName("multicast") });
    if (zones.includes("wan")) this.anchors.set("wan", { x: 0, z: -WAN_RADIUS, label: zoneName("wan") });
  }

  update(hosts: Host[], flows: Flow[]) {
    this.assignAnchors([...new Set(hosts.map((h) => h.subnet_id))]);
    const seen = new Set<string>();
    for (const h of hosts) {
      seen.add(h.id);
      let n = this.nodes.get(h.id);
      if (!n) {
        const a = this.anchors.get(h.subnet_id)!;
        const angle = hash(h.id) * Math.PI * 2;
        let x = a.x + Math.cos(angle) * 7, z = a.z + Math.sin(angle) * 7;
        if (h.subnet_id === "wan") { x = Math.cos(angle) * WAN_RADIUS; z = Math.sin(angle) * WAN_RADIUS; }
        n = { id: h.id, zone: h.subnet_id, role: h.role_hint, x, z, vx: 0, vz: 0, y: 1, targetY: 1 };
        this.nodes.set(h.id, n);
        this.heat = 1;
      }
      if (n.zone !== h.subnet_id || n.role !== h.role_hint) this.heat = 1;
      n.zone = h.subnet_id;
      n.role = h.role_hint;
      const tier = h.role_hint === "gateway" ? 7 : h.role_hint === "dns" ? 10 : 1;
      n.targetY = tier + Math.min(5, Math.log10(1 + h.bps)) * 0.9;
    }
    for (const id of this.nodes.keys()) if (!seen.has(id)) this.nodes.delete(id);

    this.links = [];
    for (const f of flows) {
      const a = this.nodes.get(f.src_node), b = this.nodes.get(f.dst_node);
      if (a && b) this.links.push([a, b, Math.min(1, Math.log10(1 + f.bps) / 6)]);
    }
  }

  step(dt: number) {
    const nodes = [...this.nodes.values()];
    for (const n of nodes) n.y += (n.targetY - n.y) * Math.min(1, dt * 3);
    // Cooling lets the map come to rest instead of drifting forever.
    if (this.heat < 0.02) return;
    this.heat *= Math.exp(-dt * 0.35);

    for (let i = 0; i < nodes.length; i++) {
      const a = nodes[i];
      for (let j = i + 1; j < nodes.length; j++) {
        const b = nodes[j];
        let dx = a.x - b.x, dz = a.z - b.z;
        let d2 = dx * dx + dz * dz;
        if (d2 > 400) continue;
        if (d2 < 0.01) { dx = hash(a.id) - 0.5; dz = hash(b.id) - 0.5; d2 = 0.5; }
        const push = 90 / (d2 + 2);
        const d = Math.sqrt(d2);
        a.vx += (dx / d) * push * dt; a.vz += (dz / d) * push * dt;
        b.vx -= (dx / d) * push * dt; b.vz -= (dz / d) * push * dt;
      }
    }
    // Heavy conversations pull gently, mostly rotating WAN peers toward the
    // hosts they talk to.
    for (const [a, b, w] of this.links) {
      const k = 0.04 * w * dt;
      a.vx += (b.x - a.x) * k; a.vz += (b.z - a.z) * k;
      b.vx += (a.x - b.x) * k; b.vz += (a.z - b.z) * k;
    }
    for (const n of nodes) {
      const anchor = this.anchors.get(n.zone);
      if (n.zone === "wan") {
        const r = Math.hypot(n.x, n.z) || 1;
        const pull = (WAN_RADIUS - r) * 3 * dt;
        n.vx += (n.x / r) * pull; n.vz += (n.z / r) * pull;
      } else if (anchor) {
        // Gateways are hubs: held tightly at the middle of their subnet.
        const k = (n.role === "gateway" ? 4 : 0.7) * dt;
        const tz = n.role === "gateway" ? anchor.z - 6 : anchor.z + 3;
        n.vx += (anchor.x - n.x) * k; n.vz += (tz - n.z) * k;
      }
      const damp = Math.exp(-dt * 4);
      n.vx *= damp; n.vz *= damp;
      n.x += n.vx * dt * 6 * this.heat;
      n.z += n.vz * dt * 6 * this.heat;
    }
  }
}
