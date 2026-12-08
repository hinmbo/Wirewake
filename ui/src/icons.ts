// One small figure per role, used by the legend, the lists and the inspector.
// Each carries a drawing for both themes and the stylesheet shows one, so a
// theme switch needs no redraw. All markup here is fixed: the role only picks it.
import { ROLE_COLORS } from "./nodes";

// Observatory: glowing bodies, matching nodes.ts.
const halo = (c: string, r: number) => `<circle r="${r}" fill="${c}" opacity=".22"/>`;
const orb = (c: string, r: number) => `${halo(c, r + 3.5)}<circle r="${r}" fill="${c}"/>`;
const ring = (c: string, rx: number, ry: number, width = 1) =>
  `<ellipse rx="${rx}" ry="${ry}" fill="none" stroke="${c}" stroke-width="${width}" transform="rotate(-20)"/>`;
const gem = (r: number) => `M0 ${-r}L${r} 0L0 ${r}L${-r} 0Z`;

const glowing: Record<string, string> = {
  gateway: orb(ROLE_COLORS.gateway, 4.5) + ring(ROLE_COLORS.gateway, 9, 3.5),
  dns: `${halo(ROLE_COLORS.dns, 8)}<path d="${gem(6)}" fill="${ROLE_COLORS.dns}"/>` + ring(ROLE_COLORS.dns, 9, 3),
  mdns_chatter: orb(ROLE_COLORS.mdns_chatter, 4.5),
  lan_host: orb(ROLE_COLORS.lan_host, 4.5),
  wan_peer: orb(ROLE_COLORS.wan_peer, 3.5),
  multicast_group: ring(ROLE_COLORS.multicast_group, 7.5, 5, 2.2),
  unknown: orb(ROLE_COLORS.unknown, 4),
};

// Control room: the shapes flat.ts draws.
const hole = `style="fill:var(--hole)"`, line = `stroke="currentColor" stroke-width="1.5"`;
const dot = `<circle r="5" fill="currentColor"/>`;
const flat: Record<string, string> = {
  gateway: `<rect x="-7" y="-7" width="14" height="14" fill="currentColor"/><rect x="-2.5" y="-2.5" width="5" height="5" ${hole}/>`,
  dns: `<path d="${gem(7.5)}" fill="currentColor"/>`,
  mdns_chatter: `<circle r="4" fill="currentColor"/><circle r="7.5" fill="none" ${line}/>`,
  lan_host: dot,
  wan_peer: `<rect x="-4.5" y="-4.5" width="9" height="9" ${hole} ${line}/>`,
  multicast_group: `<circle r="5.5" ${hole} ${line}/>`,
  unknown: dot,
  spike: `<rect x="-7" y="-7" width="14" height="14" fill="none" stroke="#ffb020" stroke-width="1.5"/>`,
};

export function roleIcon(role: string): Element {
  const known = role in flat ? role : "unknown";
  const t = document.createElement("template");
  t.innerHTML = `<svg class="icon" viewBox="-10 -10 20 20" aria-hidden="true">` +
    `<g class="observatory-only">${glowing[known] ?? ""}</g><g class="control-only">${flat[known]}</g></svg>`;
  return t.content.firstElementChild!;
}
