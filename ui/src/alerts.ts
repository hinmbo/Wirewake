// New-device warnings: a banner in either theme and, if asked, a desktop
// notification. Device names come from the network, so only textContent is used.
import { QuietHours } from "./quiet";
import type { Selection } from "./scene3d";
import { hostTitle, span, type Alert, type Host, type Snapshot } from "./types";

const SHOWN = 3, NOTICE_MS = 8000;

interface Banner { alert: Alert; root: HTMLElement; title: HTMLElement; text: HTMLElement }

export class Alerts {
  private seen: Set<string> | null = null; // null until the first snapshot
  private banners: Banner[] = [];
  private more = document.createElement("div");
  private epoch = -1;
  private status = document.createElement("div"); // learning countdown, then a short notice
  private wasLearning = false;
  private until = 0; // when a pause on notifications ends
  private quietNow = false; // inside the daily quiet hours
  private noticeUntil = 0;

  constructor(private root: HTMLElement, private notify: HTMLInputElement, private note: HTMLElement,
    private select: (s: Selection) => void, private mute: HTMLElement, send: (mode: number) => void,
    private quiet: QuietHours, private noteOf: (mac: string) => string,
    private silent: (mac: string) => boolean) {
    for (const b of mute.querySelectorAll<HTMLButtonElement>("button")) b.onclick = () => send(Number(b.dataset.mute));
    this.more.className = "more";
    this.status.className = "status";
    this.status.setAttribute("aria-live", "off"); // a countdown is too chatty to announce
    let wanted = false;
    try { wanted = localStorage.getItem("notify") === "on"; } catch { /* keep off */ }
    notify.checked = wanted && "Notification" in window && Notification.permission === "granted";
    notify.onchange = () => void this.toggle();
  }

  private async toggle() {
    this.note.hidden = true;
    if (this.notify.checked) {
      const allowed = "Notification" in window && (await Notification.requestPermission()) === "granted";
      if (!allowed) {
        this.notify.checked = false;
        this.note.hidden = false;
        this.note.textContent = "This browser is not allowing notifications for this page.";
      }
    }
    try { localStorage.setItem("notify", this.notify.checked ? "on" : "off"); } catch { /* not remembered */ }
  }

  // The program keeps the pause, so that it holds with the page closed. It
  // only matters while something would send notifications.
  private muting(until: number) {
    this.until = until;
    this.mute.hidden = !this.notify.checked;
    const at = new Date(until * 1000);
    const day = at.toDateString() === new Date().toDateString() ? "" : " tomorrow";
    const text = until
      ? `Paused until ${at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}${day}`
      : "Pause for";
    const state = this.mute.querySelector("span")!;
    if (state.textContent !== text) state.textContent = text; // announced once
    for (const b of this.mute.querySelectorAll<HTMLButtonElement>("button")) {
      b.hidden = (b.dataset.mute === "0") !== !!until;
    }
  }

  // When the program sends notifications itself, the page must not send a second.
  private delegated() {
    if (this.notify.disabled) return;
    this.notify.disabled = true;
    this.notify.checked = true;
    this.note.hidden = false;
    this.note.textContent = "Sent by Wirewake itself, even with this page closed.";
  }

  apply(s: Snapshot) {
    if (s.source.notifies) this.delegated();
    else if (this.notify.disabled) {
      this.notify.disabled = this.notify.checked = false;
      this.note.hidden = true;
    }
    this.muting(s.source.muted_until ?? 0);
    this.quietNow = !!s.source.quiet_hours?.now;
    this.quiet.update(s.source.quiet_hours);
    const newRun = s.epoch !== this.epoch;
    if (newRun) {
      this.epoch = s.epoch;
      this.banners = [];
      this.wasLearning = false;
      this.noticeUntil = 0;
    }
    this.progress(s, newRun);
    // A forgotten device takes its banner with it.
    this.banners = this.banners.filter((b) => s.alerts.some((a) => a.id === b.alert.id));
    const hosts = new Map(s.hosts.map((h) => [h.id, h]));
    // IDs restart with the program, so identify an alert by more than its ID.
    const key = (a: Alert) => `${a.id}:${a.mac}:${a.time}`;
    const first = this.seen === null;
    this.seen ??= new Set();
    for (const a of s.alerts) {
      if (this.seen.has(key(a))) continue;
      this.seen.add(key(a));
      if (first) continue; // already listed in the overview
      this.banners.unshift(this.banner(a));
      this.desktop(a, hosts.get(a.host_id), s.source.network);
    }
    // A name often arrives a moment after the device does.
    for (const b of this.banners) {
      const host = hosts.get(b.alert.host_id);
      const title = heading(b.alert, host), text = describe(b.alert, host);
      if (b.title.textContent !== title) b.title.textContent = title;
      if (b.text.textContent !== text) b.text.textContent = text;
    }
    this.draw();
  }

  private progress(s: Snapshot, newRun: boolean) {
    let text = "";
    const count = `${s.device_count} ${s.device_count === 1 ? "device" : "devices"}`;
    if (s.learning > 0) {
      this.wasLearning = true;
      text = `Learning your network: ${Math.ceil(s.learning)} s left. Devices seen now will not alert.`;
    } else if (this.wasLearning || (newRun && s.device_count > 0)) {
      text = this.wasLearning ? `Learned ${count}. New ones will now alert.` : `Watching for new devices: ${count} already known.`;
      this.wasLearning = false;
      this.noticeUntil = performance.now() + NOTICE_MS;
    }
    if (text) this.status.textContent = text;
    else if (performance.now() > this.noticeUntil) this.status.textContent = "";
  }

  private banner(alert: Alert): Banner {
    const root = document.createElement("div"), open = document.createElement("button"), close = document.createElement("button");
    const title = document.createElement("strong"), text = document.createElement("span");
    root.className = alert.away || alert.rule || alert.program ? "banner back" : "banner";
    open.append(title, text);
    open.className = "open";
    open.onclick = () => { if (alert.host_id) this.select({ kind: "host", id: alert.host_id }); };
    close.textContent = "×";
    close.className = "close";
    close.setAttribute("aria-label", "Dismiss");
    close.onclick = () => {
      this.banners = this.banners.filter((b) => b.root !== root);
      this.draw();
    };
    root.append(open, close);
    return { alert, root, title, text };
  }

  private draw() {
    const nodes: HTMLElement[] = this.banners.slice(0, SHOWN).map((b) => b.root);
    const hidden = this.banners.length - nodes.length;
    if (hidden > 0) {
      this.more.textContent = `and ${hidden} more`;
      nodes.push(this.more);
    }
    if (this.status.textContent) nodes.unshift(this.status);
    // Replacing unchanged nodes would drop focus and repeat announcements.
    if (nodes.length === this.root.childElementCount && nodes.every((n, i) => this.root.children[i] === n)) return;
    this.root.replaceChildren(...nodes);
  }

  private desktop(alert: Alert, host?: Host, network?: string) {
    if (this.until || this.quietNow || this.silent(alert.mac) || this.notify.disabled || !this.notify.checked || !("Notification" in window) || Notification.permission !== "granted") return;
    try {
      const title = alert.away || alert.rule || alert.program ? heading(alert, host) : `New device on ${network || "your network"}`;
      const body = [network && (alert.away || alert.rule || alert.program) ? network : "", describe(alert, host)].filter(Boolean).join(" · ");
      const note = this.noteOf(alert.mac).replace(/\s+/g, " ").trim();
      const text = note ? `${body}\nNote: ${note.length > 100 ? `${note.slice(0, 99)}…` : note}` : body;
      const n = new Notification(title, { body: text, tag: alert.mac || alert.program });
      n.onclick = () => {
        window.focus();
        if (alert.host_id) this.select({ kind: "host", id: alert.host_id });
        n.close();
      };
    } catch { /* some mobile browsers refuse; the banner remains */ }
  }
}

// The same wording as the notifications the program sends itself.
function heading(a: Alert, h?: Host): string {
  if (a.program) return "New program using the network";
  if (!a.away && !a.rule) return "New device";
  const vendor = !a.random && h?.vendor ? `${h.vendor} device` : undefined;
  const name = h?.label || h?.hostname || vendor || h?.ips?.[0] || (a.rule ? "A device" : "A known device");
  if (a.rule) {
    return `${name} ${a.rule === "newbusy" ? "is sending a lot, and is new" : a.rule === "usage" ? "is unusually busy" : "is active overnight"}`;
  }
  return `${name} ${a.watched ? "is here" : "is back"}`;
}

function describe(a: Alert, h?: Host): string {
  if (a.program) return `${a.program} had not used the network before.`;
  if (a.rule) return a.detail ?? "";
  if (a.away) return a.watched ? `Quiet for ${span(a.away)}` : `First heard in ${span(a.away)}`;
  const parts = [h ? hostTitle(h) : undefined, a.random ? "Private address" : h?.vendor, h?.ips?.[0], a.mac];
  return [...new Set(parts.filter(Boolean))].join(" · ");
}
