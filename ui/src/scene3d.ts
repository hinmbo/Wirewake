import * as THREE from "three";
import { flatten } from "./capture";
import { insets } from "./layout";
import { isCompact } from "./panels";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { CSS2DObject, CSS2DRenderer } from "three/examples/jsm/renderers/CSS2DRenderer.js";
import { EffectComposer } from "three/examples/jsm/postprocessing/EffectComposer.js";
import { RenderPass } from "three/examples/jsm/postprocessing/RenderPass.js";
import { UnrealBloomPass } from "three/examples/jsm/postprocessing/UnrealBloomPass.js";
import { OutputPass } from "three/examples/jsm/postprocessing/OutputPass.js";
import { Layout, type Placed } from "./layout3d";
import { Links, SEGMENTS, SELECTED } from "./links";
import { NodeBody, ROLE_COLORS } from "./nodes";
import { chart, circle, glowTexture, nebula, stars } from "./sky";
import { colorOf, hostTitle, included, narrowing, type Burst, type Flow, type Host, type Snapshot } from "./types";

export interface Filters {
  hidden: Set<string>; maxIdle: number; search: string; role: string | null; dimOthers: boolean; labels: boolean;
}
export type Selection = { kind: "host" | "flow"; id: string } | null;

const MAX_PARTICLES = 4000;
const TRAIL = 7; // points per comet, head included
const HOP = 6; // segments spent on the short host-to-gateway leg
const ZONE_COLORS: Record<string, string> = { multicast: "#45d6c4" };
const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

interface NodeView { body: NodeBody; label: CSS2DObject; host: Host; flash: number; born: number; smooth: number; rippled: number }
interface EdgeView { flow: Flow; color: THREE.Color; points: Float32Array; lane: number; flash: number; visible: boolean; lit: boolean }
interface Particle { edge: string; t: number; speed: number; reverse: boolean; color: THREE.Color; size: number }
interface Ripple { line: THREE.LineLoop; age: number }

export class Scene3D {
  filters: Filters = { hidden: new Set(), maxIdle: Infinity, search: "", role: null, dimOthers: true, labels: true };
  selection: Selection = null;
  private renderer = new THREE.WebGLRenderer({ antialias: true, powerPreference: "high-performance" });
  private labelRenderer = new CSS2DRenderer();
  private composer: EffectComposer;
  private bloom: UnrealBloomPass;
  private effects = true;
  private scene = new THREE.Scene();
  private camera = new THREE.PerspectiveCamera(50, 1, 0.1, 1200);
  private controls: OrbitControls;
  private layout = new Layout();
  private nodes = new Map<string, NodeView>();
  private edges = new Map<string, EdgeView>();
  private zones = new Map<string, THREE.Group>();
  private links = new Links();
  private ghosts: { body: NodeBody; age: number }[] = [];
  private ripples: Ripple[] = [];
  private particles: Particle[] = [];
  private cloud: THREE.Points;
  private glow = glowTexture();
  private sky = stars();
  private flying: Selection = null;
  private epoch = -1;
  private last = performance.now();
  private clock = 0;
  private declutterAt = 0;
  private grab: ((c: HTMLCanvasElement) => void) | null = null;

  constructor(container: HTMLElement, onSelect: (s: Selection) => void) {
    const ratio = Math.min(devicePixelRatio, 1.5); // bloom cost grows with pixels
    this.renderer.setPixelRatio(ratio);
    container.append(this.renderer.domElement, this.labelRenderer.domElement);
    Object.assign(this.labelRenderer.domElement.style, { position: "absolute", inset: "0", pointerEvents: "none" });
    this.scene.background = nebula();
    this.scene.add(new THREE.HemisphereLight("#cfe0ff", "#0b0f22", 1.4));
    const sun = new THREE.DirectionalLight("#ffffff", 1.6);
    sun.position.set(20, 40, 25);
    this.scene.add(sun, this.sky, chart(), this.links.group);

    this.controls = new OrbitControls(this.camera, this.renderer.domElement);
    this.controls.enableDamping = true;
    this.controls.maxPolarAngle = Math.PI * 0.49;
    this.controls.maxDistance = 240;
    this.controls.addEventListener("start", () => (this.flying = null)); // the user wins
    this.home();

    const geometry = new THREE.BufferGeometry();
    for (const [name, size] of [["position", 3], ["color", 3], ["size", 1], ["alpha", 1]] as const) {
      geometry.setAttribute(name, new THREE.BufferAttribute(new Float32Array(MAX_PARTICLES * TRAIL * size), size).setUsage(THREE.DynamicDrawUsage));
    }
    this.cloud = new THREE.Points(geometry, new THREE.ShaderMaterial({
      transparent: true, depthWrite: false, vertexColors: true,
      // Max blending: a crowd of comets stays coloured instead of adding up to white.
      blending: THREE.CustomBlending, blendEquation: THREE.MaxEquation,
      uniforms: { ratio: { value: ratio } },
      vertexShader: `attribute float size; attribute float alpha; uniform float ratio;
        varying vec3 vColor; varying float vAlpha;
        void main() { vColor = color; vAlpha = alpha; vec4 mv = modelViewMatrix * vec4(position, 1.0);
          gl_PointSize = size * ratio * (380.0 / -mv.z); gl_Position = projectionMatrix * mv; }`,
      fragmentShader: `varying vec3 vColor; varying float vAlpha;
        void main() { float d = length(gl_PointCoord - 0.5) * 2.0; if (d > 1.0) discard;
          vec3 c = mix(vColor, vec3(1.0), max(0.0, 0.55 - d) * vAlpha);
          float a = (1.0 - d * d) * vAlpha;
          gl_FragColor = vec4(c * a, a);
          #include <colorspace_fragment>
        }`,
    }));
    this.cloud.frustumCulled = false;
    this.scene.add(this.cloud);

    const target = new THREE.WebGLRenderTarget(1, 1, { type: THREE.HalfFloatType, samples: 2 });
    this.composer = new EffectComposer(this.renderer, target);
    this.composer.setPixelRatio(ratio);
    this.composer.addPass(new RenderPass(this.scene, this.camera));
    const bloom = new UnrealBloomPass(new THREE.Vector2(innerWidth, innerHeight), 0.5, 0.4, 0.3);
    // Glow is soft by nature, so computing it at half size is hard to notice.
    const fullSize = bloom.setSize.bind(bloom);
    bloom.setSize = (w, h) => fullSize(Math.round(w / 2), Math.round(h / 2));
    this.composer.addPass(bloom);
    this.bloom = bloom;
    this.composer.addPass(new OutputPass());

    this.bindPicking(onSelect);
    addEventListener("resize", () => this.resize());
    this.resize();
    this.renderer.setAnimationLoop(() => this.frame());
  }

  setEffects(on: boolean) { this.effects = on; }

  // A hidden view must not keep the GPU busy.
  setActive(on: boolean) {
    this.last = performance.now();
    this.renderer.setAnimationLoop(on ? () => this.frame() : null);
  }

  home() {
    this.flying = null;
    this.camera.position.set(0, 68, 96);
    this.controls.target.set(0, 0, -4);
    this.controls.update();
  }

  select(s: Selection) {
    this.selection = s;
    this.flying = s;
  }

  // Eases the orbit centre onto the selection and closes in a little.
  private fly(dt: number) {
    const s = this.flying;
    if (!s) return;
    const goal = new THREE.Vector3();
    if (s.kind === "host") {
      const p = this.layout.nodes.get(s.id);
      if (!p) return void (this.flying = null);
      goal.set(p.x, p.y, p.z);
    } else {
      const e = this.edges.get(s.id);
      if (!e) return void (this.flying = null);
      goal.fromArray(e.points, (SEGMENTS / 2) * 3);
    }
    const offset = this.camera.position.clone().sub(this.controls.target);
    const k = calm ? 1 : 1 - Math.exp(-dt * 4);
    const length = offset.length();
    offset.setLength(length + (Math.min(length, 62) - length) * k);
    this.controls.target.lerp(goal, k);
    this.camera.position.copy(this.controls.target).add(offset);
    if (this.controls.target.distanceTo(goal) < 0.2) this.flying = null;
  }

  private framed = "";

  // In a compact window, centre the map in the space the panels leave and widen
  // the view until it fits there. A wide window keeps the full-screen framing.
  private reframe() {
    const w = innerWidth, h = innerHeight, i = isCompact() ? insets() : null;
    const key = i ? `${w} ${h} ${i.left} ${i.right} ${i.top} ${i.bottom}` : `${w} ${h}`;
    if (key === this.framed) return;
    this.framed = key;
    const half = Math.tan((25 * Math.PI) / 180);
    let focal = h / 2 / half;
    if (i) {
      const width = Math.max(200, w - i.left - i.right), height = Math.max(200, h - i.top - i.bottom);
      focal = Math.min(focal, width / 2 / (half * 1.25), height / 2 / (half * 0.85));
      this.camera.setViewOffset(w, h, (i.right - i.left) / 2, (i.bottom - i.top) / 2, w, h);
    } else {
      focal = Math.min(focal, w / 2 / (half * 1.3));
      this.camera.clearViewOffset();
    }
    this.camera.fov = Math.min(100, (2 * Math.atan(h / 2 / focal) * 180) / Math.PI);
    this.camera.updateProjectionMatrix();
  }

  private resize() {
    const w = innerWidth, h = innerHeight;
    this.renderer.setSize(w, h);
    this.composer.setSize(w, h);
    this.labelRenderer.setSize(w, h);
    this.camera.aspect = w / h;
    this.framed = "";
    this.reframe();
  }

  private screen(v: THREE.Vector3): [number, number, boolean] {
    v.project(this.camera);
    return [(v.x + 1) * innerWidth / 2, (1 - v.y) * innerHeight / 2, v.z < 1];
  }

  // Picking works in screen space: small targets stay easy to hit.
  private pick(x: number, y: number): Selection {
    const v = new THREE.Vector3();
    let best: Selection = null, reach = 16;
    for (const [id, n] of this.nodes) {
      const [sx, sy, front] = this.screen(v.copy(n.body.root.position));
      const d = Math.hypot(sx - x, sy - y);
      if (front && d < reach) { reach = d; best = { kind: "host", id }; }
    }
    if (best) return best;
    reach = 9;
    for (const [id, e] of this.edges) {
      if (!e.visible) continue;
      let [ax, ay] = this.screen(v.fromArray(e.points, 0));
      for (let i = 1; i <= SEGMENTS; i++) {
        const [bx, by, front] = this.screen(v.fromArray(e.points, i * 3));
        const dx = bx - ax, dy = by - ay;
        const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / (dx * dx + dy * dy || 1)));
        const d = Math.hypot(ax + dx * t - x, ay + dy * t - y);
        if (front && d < reach) { reach = d; best = { kind: "flow", id }; }
        ax = bx; ay = by;
      }
    }
    return best;
  }

  private bindPicking(onSelect: (s: Selection) => void) {
    let down = [0, 0];
    const el = this.renderer.domElement;
    el.addEventListener("pointerdown", (e) => (down = [e.clientX, e.clientY]));
    el.addEventListener("pointerup", (e) => {
      if (Math.hypot(e.clientX - down[0], e.clientY - down[1]) > 5) return; // a drag, not a click
      onSelect(this.pick(e.clientX, e.clientY));
    });
  }

  clear() {
    for (const id of [...this.nodes.keys()]) this.removeNode(id, false);
    for (const g of this.ghosts.splice(0)) { this.scene.remove(g.body.root); g.body.dispose(); }
    for (const r of this.ripples.splice(0)) this.removeRipple(r);
    this.edges.clear();
    this.particles = [];
    this.layout.reset();
  }

  private removeNode(id: string, fade: boolean) {
    const n = this.nodes.get(id)!;
    n.label.element.remove();
    n.body.root.remove(n.label);
    if (fade) this.ghosts.push({ body: n.body, age: 0 });
    else { this.scene.remove(n.body.root); n.body.dispose(); }
    this.nodes.delete(id);
  }

  private removeRipple(r: Ripple) {
    this.scene.remove(r.line);
    r.line.geometry.dispose();
    (r.line.material as THREE.Material).dispose();
  }

  apply(s: Snapshot) {
    if (s.epoch !== this.epoch) { this.clear(); this.epoch = s.epoch; }
    this.layout.update(s.hosts, s.flows);

    const hostIds = new Set(s.hosts.map((h) => h.id));
    for (const id of [...this.nodes.keys()]) if (!hostIds.has(id)) this.removeNode(id, true);
    for (const host of s.hosts) {
      let n = this.nodes.get(host.id);
      if (!n) {
        const body = new NodeBody(this.glow);
        const el = document.createElement("div");
        el.className = "label";
        const label = new CSS2DObject(el);
        label.position.set(0, 2.1, 0);
        body.root.add(label);
        this.scene.add(body.root);
        n = { body, label, host, flash: 1, born: calm ? 1 : 0, smooth: host.bps, rippled: 0 };
        this.nodes.set(host.id, n);
      }
      if (host.packets > n.host.packets) n.flash = Math.min(1, n.flash + 0.5);
      // A spike is a jump well above this host's own recent level.
      if (!calm && host.bps > 8000 && host.bps > n.smooth * 2.5 && this.clock - n.rippled > 1.5) {
        n.rippled = this.clock;
        const line = circle(1, ROLE_COLORS[host.role_hint] ?? ROLE_COLORS.unknown, 0.8);
        this.scene.add(line);
        this.ripples.push({ line, age: 0 });
        line.userData.id = host.id;
      }
      n.smooth += (host.bps - n.smooth) * 0.15;
      n.host = host;
      n.body.setRole(host.role_hint);
      // Names come from the network; textContent keeps them inert.
      n.label.element.textContent = hostTitle(host);
    }

    const flowIds = new Set(s.flows.map((f) => f.id));
    for (const id of [...this.edges.keys()]) if (!flowIds.has(id)) this.edges.delete(id);
    for (const flow of s.flows) {
      let v = this.edges.get(flow.id);
      if (!v) {
        v = { flow, color: new THREE.Color(), points: new Float32Array((SEGMENTS + 1) * 3), lane: 0, flash: 1, visible: false, lit: true };
        this.edges.set(flow.id, v);
      }
      v.flow = flow;
      v.color.set(colorOf(flow.category));
    }
    // Parallel conversations between one pair fan out so each stays visible.
    const lanes = new Map<string, number>();
    for (const v of [...this.edges.values()].sort((a, b) => a.flow.id.localeCompare(b.flow.id, undefined, { numeric: true }))) {
      const key = [v.flow.src_node, v.flow.dst_node].sort().join("|");
      v.lane = lanes.get(key) ?? 0;
      lanes.set(key, v.lane + 1);
    }
    this.syncZones();
    // With many links active, each gets fewer comets so paths stay readable.
    const share = Math.min(1, 40 / Math.max(1, s.bursts.length));
    for (const b of s.bursts) this.spawn(b, share);
  }

  private spawn(b: Burst, share: number) {
    const edge = this.edges.get(b.edge_id);
    if (!edge) return;
    edge.flash = 1;
    if (share < 1 && Math.random() > share * 3) return;
    const count = 1 + Math.round(b.intensity * 6 * share);
    for (let i = 0; i < count && this.particles.length < MAX_PARTICLES; i++) {
      this.particles.push({
        edge: b.edge_id,
        t: -(i / count) * 0.4 * (0.6 + b.intensity), // negative: queued, staggered start
        speed: 0.45 + b.intensity * 0.7,
        reverse: b.direction === "reverse",
        color: edge.color, size: 0.55 + b.intensity * 1.0,
      });
    }
  }

  private syncZones() {
    for (const [id, group] of this.zones) {
      if (!this.layout.anchors.has(id)) {
        group.traverse((o) => { if (o instanceof CSS2DObject) o.element.remove(); });
        this.scene.remove(group);
        this.zones.delete(id);
      }
    }
    for (const [id, a] of this.layout.anchors) {
      let group = this.zones.get(id);
      if (!group) {
        group = new THREE.Group();
        if (id !== "wan") {
          const radius = id === "multicast" ? 8 : 13;
          const color = ZONE_COLORS[id] ?? "#4f9dff";
          const disc = new THREE.Mesh(new THREE.CircleGeometry(radius, 64),
            new THREE.MeshBasicMaterial({ map: this.glow, color, transparent: true, opacity: 0.22, depthWrite: false, blending: THREE.AdditiveBlending }));
          disc.rotation.x = -Math.PI / 2;
          disc.position.y = 0.05;
          group.add(disc, circle(radius, color, 0.45), circle(radius + 0.7, color, 0.14));
        }
        const el = document.createElement("div");
        el.className = "label zone";
        el.textContent = a.label;
        const label = new CSS2DObject(el);
        label.position.set(0, 0.2, id === "wan" ? 0 : id === "multicast" ? 9 : 14);
        group.add(label);
        this.scene.add(group);
        this.zones.set(id, group);
      }
      group.position.set(a.x, 0, a.z);
    }
  }

  // Which nodes stay bright: search matches, or the selection and its neighbors.
  private focus(): Set<string> | null {
    if (narrowing(this.filters)) {
      return new Set([...this.nodes.values()].filter((n) => included(n.host, this.filters)).map((n) => n.host.id));
    }
    if (!this.selection || !this.filters.dimOthers) return null;
    if (this.selection.kind === "flow") {
      const f = this.edges.get(this.selection.id)?.flow;
      return f ? new Set([f.src_node, f.dst_node]) : null;
    }
    const keep = new Set([this.selection.id]);
    if (!this.nodes.has(this.selection.id)) return null;
    for (const { flow: f } of this.edges.values()) {
      if (f.src_node === this.selection.id) keep.add(f.dst_node);
      if (f.dst_node === this.selection.id) keep.add(f.src_node);
    }
    // A gateway that carries the selection's traffic stays lit as well.
    const placed = [...this.layout.nodes.values()];
    const gateways = placed.filter((n) => n.role === "gateway");
    for (const id of [...keep]) {
      const a = this.layout.nodes.get(this.selection.id), b = this.layout.nodes.get(id);
      const via = a && b && this.waypoint(a, b, gateways);
      if (via) keep.add(via.id);
    }
    return keep;
  }

  // LAN to WAN traffic bends through the gateway, mirroring the real path.
  private waypoint(a: Placed, b: Placed, gateways: Placed[]): Placed | undefined {
    if ((a.zone === "wan") === (b.zone === "wan")) return;
    const lan = a.zone === "wan" ? b : a;
    if (lan.role === "gateway") return;
    return gateways.find((g) => g.zone === lan.zone) ?? gateways[0];
  }

  // Writes one arc into points[start..start+count]. Lanes lift parallel
  // conversations apart at the middle while keeping both ends attached.
  private leg(curve: THREE.QuadraticBezierCurve3, from: Placed, to: Placed, lane: number,
    points: Float32Array, start: number, count: number) {
    curve.v0.set(from.x, from.y, from.z);
    curve.v2.set(to.x, to.y, to.z);
    curve.v1.addVectors(curve.v0, curve.v2).multiplyScalar(0.5);
    curve.v1.y += curve.v0.distanceTo(curve.v2) * 0.15 + lane * 0.45;
    const point = new THREE.Vector3();
    for (let i = 0; i <= count; i++) curve.getPoint(i / count, point).toArray(points, (start + i) * 3);
  }

  private frame() {
    const now = performance.now();
    const dt = Math.min(0.05, (now - this.last) / 1000);
    this.last = now;
    this.clock += dt;
    const spin = calm ? 0 : this.clock;
    this.layout.step(dt);
    const focus = this.focus();
    this.sky.rotation.y = spin * 0.004;
    const crowd = Math.min(1, Math.sqrt(16 / Math.max(1, this.nodes.size))); // dims halos when packed
    this.bloom.strength = 0.5 * crowd;

    for (const n of this.nodes.values()) {
      const p = this.layout.nodes.get(n.host.id)!;
      n.body.root.position.set(p.x, p.y, p.z);
      n.flash = Math.max(0, n.flash - dt * 2);
      n.born = Math.min(1, n.born + dt * 2);
      const fresh = Math.max(0.4, 1 - n.host.idle / 90); // quiet hosts dim
      const alpha = focus && !focus.has(n.host.id) ? 0.08 : fresh;
      const selected = this.selection?.kind === "host" && this.selection.id === n.host.id;
      n.body.update(alpha, n.flash, (selected ? 1.4 : 1) * (1 - (1 - n.born) ** 3), spin, crowd);
      n.label.element.classList.toggle("dim", alpha < 0.1);
      n.label.element.classList.toggle("selected", selected);
    }
    this.ghosts = this.ghosts.filter((g) => {
      g.age += dt;
      const left = Math.max(0, 1 - g.age);
      g.body.update(left * 0.5, 0, left, spin, crowd);
      if (left > 0) return true;
      this.scene.remove(g.body.root);
      g.body.dispose();
      return false;
    });
    this.ripples = this.ripples.filter((r) => {
      r.age += dt;
      const at = this.layout.nodes.get(r.line.userData.id);
      if (r.age > 1.2 || !at) { this.removeRipple(r); return false; }
      r.line.position.set(at.x, at.y, at.z);
      r.line.scale.setScalar(1.5 + r.age * 6);
      (r.line.material as THREE.LineBasicMaterial).opacity = 0.8 * (1 - r.age / 1.2) ** 2;
      return true;
    });

    const gateways = [...this.layout.nodes.values()].filter((n) => n.role === "gateway");
    const curve = new THREE.QuadraticBezierCurve3();
    this.links.begin();
    for (const [id, v] of this.edges) {
      const f = v.flow;
      const a = this.layout.nodes.get(f.src_node), b = this.layout.nodes.get(f.dst_node);
      v.visible = !!a && !!b && !this.filters.hidden.has(f.category) && f.idle <= this.filters.maxIdle;
      if (!v.visible || !a || !b) continue;
      const via = this.waypoint(a, b, gateways);
      if (via) {
        // Two legs meeting at the gateway. A single curve forced through it
        // overshoots into loops, because the LAN leg is far shorter.
        const first = a.zone === "wan" ? SEGMENTS - HOP : HOP;
        this.leg(curve, a, via, v.lane, v.points, 0, first);
        this.leg(curve, via, b, v.lane, v.points, first, SEGMENTS - first);
      } else {
        this.leg(curve, a, b, v.lane * 4, v.points, 0, SEGMENTS);
      }
      v.flash = Math.max(0, v.flash - dt * 1.2);
      const selected = this.selection?.kind === "flow" && this.selection.id === id;
      // A search lights links touching any match; a selection lights its own.
      v.lit = !focus || (narrowing(this.filters)
        ? focus.has(f.src_node) || focus.has(f.dst_node)
        : this.selection?.kind === "host"
          ? f.src_node === this.selection.id || f.dst_node === this.selection.id
          : focus.has(f.src_node) && focus.has(f.dst_node));
      const fresh = Math.max(0.1, 1 - f.idle / 30); // quiet links fade
      const level = selected ? 1 : v.lit ? (0.1 + 0.2 * fresh + 0.3 * v.flash) * (0.35 + 0.65 * crowd) : 0.015;
      this.links.add(selected ? SELECTED : Links.bucket(f.bps), v.points, v.color, level);
    }
    this.links.end();

    this.animateParticles(dt, focus);
    this.fly(dt);
    this.reframe(); // panels may have opened or closed
    this.controls.update();
    if (this.effects) this.composer.render();
    else this.renderer.render(this.scene, this.camera);
    if (now >= this.declutterAt) { this.declutterAt = now + 150; this.declutter(focus); }
    this.labelRenderer.render(this.scene, this.camera);
    if (this.grab) { // the picture must be taken in the frame that drew it
      const done = this.grab;
      this.grab = null;
      done(this.picture());
    }
  }

  // The next frame as a canvas, with the labels, which are page elements.
  snapshot(): Promise<HTMLCanvasElement> {
    return new Promise((resolve) => (this.grab = resolve));
  }

  private picture(): HTMLCanvasElement {
    const src = this.renderer.domElement;
    return flatten(src, (g, ratio) => {
      const at = src.getBoundingClientRect();
      g.font = `600 ${11 * ratio}px 'Space Grotesk Variable', sans-serif`;
      g.textAlign = "center";
      g.textBaseline = "middle";
      g.fillStyle = "#d7dfff";
      for (const el of this.labelRenderer.domElement.querySelectorAll<HTMLElement>(".label")) {
        if (el.style.display === "none" || !el.textContent) continue;
        const r = el.getBoundingClientRect();
        g.fillText(el.textContent, (r.left + r.width / 2 - at.left) * ratio, (r.top + r.height / 2 - at.top) * ratio);
      }
    });
  }

  // Shows labels in order of importance, skipping any that would overlap.
  private declutter(focus: Set<string> | null) {
    const rank = (n: NodeView) =>
      (this.selection?.id === n.host.id ? 1e15 : 0) + (focus?.has(n.host.id) ? 1e14 : 0) +
      (n.host.role_hint === "gateway" ? 1e13 : 0) + n.host.bytes;
    const taken: [number, number, number][] = [];
    const v = new THREE.Vector3();
    for (const n of [...this.nodes.values()].sort((a, b) => rank(b) - rank(a))) {
      const [x, y, front] = this.screen(v.copy(n.body.root.position).setY(n.body.root.position.y + 2.1));
      const half = (n.label.element.textContent?.length ?? 0) * 3.4 + 4;
      const free = front && !taken.some(([tx, ty, th]) => Math.abs(tx - x) < th + half && Math.abs(ty - y) < 14);
      n.label.visible = this.filters.labels && free && !(focus && !focus.has(n.host.id));
      if (n.label.visible) taken.push([x, y, half]);
    }
  }

  private animateParticles(dt: number, focus: Set<string> | null) {
    const g = this.cloud.geometry;
    const pos = g.getAttribute("position") as THREE.BufferAttribute;
    const col = g.getAttribute("color") as THREE.BufferAttribute;
    const size = g.getAttribute("size") as THREE.BufferAttribute;
    const alpha = g.getAttribute("alpha") as THREE.BufferAttribute;
    const trail = this.effects ? TRAIL : 1;
    let drawn = 0;
    this.particles = this.particles.filter((p) => {
      p.t += dt * p.speed;
      const edge = this.edges.get(p.edge);
      if (!edge || p.t >= 1) return false;
      if (p.t < 0 || !edge.visible) return true;
      if (focus && !edge.lit) return true;
      for (let k = 0; k < trail; k++) {
        const back = p.t - k * 0.014;
        if (back < 0) break;
        const t = (p.reverse ? 1 - back : back) * SEGMENTS;
        const i = Math.min(SEGMENTS - 1, Math.floor(t)), f = t - i;
        const at = (axis: number) => edge.points[i * 3 + axis] * (1 - f) + edge.points[(i + 1) * 3 + axis] * f;
        const fade = 1 - k / trail;
        pos.setXYZ(drawn, at(0), at(1), at(2));
        col.setXYZ(drawn, p.color.r, p.color.g, p.color.b);
        size.setX(drawn, p.size * (0.35 + 0.65 * fade));
        alpha.setX(drawn, fade * fade);
        drawn++;
      }
      return true;
    });
    g.setDrawRange(0, drawn);
    for (const a of [pos, col, size, alpha]) {
      a.clearUpdateRanges();
      a.addUpdateRange(0, drawn * a.itemSize);
      a.needsUpdate = drawn > 0;
    }
  }
}
