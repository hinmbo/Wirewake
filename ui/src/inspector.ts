import { roleIcon } from "./icons";
import { csv, download, today } from "./capture";
import type { Notes } from "./notes";
import type { Tags } from "./tags";
import { daysHeard, loadPresence, Weeks } from "./presence";
import type { Selection } from "./scene3d";
import { press } from "./press";
import { programIndex, colorOf, formatBytes, hostTitle, isPrivateMac, PRIVATE_MAC, roleName, zoneName, protocolName, span, type Device, type Flow, type Host, type Snapshot } from "./types";

// Everything is built with textContent: hostnames are attacker-controlled.
function el(tag: string, text = "", className = ""): HTMLElement {
  const e = document.createElement(tag);
  e.textContent = text;
  e.className = className;
  return e;
}

function facts(rows: [string, string | undefined][]): HTMLElement {
  const dl = el("dl");
  for (const [k, v] of rows) if (v) dl.append(el("dt", k), el("dd", v));
  return dl;
}

const rate = (c: { bps: number; pps: number }) => `${formatBytes(c.bps)}/s · ${c.pps.toFixed(1)} pkt/s`;

// The buttons that act on one device, which a past view leaves unclickable.
const DEVICE_ACTIONS = '[data-action="forget"], [data-action="rename"], [data-action="note"], [data-action="tags"], [data-action="watch"], [data-action="merge"]';

const HISTORY = 200; // samples, about a minute at the default tick

// A filled line of recent byte rates, scaled to its own peak.
function spark(values: number[]): HTMLElement {
  const ns = "http://www.w3.org/2000/svg", W = 280, H = 44;
  const peak = Math.max(1, ...values);
  const xy = values.map((v, i) => `${(W - (values.length - 1 - i) * (W / (HISTORY - 1))).toFixed(1)},${(H - 2 - (v / peak) * (H - 6)).toFixed(1)}`);
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
  svg.setAttribute("preserveAspectRatio", "none");
  if (xy.length > 1) {
    const area = document.createElementNS(ns, "polygon");
    area.setAttribute("points", `${xy[0].split(",")[0]},${H} ${xy.join(" ")} ${W},${H}`);
    const line = document.createElementNS(ns, "polyline");
    line.setAttribute("points", xy.join(" "));
    svg.append(area, line);
  }
  const box = el("div", "", "spark");
  box.append(svg, el("span", `peak ${formatBytes(Math.max(0, ...values))}/s`, "muted"));
  return box;
}

export class Inspector {
  private rendered = "";
  private weeks = new Weeks();
  private history = new Map<string, number[]>(); // only what this page has seen
  private epoch = -1;
  private time = 0;
  private listing = false; // the known-device list, in place of the overview
  private current: Selection = null;
  private roles = new Map<string, string>(); // host ID to role, for the icons
  past = false; // showing an earlier moment: nothing here can be changed
  // The device being renamed. The panel stops redrawing so typing survives.
  private editing: { mac: string; view: string; kind: "name" | "note" | "tags" } | null = null;
  private latest: Snapshot | null = null;
  private exporting = false;

  constructor(private root: HTMLElement, private select: (s: Selection) => void, private forget: (mac: string) => void,
    private rename: (mac: string, name: string) => void, private watch: (mac: string, on: boolean) => void,
    private merge: (old: string, now: string) => void,
    private notes: Notes, private setNote: (mac: string, text: string) => void,
    private tags: Tags, private setTags: (mac: string, text: string) => void, private activeTag: () => string,
    private importCsv: () => void) {
    // One delegated handler survives the periodic re-rendering.
    const pick = (e: Event) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-id], [data-action]");
      if (!b || (b as HTMLButtonElement).disabled) return;
      const { action, id, kind, mac } = b.dataset;
      if (action === "forget") return this.forget(mac!);
      if (action === "merge") return this.merge(b.dataset.old!, mac!);
      if (action === "watch") return this.watch(mac!, b.dataset.on !== "true");
      if (action === "export") return void this.exportDevices();
      if (action === "import") return this.importCsv();
      if (action === "rename" || action === "note" || action === "tags" || action === "cancel") {
        e.preventDefault(); // or the press would take focus from the new input
        this.editing = action === "cancel" ? null : { mac: mac!, view: this.view(), kind: action === "note" ? "note" : action === "tags" ? "tags" : "name" };
        this.rendered = "";
        return this.select(this.current);
      }
      if (action) {
        this.listing = action === "devices";
        this.root.scrollTop = 0;
        return this.select(null); // selecting redraws
      }
      this.select({ kind: kind as "host" | "flow", id: id! });
    };
    // A finger landing on Forget may only be scrolling, so touch waits for the click.
    const forgets = (e: Event) => !!(e.target as HTMLElement).closest(DEVICE_ACTIONS);
    press(root, (e) => {
      if (!forgets(e) || ((e as PointerEvent).pointerType === "mouse" && (e as PointerEvent).button === 0)) pick(e);
    });
    root.addEventListener("click", (e) => {
      if (e.detail === 0 || (forgets(e) && (e as PointerEvent).pointerType !== "mouse")) pick(e);
    });
  }

  closeList() { this.listing = false; this.editing = null; }
  // Takes effect on the next redraw with nothing selected.
  openList() { this.listing = true; this.current = null; }

  private view() { return `${this.listing} ${this.current?.kind} ${this.current?.id}`; }

  private deviceButton(mac: string, action: "rename" | "note" | "tags" | "forget" | "watch" | "merge", text: string): HTMLElement {
    const b = this.button(text, action, "forget");
    b.dataset.mac = mac;
    return b;
  }

  private nameForm(d: Device, kind: "name" | "note" | "tags"): HTMLElement {
    const form = el("form", "", "rename"), input = document.createElement("input"), save = el("button", "Save", "forget");
    const note = kind === "note", tags = kind === "tags";
    input.type = "text";
    input.maxLength = note ? 200 : tags ? 120 : 40;
    input.placeholder = note ? "A note for this device" : tags ? "Tags, separated by commas" : "Your name for this device";
    input.setAttribute("aria-label", `${note ? "Note" : tags ? "Tags" : "Name"} for ${d.mac}`);
    input.value = note ? this.notes.get(d.mac) : tags ? this.tags.get(d.mac).join(", ") : d.label ?? "";
    if (tags) { // the tags already in use, to keep the spelling the same
      const list = document.createElement("datalist");
      list.id = "tagSuggestions";
      for (const { name } of this.tags.counts().values()) list.append(Object.assign(document.createElement("option"), { value: name }));
      input.setAttribute("list", list.id);
      form.append(list);
    }
    const close = () => {
      this.editing = null;
      this.rendered = "";
      this.select(this.current);
    };
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      if (note) this.setNote(d.mac, input.value);
      else if (tags) this.setTags(d.mac, input.value);
      else this.rename(d.mac, input.value);
      close();
    });
    input.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      e.stopPropagation(); // leave the selection alone
      close();
    });
    form.append(input, save, this.button("Cancel", "cancel", "forget"));
    return form;
  }


  private button(text: string, action: string, className = "item"): HTMLElement {
    const b = el("button", text, className);
    b.dataset.action = action;
    return b;
  }

  private watchButton(d: Device, which = ""): HTMLElement {
    const b = this.deviceButton(d.mac, "watch", `${d.watched ? "Watching" : "Watch"}${which}`);
    b.dataset.on = String(!!d.watched);
    b.classList.add("watch");
    b.setAttribute("aria-pressed", String(!!d.watched));
    b.title = d.watched ? "Stop watching this device" : "Notify me when this device shows up after being quiet";
    return b;
  }

  // Offered for a private address whose hostname an earlier, quiet device had.
  private mergeBlock(d: Device, s: Snapshot): HTMLElement[] {
    if (!d.same) return [];
    const other = s.devices.find((x) => x.mac === d.same);
    const called = other?.label || other?.name || d.same;
    const b = this.deviceButton(d.mac, "merge", `Same device as ${called}`);
    b.dataset.old = d.same;
    b.title = "Join the two: this address takes over the other one's name, watch, notes, tags and history, and the old entry goes.";
    const box = el("div", "", "sameas");
    box.append(el("div", `Same hostname as ${called}, which has gone quiet. Phones change their private address now and then, so this may be the same device. Anyone can copy a hostname, so only join them if you recognise it.`, "muted small"), b);
    return [box];
  }

  private forgetButton(mac: string, text: string): HTMLElement {
    const b = this.deviceButton(mac, "forget", text);
    b.title = `Forget ${mac}. It will alert again the next time it sends something.`;
    return b;
  }

  private devices(s: Snapshot, name: (id: string) => string): HTMLElement[] {
    const row = (d: Device) => {
      const label = d.label || d.name || (d.host_id ? name(d.host_id) : d.mac);
      const title = d.host_id ? this.item("host", d.host_id, label, d.new ? "new" : "")
        : el("div", label, "item away");
      const first = d.first
        ? `first seen ${new Date(d.first * 1000).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })}`
        : "first seen before dates were kept";
      const about = [d.label && d.name ? d.name : "", label === d.mac ? "" : d.mac, first, d.here ? "" : d.last ? `last seen ${span(s.time - d.last)} ago` : "last seen not recorded",
        isPrivateMac(d.mac) ? PRIVATE_MAC : ""].filter(Boolean).join(" · ");
      if (d.here) title.append(el("span", "Here now", "here"));
      const box = el("div", "", d.new ? "device new" : "device");
      const actions = el("div", "", "actions");
      const note = this.notes.get(d.mac), mine = this.tags.get(d.mac);
      actions.append(this.watchButton(d), this.deviceButton(d.mac, "rename", "Rename"),
        this.deviceButton(d.mac, "note", note ? "Edit note" : "Add note"),
        this.deviceButton(d.mac, "tags", mine.length ? "Edit tags" : "Add tags"), this.forgetButton(d.mac, "Forget"));
      box.append(title, el("div", about, "about"), ...this.mergeBlock(d, s), actions);
      if (note) box.insertBefore(el("div", note, "note"), actions);
      if (mine.length) box.insertBefore(this.pills(mine), actions);
      if (this.editing?.mac === d.mac) box.append(this.nameForm(d, this.editing.kind));
      return box;
    };
    const tag = this.activeTag();
    const shown = tag ? s.devices.filter((d) => this.tags.get(d.mac).some((t) => t.toLowerCase() === tag)) : s.devices;
    return [
      this.button("← Overview", "home"), el("h2", `Known devices (${s.device_count})`),
      ...(s.source.router ? [el("div", `On ${s.source.network || "this network"}. ${s.source.not_recording ? "Recording is off, so this list is not being updated." : "Each network keeps its own list; your names follow a device between them."}`, "muted small")] : []),
      el("div", "Watch a device to be told when it shows up after being quiet. Forgetting one makes it alert as new again.", "muted small"),
      ...(s.device_count ? [this.button("Export CSV", "export", "forget")] : []),
      this.button("Import CSV", "import", "forget"),
      ...(tag ? [el("div", `Showing devices tagged ${tag}. Click the tag again in the left panel to see them all.`, "muted small")] : []),
      ...(s.device_count ? shown.map(row) : [el("p", "None yet.", "muted")]),
      ...(tag && !shown.length ? [el("p", "No device has that tag.", "muted")] : []),
      ...(s.device_count > s.devices.length ? [el("p", `and ${s.device_count - s.devices.length} more`, "muted")] : []),
    ];
  }

  record(s: Snapshot) {
    if (s.epoch !== this.epoch) { this.history.clear(); this.epoch = s.epoch; }
    if (s.time === this.time) return; // paused or ended: the clock is still
    this.time = s.time;
    const alive = new Set([""]);
    const push = (key: string, v: number) => {
      const h = this.history.get(key) ?? [];
      h.push(v);
      if (h.length > HISTORY) h.shift();
      this.history.set(key, h);
      alive.add(key);
    };
    push("", s.totals.bps);
    for (const h of s.hosts) push(h.id, h.bps);
    for (const f of s.flows) push(`flow:${f.id}`, f.bps);
    for (const key of this.history.keys()) if (!alive.has(key)) this.history.delete(key);
  }

  // Sparklines are of live traffic, so they are left out of past views.
  traffic() { return this.spark(""); }
  private spark(key: string) { return this.past ? el("div") : spark(this.history.get(key) ?? []); }

  private item(kind: string, id: string, text: string, value: string, color?: string): HTMLElement {
    const b = el("button", "", "item");
    b.dataset.kind = kind;
    b.dataset.id = id;
    if (color) {
      const s = el("i", "", "swatch");
      s.style.background = s.style.color = color;
      b.append(s);
    } else if (kind === "host") b.append(roleIcon(this.roles.get(id) ?? "unknown"));
    b.append(el("span", text), el("span", value, "muted"));
    b.title = text;
    return b;
  }

  private title(h: Host): HTMLElement {
    const h2 = el("h2", "", "with-icon");
    h2.append(roleIcon(h.role_hint), el("span", hostTitle(h)));
    return h2;
  }

  render(s: Snapshot, selection: Selection) {
    this.latest = s;
    const hosts = new Map(s.hosts.map((h) => [h.id, h]));
    this.roles = new Map(s.hosts.map((h) => [h.id, h.role_hint]));
    const name = (id: string) => (hosts.has(id) ? hostTitle(hosts.get(id)!) : id);
    const host = selection?.kind === "host" ? hosts.get(selection.id) : undefined;
    const flow = selection?.kind === "flow" ? s.flows.find((f) => f.id === selection.id) : undefined;
    // Selecting something on the map leaves the list.
    if (selection && !this.current) this.listing = false;
    this.current = selection;
    if (this.past || (this.editing && this.editing.view !== this.view())) this.editing = null;
    // Leave a half-typed name alone.
    if (this.editing && this.root.querySelector("form.rename")) return;
    const out = host ? this.host(host, s, name) : flow ? this.flow(flow, name)
      : this.listing ? this.devices(s, name) : this.overview(s, name);
    if (this.past) {
      for (const n of out) {
        const controls = n.matches("button") ? [n] : [...n.querySelectorAll("button")];
        for (const b of controls) {
          if (b.matches(DEVICE_ACTIONS)) (b as HTMLButtonElement).disabled = true;
        }
      }
      out.unshift(el("div", "Viewing the past. Press Back to live to return.", "past-note"));
    }
    const html = out.map((n) => n.outerHTML).join("");
    if (html !== this.rendered) { // otherwise avoid scroll and hover churn
      this.rendered = html;
      this.root.replaceChildren(...out);
      this.root.querySelector<HTMLInputElement>("form.rename input")?.focus();
    }
    this.weeks.sync(this.root);
  }

  private flowItems(flows: Flow[], label: (f: Flow) => string): HTMLElement[] {
    return flows.slice(0, 14).map((f) => this.item("flow", f.id, label(f),
      f.bps > 0 ? `${formatBytes(f.bps)}/s` : formatBytes(f.bytes), colorOf(f.category)));
  }

  // New devices, or known ones back after a long absence.
  private alertList(s: Snapshot, name: (id: string) => string, back: boolean): HTMLElement[] {
    const list = s.alerts.filter((a) => !a.program && !!a.away === back).reverse();
    if (!list.length) return [];
    return [
      el("h3", `${back ? "Back after a while" : "New devices"} (${list.length})`),
      ...list.slice(0, 8).map((a) => this.item("host", a.host_id, name(a.host_id),
        a.away ? `${a.watched ? "quiet" : "away"} ${span(a.away)}` : a.random ? "private MAC"
          : new Date(a.time * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }))),
    ];
  }

  private overview(s: Snapshot, name: (id: string) => string): HTMLElement[] {
    const byBytes = [...s.flows].sort((a, b) => b.bytes - a.bytes);
    return [
      el("h2", "Overview"), el("div", "Click a node or link for details.", "muted"),
      this.button(`Known devices (${s.device_count}) →`, "devices", "devices-link"),
      ...this.alertList(s, name, false),
      ...this.alertList(s, name, true),
      ...(this.past ? [] : [el("h3", "Traffic, last minute"), this.spark("")]),
      el("h3", "Top hosts by volume"),
      ...s.hosts.slice(0, 10).map((h) => this.item("host", h.id, hostTitle(h), formatBytes(h.bytes))),
      el("h3", "Top conversations"),
      ...this.flowItems(byBytes, (f) => `${name(f.src_node)} → ${name(f.dst_node)}`),
    ];
  }

  private host(h: Host, s: Snapshot, name: (id: string) => string): HTMLElement[] {
    const flows = s.flows.filter((f) => f.src_node === h.id || f.dst_node === h.id).sort((a, b) => b.bytes - a.bytes);
    return [
      this.button("← Overview", "home"), this.title(h), this.spark(h.id),
      facts([
        ["Role (guess)", roleName(h.role_hint)], ["Zone", zoneName(h.subnet_id)], ["Your name", h.label], ["Your note", this.noteFor(s, h)], ["Tags", this.tagsFor(s, h)], ["Name", h.hostname], ["Also seen as", h.names?.filter((n) => n !== h.hostname).join(", ")], ["Addresses", h.ips?.join(", ")],
        ["MAC", h.macs?.join(", ")], ["Vendor", h.vendor], ["Serves", h.services?.map(protocolName).join(", ")], ["Programs here", programIndex.byHost.get(h.id)?.join(", ")],
        ["Owner", h.org], ["AS number", h.asn ? `AS${h.asn}` : undefined],
        ["Registered in", h.country ? `${h.country} (not necessarily where the server is)` : undefined],
        ["New device", !h.new_device ? undefined
          : s.alerts.some((a) => a.host_id === h.id && a.random) ? `Yes, with a ${PRIVATE_MAC}` : "Yes"],
        ["Rate", rate(h)], ["Total", `${formatBytes(h.bytes)} · ${h.packets} packets`], ["Idle", `${h.idle.toFixed(0)} s`],
      ]),
      ...s.devices.filter((d) => d.host_id === h.id).flatMap((d, _, all) => {
        if (this.editing?.mac === d.mac) return [this.nameForm(d, this.editing.kind)];
        const actions = el("div", "", "actions host-actions");
        const which = all.length > 1 ? ` ${d.mac}` : "";
        actions.append(this.watchButton(d, which), this.deviceButton(d.mac, "rename", d.label ? `Rename${which}` : `Name${which || " this device"}`),
          this.deviceButton(d.mac, "note", `${this.notes.get(d.mac) ? "Edit note" : "Add note"}${which}`),
          this.deviceButton(d.mac, "tags", `${this.tags.get(d.mac).length ? "Edit tags" : "Add tags"}${which}`), this.forgetButton(d.mac, `Forget${which}`));
        const week = el("div", "", "presence");
        week.dataset.mac = d.mac;
        return [...this.mergeBlock(d, s), actions, week];
      }),
      el("h3", `Conversations (${flows.length})`),
      ...this.flowItems(flows, (f) => {
        const out = f.src_node === h.id;
        return `${out ? "→" : "←"} ${name(out ? f.dst_node : f.src_node)} · ${protocolName(f.service ?? f.protocol)}`;
      }),
    ];
  }

  private pills(list: string[]): HTMLElement {
    const box = el("div", "", "tagpills");
    for (const t of list) box.append(el("span", t));
    return box;
  }

  // The notes on a host's devices, naming the device only if there are several.
  private noteFor(s: Snapshot, h: Host): string {
    const mine = s.devices.filter((d) => d.host_id === h.id && this.notes.get(d.mac));
    return mine.map((d) => (mine.length > 1 ? `${d.mac}: ` : "") + this.notes.get(d.mac)).join(" · ");
  }

  private tagsFor(s: Snapshot, h: Host): string {
    const mine = s.devices.filter((d) => d.host_id === h.id && this.tags.get(d.mac).length);
    return mine.map((d) => (mine.length > 1 ? `${d.mac}: ` : "") + this.tags.get(d.mac).join(", ")).join(" · ");
  }

  private async exportDevices() {
    const s = this.latest;
    if (this.exporting || !s) return;
    this.exporting = true;
    try {
      const hosts = new Map(s.hosts.map((h) => [h.id, h]));
      const when = (t?: number) => (t ? new Date(t * 1000).toISOString() : "");
      const rows: (string | number | boolean | undefined)[][] = [[
        "MAC", "Your name", "Note", "Tags", "Seen as", "Vendor", "Here now", "Watched", "First seen (UTC)", "Last heard (UTC)", "Days heard of the last 7",
      ]];
      const list = [...s.devices];
      const days: (number | "")[] = new Array(list.length).fill("");
      let next = 0; // a few at a time
      await Promise.all(Array.from({ length: 4 }, async () => {
        while (next < list.length) {
          const i = next++;
          const p = await loadPresence(list[i].mac);
          if (p) days[i] = daysHeard(p);
        }
      }));
      list.forEach((d, i) => rows.push([
        d.mac, d.label, this.notes.get(d.mac), this.tags.get(d.mac).join("; "), d.name, d.host_id ? hosts.get(d.host_id)?.vendor : "", !!d.here, !!d.watched,
        when(d.first), when(d.last), days[i],
      ]));
      download(new Blob(["\ufeff", csv(rows)], { type: "text/csv;charset=utf-8" }), `wirewake-devices-${today()}.csv`);
    } finally {
      this.exporting = false;
    }
  }

  private flow(f: Flow, name: (id: string) => string): HTMLElement[] {
    return [
      this.button("← Overview", "home"), el("h2", `${protocolName(f.category)} conversation`), this.spark(`flow:${f.id}`),
      this.item("host", f.src_node, name(f.src_node), "Client"),
      this.item("host", f.dst_node, name(f.dst_node), "Server"),
      facts([
        ["Protocol", protocolName(f.protocol)], ["Port", f.dst_port ? String(f.dst_port) : undefined], ["Service", f.service && protocolName(f.service)],
        ["Rate", rate(f)], ["Sent", formatBytes(f.fwd_bytes)], ["Received", formatBytes(f.rev_bytes)],
        ["Packets", String(f.packets)], ["Idle", `${f.idle.toFixed(0)} s`],
      ]),
    ];
  }
}
