// How each role looks: a solid core, a soft halo and, for hubs, orbit rings.
import * as THREE from "three";

export const ROLE_COLORS: Record<string, string> = {
  gateway: "#ffc56b", dns: "#ffe08a", mdns_chatter: "#6ff2b0", lan_host: "#6fc4ff",
  wan_peer: "#b79cff", multicast_group: "#45d6c4", unknown: "#8a93a8",
};

const cores: Record<string, THREE.BufferGeometry> = {
  gateway: new THREE.IcosahedronGeometry(1.7, 2),
  dns: new THREE.OctahedronGeometry(1.5),
  multicast_group: new THREE.TorusGeometry(1.1, 0.18, 10, 40),
  lan_host: new THREE.SphereGeometry(0.95, 24, 16),
  wan_peer: new THREE.SphereGeometry(0.7, 18, 12),
};
const ringGeometry = new THREE.TorusGeometry(1, 0.012, 6, 96);

export class NodeBody {
  readonly root = new THREE.Group();
  private core: THREE.Mesh<THREE.BufferGeometry, THREE.MeshStandardMaterial>;
  private halo: THREE.Sprite;
  private rings: THREE.Mesh<THREE.BufferGeometry, THREE.MeshBasicMaterial>[] = [];
  private role = "";
  private haloSize = 5;

  constructor(glow: THREE.Texture) {
    this.core = new THREE.Mesh(cores.lan_host, new THREE.MeshStandardMaterial({ transparent: true, roughness: 0.35, metalness: 0.15 }));
    this.halo = new THREE.Sprite(new THREE.SpriteMaterial({ map: glow, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending }));
    this.root.add(this.core, this.halo);
  }

  setRole(role: string) {
    if (role === this.role) return;
    this.role = role;
    const color = ROLE_COLORS[role] ?? ROLE_COLORS.unknown;
    this.core.geometry = cores[role] ?? cores.lan_host;
    this.core.material.color.set(color);
    this.core.material.emissive.set(color);
    this.halo.material.color.set(color);
    this.haloSize = role === "gateway" ? 13 : role === "dns" ? 8 : role === "wan_peer" ? 4 : 5.5;
    for (const r of this.rings.splice(0)) { this.root.remove(r); r.material.dispose(); }
    const radii = role === "gateway" ? [2.8, 3.7] : role === "dns" ? [2.4] : [];
    radii.forEach((radius, i) => {
      const ring = new THREE.Mesh(ringGeometry, new THREE.MeshBasicMaterial({ color, transparent: true, depthWrite: false }));
      ring.scale.setScalar(radius);
      ring.rotation.set(Math.PI / 2 + (i ? -0.5 : 0.35), i ? 0.4 : 0, 0);
      this.rings.push(ring);
      this.root.add(ring);
    });
  }

  update(alpha: number, flash: number, scale: number, spin: number, crowd: number) {
    this.root.scale.setScalar(scale);
    this.core.material.opacity = alpha;
    this.core.material.emissiveIntensity = (0.3 + flash * 0.4) * crowd;
    this.halo.material.opacity = alpha * alpha * (0.3 + flash * 0.25) * crowd * crowd;
    this.halo.scale.setScalar(this.haloSize * (1 + flash * 0.25));
    this.rings.forEach((r, i) => { r.material.opacity = alpha * 0.45; r.rotation.z = spin * (i ? -0.35 : 0.5); });
    if (this.role === "dns") this.core.rotation.y = spin * 0.6;
  }

  dispose() {
    this.core.material.dispose();
    this.halo.material.dispose();
    for (const r of this.rings) r.material.dispose();
  }
}
