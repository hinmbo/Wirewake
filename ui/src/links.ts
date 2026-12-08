// All links share a handful of draw calls, one per width, instead of one object
// each. Brightness stands in for opacity.
import * as THREE from "three";
import { LineSegments2 } from "three/examples/jsm/lines/LineSegments2.js";
import { LineSegmentsGeometry } from "three/examples/jsm/lines/LineSegmentsGeometry.js";
import { LineMaterial } from "three/examples/jsm/lines/LineMaterial.js";

export const SEGMENTS = 24;
const CAPACITY = 800; // the server shows at most 700 flows
const WIDTHS = [1.1, 1.9, 2.9, 4.2, 6];
export const SELECTED = WIDTHS.length - 1;

class Batch {
  readonly line: LineSegments2;
  private pos = new Float32Array(CAPACITY * SEGMENTS * 6);
  private col = new Float32Array(CAPACITY * SEGMENTS * 6);
  private used = 0; // links written this frame

  constructor(width: number) {
    const g = new LineSegmentsGeometry();
    g.setPositions(this.pos);
    g.setColors(this.col);
    for (const name of ["instanceStart", "instanceColorStart"]) {
      (g.getAttribute(name) as THREE.InterleavedBufferAttribute).data.setUsage(THREE.DynamicDrawUsage);
    }
    g.instanceCount = 0;
    // Max blending keeps overlapping segment joints from showing as beads.
    const m = new LineMaterial({
      linewidth: width, vertexColors: true, transparent: true, depthWrite: false,
      blending: THREE.CustomBlending, blendEquation: THREE.MaxEquation,
    });
    this.line = new LineSegments2(g, m);
    this.line.frustumCulled = false;
  }

  begin() { this.used = 0; }

  // Colour fades toward the source end, so direction reads even when idle.
  add(points: Float32Array, color: THREE.Color, level: number) {
    if (this.used >= CAPACITY) return;
    let o = this.used++ * SEGMENTS * 6;
    for (let i = 0; i < SEGMENTS; i++, o += 6) {
      for (let k = 0; k < 6; k++) this.pos[o + k] = points[i * 3 + k];
      const a = level * (0.5 + 0.5 * (i / SEGMENTS)), b = level * (0.5 + 0.5 * ((i + 1) / SEGMENTS));
      this.col[o] = color.r * a; this.col[o + 1] = color.g * a; this.col[o + 2] = color.b * a;
      this.col[o + 3] = color.r * b; this.col[o + 4] = color.g * b; this.col[o + 5] = color.b * b;
    }
  }

  end(width: number, height: number) {
    const g = this.line.geometry as LineSegmentsGeometry;
    g.instanceCount = this.used * SEGMENTS;
    for (const name of ["instanceStart", "instanceColorStart"]) {
      const data = (g.getAttribute(name) as THREE.InterleavedBufferAttribute).data;
      data.clearUpdateRanges();
      data.addUpdateRange(0, this.used * SEGMENTS * 6);
      data.needsUpdate = this.used > 0;
    }
    (this.line.material as LineMaterial).resolution.set(width, height);
    this.line.visible = this.used > 0;
  }
}

export class Links {
  readonly group = new THREE.Group();
  private batches = WIDTHS.map((w) => new Batch(w));
  constructor() { for (const b of this.batches) this.group.add(b.line); }
  begin() { for (const b of this.batches) b.begin(); }
  add(bucket: number, points: Float32Array, color: THREE.Color, level: number) { this.batches[bucket].add(points, color, level); }
  end() { for (const b of this.batches) b.end(innerWidth, innerHeight); }
  static bucket(bps: number) { return Math.min(SELECTED - 1, Math.floor(Math.log10(1 + bps) / 1.6)); }
}
