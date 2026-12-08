// Static scenery: nebula backdrop, starfield and the orbit chart under the map.
import * as THREE from "three";
import { WAN_RADIUS } from "./layout3d";

function canvas(size: number, paint: (g: CanvasRenderingContext2D, s: number) => void): THREE.CanvasTexture {
  const c = document.createElement("canvas");
  c.width = c.height = size;
  paint(c.getContext("2d")!, size);
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = THREE.SRGBColorSpace;
  return t;
}

function blob(g: CanvasRenderingContext2D, x: number, y: number, r: number, rgb: string, alpha: number) {
  const grad = g.createRadialGradient(x, y, 0, x, y, r);
  grad.addColorStop(0, `rgba(${rgb},${alpha})`);
  grad.addColorStop(1, `rgba(${rgb},0)`);
  g.fillStyle = grad;
  g.fillRect(x - r, y - r, r * 2, r * 2);
}

// Baked once, so the nebula costs nothing per frame.
export const nebula = () => canvas(1024, (g, s) => {
  g.fillStyle = "#03050c";
  g.fillRect(0, 0, s, s);
  blob(g, s * 0.2, s * 0.25, s * 0.5, "56,70,170", 0.22);
  blob(g, s * 0.82, s * 0.3, s * 0.42, "120,52,150", 0.17);
  blob(g, s * 0.65, s * 0.85, s * 0.5, "22,104,130", 0.15);
  blob(g, s * 0.45, s * 0.5, s * 0.35, "40,60,120", 0.12);
});

export const glowTexture = () => canvas(128, (g, s) => {
  const grad = g.createRadialGradient(s / 2, s / 2, 0, s / 2, s / 2, s / 2);
  grad.addColorStop(0, "rgba(255,255,255,0.9)");
  grad.addColorStop(0.2, "rgba(255,255,255,0.4)");
  grad.addColorStop(0.5, "rgba(255,255,255,0.09)");
  grad.addColorStop(1, "rgba(255,255,255,0)");
  g.fillStyle = grad;
  g.fillRect(0, 0, s, s);
});

export function stars(count = 2200): THREE.Points {
  const pos = new Float32Array(count * 3), col = new Float32Array(count * 3);
  let seed = 7;
  const rnd = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  for (let i = 0; i < count; i++) {
    const u = rnd() * 2 - 1, a = rnd() * Math.PI * 2, r = 280 + rnd() * 160;
    const q = Math.sqrt(1 - u * u);
    pos.set([Math.cos(a) * q * r, u * r, Math.sin(a) * q * r], i * 3);
    const b = 0.08 + rnd() ** 4 * 0.9, warm = rnd();
    col.set([b * (warm > 0.8 ? 1 : 0.8), b * 0.87, b * (warm > 0.8 ? 0.75 : 1)], i * 3);
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute("position", new THREE.BufferAttribute(pos, 3));
  g.setAttribute("color", new THREE.BufferAttribute(col, 3));
  return new THREE.Points(g, new THREE.PointsMaterial({ size: 1.6, sizeAttenuation: false, vertexColors: true, depthWrite: false }));
}

export function circle(radius: number, color: string, opacity: number): THREE.LineLoop {
  const pts = Array.from({ length: 128 }, (_, i) => {
    const a = (i / 128) * Math.PI * 2;
    return new THREE.Vector3(Math.cos(a) * radius, 0, Math.sin(a) * radius);
  });
  return new THREE.LineLoop(new THREE.BufferGeometry().setFromPoints(pts),
    new THREE.LineBasicMaterial({ color, transparent: true, opacity, depthWrite: false }));
}

export function chart(): THREE.Group {
  const group = new THREE.Group();
  for (const [r, o] of [[10, 0.2], [22, 0.14], [34, 0.1], [WAN_RADIUS - 4, 0.22], [WAN_RADIUS + 4, 0.22], [62, 0.07]]) {
    group.add(circle(r, "#6f8fd8", o));
  }
  const ticks: number[] = [];
  for (let i = 0; i < 180; i++) {
    const a = (i / 180) * Math.PI * 2, long = i % 15 === 0;
    const from = WAN_RADIUS + 4, to = from + (long ? 3 : 1);
    ticks.push(Math.cos(a) * from, 0, Math.sin(a) * from, Math.cos(a) * to, 0, Math.sin(a) * to);
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute("position", new THREE.Float32BufferAttribute(ticks, 3));
  group.add(new THREE.LineSegments(g, new THREE.LineBasicMaterial({ color: "#6f8fd8", transparent: true, opacity: 0.25, depthWrite: false })));
  return group;
}
