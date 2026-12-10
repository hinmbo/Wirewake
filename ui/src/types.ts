// Mirrors the JSON produced by internal/model and internal/stream.
export interface Counters { packets: number; bytes: number; pps: number; bps: number }
export interface Host extends Counters {
  id: string; macs?: string[]; ips?: string[]; hostname?: string; names?: string[]; vendor?: string;
  subnet_id: string; role_hint: string; services?: string[]; idle: number;
  new_device?: boolean; label?: string; asn?: number; org?: string; country?: string;
}
export interface Flow extends Counters {
  id: string; src_node: string; dst_node: string; protocol: string; dst_port: number;
  service?: string; category: string; fwd_bytes: number; rev_bytes: number; idle: number;
}
export interface Subnet extends Counters { id: string; kind: string; members: number }
export interface Burst { edge_id: string; direction: "forward" | "reverse"; intensity: number; category: string }
export interface Source { mode: "live" | "replay" | "synthetic"; name: string; paused: boolean; ended: boolean; speed: number; notifies?: boolean; version?: string; muted_until?: number; notes_rev?: number; update_pending?: string; update_available?: string; tags_rev?: number; silent_tags?: string[]; quiet_hours?: { on: boolean; from: string; to: string; now: boolean }; remote?: { addr: string; fingerprint: string; paired: number }; rules?: { newbusy: boolean; usage: boolean; night: boolean; program: boolean }; programs?: boolean; alert_kept?: boolean; alert_rev?: number;
  router?: string; network?: string; unrecognised?: boolean; not_recording?: boolean; networks?: SavedNetwork[] }
export interface SavedNetwork { router: string; name?: string; devices: number; last?: number; off?: boolean; current?: boolean }
export interface Alert { id: number; time: number; host_id: string; mac: string; random: boolean; away?: number; watched?: boolean; rule?: "newbusy" | "usage" | "night"; detail?: string; same?: string; program?: string }
export interface Device { mac: string; host_id?: string; name?: string; label?: string; first?: number; new?: boolean; here?: boolean; last?: number; watched?: boolean; random?: boolean; same?: string }
export interface Program { name: string; up: number; down: number; bps: number; idle: number; peers?: string[] }
export interface Snapshot {
  type: "snapshot"; epoch: number; time: number;
  hosts: Host[]; subnets: Subnet[]; flows: Flow[]; bursts: Burst[];
  totals: Counters & { hosts: number; flows: number; dropped: number };
  source: Source;
  alerts: Alert[]; learning: number;
  devices: Device[]; device_count: number;
  programs?: Program[];
  history?: { from: number; to: number };
}

export const CATEGORY_COLORS: Record<string, string> = {
  tls: "#4aa8ff", quic: "#a77bff", dns: "#ffce5c", http: "#ff914d", arp: "#ff6fb5",
  discovery: "#52e69a", icmp: "#ff6161", tcp: "#a9bfe8", udp: "#38d9d0", other: "#8a93a8",
};
export const colorOf = (category: string) => CATEGORY_COLORS[category] ?? CATEGORY_COLORS.other;

// Registry names are codes ("CLOUDFLARENET"). The common providers get their
// usual names; anything else only loses the numbering suffixes, never guessed at.
const PROVIDERS: [RegExp, string][] = [
  [/^google/i, "Google"], [/^cloudflare/i, "Cloudflare"], [/^microsoft/i, "Microsoft"], [/^apple-/i, "Apple"],
  [/^amazon/i, "Amazon"], [/^akamai/i, "Akamai"], [/^fastly/i, "Fastly"], [/^facebook/i, "Meta"],
  [/^github/i, "GitHub"], [/^digitalocean/i, "DigitalOcean"], [/^hetzner/i, "Hetzner"], [/^ovh/i, "OVH"],
  [/^oracle/i, "Oracle"], [/^telegram/i, "Telegram"], [/^spotify/i, "Spotify"], [/^dropbox/i, "Dropbox"],
];

// The full description stays in the inspector.
export function shortOrg(org: string): string {
  const code = org.split(/ - |,/)[0].trim();
  const known = PROVIDERS.find(([pattern]) => pattern.test(code))?.[1];
  const name = known ?? (code.replace(/^AS-/i, "").replace(/(-(ASN?\d*|BLOCK|\d+))+$/i, "") || code);
  return name.length > 20 ? `${name.slice(0, 19)}…` : name;
}

// Long site names keep their end, which says whose they are.
const shortName = (name: string) => (name.length > 36 ? `…${name.slice(-35)}` : name);

export function hostTitle(h: Host): string {
  if (h.label) return h.label;
  if (h.hostname) return shortName(h.hostname);
  if (h.role_hint === "gateway") return h.ips?.[0] ? `Gateway · ${h.ips[0]}` : "Gateway";
  const address = h.ips?.[0] || h.macs?.[0] || h.id.replace(/^(ip|mac|group):/, "");
  return h.org ? `${address} · ${shortOrg(h.org)}` : address;
}

// The user's tags on devices, by MAC; kept up to date by the Tags class.
export const tagIndex = { byMAC: new Map<string, string[]>() };
const tagsOf = (h: Host) => (h.macs ?? []).flatMap((mac) => tagIndex.byMAC.get(mac) ?? []);

// Which programs on this computer talk to which hosts; kept up to date by the Programs class.
export const programIndex = { byHost: new Map<string, string[]>() };

// The search box, shared by every view. "owner:NAME" matches one owner exactly,
// and "tag:NAME" the devices with that tag.
export function matches(h: Host, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (q.startsWith("tag:")) {
    const tag = q.slice(4).trim();
    return !!tag && tagsOf(h).some((t) => t.toLowerCase() === tag);
  }
  if (q.startsWith("program:")) {
    const program = q.slice(8).trim();
    return !!program && (programIndex.byHost.get(h.id) ?? []).some((p) => p.toLowerCase() === program);
  }
  if (q.startsWith("owner:")) {
    const owner = q.slice(6).trim();
    return !!h.org && (shortOrg(h.org).toLowerCase() === owner || h.org.toLowerCase() === owner);
  }
  return [h.label, h.hostname, h.vendor, h.role_hint, roleName(h.role_hint), h.org, h.org && shortOrg(h.org), h.asn ? `as${h.asn}` : undefined,
    ...(h.names ?? []), ...tagsOf(h), ...(h.ips ?? []), ...(h.macs ?? []), ...(h.services ?? [])].some((v) => v?.toLowerCase().includes(q));
}

// The search box and the legend narrow the same set of hosts.
export interface Narrowing { search: string; role: string | null }
export const narrowing = (f: Narrowing) => !!(f.search.trim() || f.role);
export const included = (h: Host, f: Narrowing) =>
  (!f.role || h.role_hint === f.role) && (!f.search.trim() || matches(h, f.search));

// A length of time rounded down to its largest whole unit.
export function span(seconds: number): string {
  for (const [size, unit] of [[86400, "day"], [3600, "hour"], [60, "minute"]] as const) {
    const n = Math.floor(seconds / size);
    if (n >= 1) return count(n, unit);
  }
  return "under a minute";
}

export const PRIVATE_MAC = "private or virtual MAC";
// The locally administered bit: bit 1 of the first octet.
export const isPrivateMac = (mac: string) => (parseInt(mac.slice(0, 2), 16) & 2) !== 0;

export function formatBytes(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(2)} GB`;
  if (n >= 1e6) return `${(n / 1e6).toFixed(2)} MB`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)} kB`;
  return `${Math.round(n)} B`;
}

// What people read, as opposed to the identifiers the program uses.
const ROLE_NAMES: Record<string, string> = {
  gateway: "Gateway", dns: "DNS server", mdns_chatter: "mDNS device", lan_host: "LAN host",
  wan_peer: "External", multicast_group: "Multicast group", unknown: "Unknown",
};
export const roleName = (role: string) => ROLE_NAMES[role] ?? role;

const ZONE_NAMES: Record<string, string> = { wan: "External (WAN)", multicast: "Multicast and broadcast", l2: "Link layer" };
export const zoneName = (zone: string) => ZONE_NAMES[zone] ?? zone;

// Protocol and service names: acronyms in capitals, with the usual exceptions.
const SPECIAL: Record<string, string> = {
  quic: "QUIC", discovery: "Discovery", other: "Other", mdns: "mDNS", icmpv6: "ICMPv6", ipv6: "IPv6",
  "dhcp-server": "DHCP server", "dns-server": "DNS server",
};
export const protocolName = (name: string) => SPECIAL[name.toLowerCase()] ?? name.toUpperCase();

export const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;
