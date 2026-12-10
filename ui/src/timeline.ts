// Looking back. The server keeps a snapshot a second; this picks which one the
// views show while live data keeps arriving underneath, and can play forward
// from there until it catches up.
import { SpeedMenu } from "./menu";
import { hostTitle, type Alert, type Snapshot } from "./types";

const clock = (t: number) => new Date(t * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const ago = (seconds: number) => `${Math.floor(seconds / 60)}:${String(Math.floor(seconds % 60)).padStart(2, "0")}`;

// Player icons, on a 24-unit square.
const ICONS = {
  play: "M7 5l12 7-12 7z",
  pause: "M7 5h3.6v14H7zM13.4 5H17v14h-3.6z",
  previous: "M5 5h2.6v14H5zM19 5v14l-10-7z",
  next: "M16.4 5H19v14h-2.6zM5 5l10 7-10 7z",
};
function icon(button: HTMLButtonElement, name: keyof typeof ICONS, label: string) {
  button.title = label;
  button.setAttribute("aria-label", label);
  if (button.dataset.icon === name) return; // rebuilding would disturb a click
  button.dataset.icon = name;
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg"), path = document.createElementNS(ns, "path");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  path.setAttribute("d", ICONS[name]);
  svg.append(path);
  button.replaceChildren(svg);
}

export class Timeline {
  private at: number | null = null; // time being viewed; null follows live
  private from = 0;
  private to = 0;
  private epoch = -1;
  private dragging = false;
  private loading = false;
  private playing: number | null = null; // the pending timer while playing
  private stepped = 0; // when playback last advanced
  private alerts: Alert[] = []; // new devices within the history, oldest first
  private play = document.createElement("button");
  private previous = document.createElement("button");
  private next = document.createElement("button");
  readonly speed = new SpeedMenu([1, 2, 5, 10], "Playback speed");
  private present = document.createElement("button");
  private range = document.createElement("input");
  private marks = document.createElement("div");
  private tip = document.createElement("div"); // the moment under the pointer
  private replay = false;
  private label = document.createElement("output");
  private flags = new Map<string, HTMLButtonElement>();

  // show receives a past snapshot, or null on returning to live.
  constructor(private root: HTMLElement, private show: (past: Snapshot | null) => void,
    private pick: (alert: Alert) => void) {
    this.range.type = "range";
    this.range.step = "1";
    this.range.setAttribute("aria-label", "Time shown, in seconds before now");
    this.marks.className = "marks";
    const track = document.createElement("div");
    track.className = "track";
    track.append(this.marks, this.range);
    this.play.className = "play";
    this.previous.className = this.next.className = "jump";
    icon(this.previous, "previous", "Previous device flag");
    icon(this.next, "next", "Next device flag");
    this.present.className = "live";
    this.tip.className = "tip";
    this.tip.hidden = true;
    track.append(this.tip);
    track.onpointermove = (e) => this.hover(e.clientX);
    track.onpointerleave = () => (this.tip.hidden = true);
    // As in a video player: the bar across the top; playback and the time on
    // the left under it, speed and the way back to the present on the right.
    const group = (name: string, ...children: HTMLElement[]) => {
      const el = document.createElement("div");
      el.className = name;
      el.append(...children);
      return el;
    };
    root.append(track, group("controls", this.play, this.previous, this.next, this.label,
      group("end", this.speed.button, this.present)));

    this.play.onclick = () => this.toggle();
    this.previous.onclick = () => this.jump(-1);
    this.next.onclick = () => this.jump(1);
    this.present.onclick = () => this.live();
    this.range.oninput = () => {
      const offset = Number(this.range.value);
      this.stop(); // taking the handle ends playback
      const span = -Number(this.range.min);
      this.fill(span ? 1 + offset / span : 1);
      if (offset >= 0) this.live();
      else this.seek(this.to + offset);
    };
    this.range.onpointerdown = () => (this.dragging = true);
    for (const type of ["pointerup", "pointercancel"]) addEventListener(type, () => (this.dragging = false));
  }

  get rewound() { return this.at !== null; }

  // Live pauses where it is; a paused past plays; playing pauses.
  toggle() {
    if (this.root.hidden || this.range.disabled) return;
    if (this.at === null) return this.seek(this.to);
    if (this.playing !== null) {
      this.stop();
      return this.draw();
    }
    this.stepped = performance.now();
    this.advance();
    this.draw();
  }

  // One second either way (the keyboard).
  step(seconds: number) {
    if (this.root.hidden || this.range.disabled) return;
    this.stop();
    const t = (this.at ?? this.to) + seconds;
    if (t >= this.to) this.live();
    else this.seek(t);
  }

  // History holds one snapshot a second, so playback moves in those steps,
  // faster at higher speeds. Time passed is measured, so a slow fetch skips
  // ahead instead of slowing the playback down.
  private advance() {
    const speed = this.speed.value;
    this.playing = window.setTimeout(() => {
      if (this.at === null) return this.stop();
      const now = performance.now(), t = this.at + ((now - this.stepped) / 1000) * speed;
      this.stepped = now;
      if (t >= this.to) return this.live(); // caught up
      this.seek(t);
      this.advance();
    }, 1000 / speed);
  }

  private stop() {
    if (this.playing !== null) clearTimeout(this.playing);
    this.playing = null;
  }

  // The new device before or after the moment shown.
  private neighbour(direction: 1 | -1): Alert | undefined {
    const here = this.at ?? this.to;
    // A jump lands a second after the device appeared, as its flag does.
    const found = this.alerts.filter((a) => {
      const gap = Math.min(this.to, Math.max(this.from, a.time + 1)) - here;
      return direction > 0 ? this.at !== null && gap > 0.5 : gap < -0.5;
    });
    return direction > 0 ? found[0] : found[found.length - 1];
  }

  private jump(direction: 1 | -1) {
    const alert = this.neighbour(direction);
    if (!alert) return;
    this.stop();
    this.pick(alert);
  }

  live() {
    this.stop();
    if (this.at === null) return;
    this.at = null;
    this.draw();
    this.show(null);
  }

  seek(t: number) {
    if (!this.to) return;
    this.at = Math.min(this.to, Math.max(this.from, t));
    this.draw();
    void this.load();
  }

  // The thumb's centre stays half its width inside the bar at either end.
  private hover(x: number) {
    const r = this.range.getBoundingClientRect();
    if (this.range.disabled || r.width <= 12) return;
    const f = Math.min(1, Math.max(0, (x - r.left - 6) / (r.width - 12)));
    const back = Math.round((1 - f) * (this.to - this.from));
    this.tip.hidden = false;
    this.tip.textContent = back < 1 ? this.presentName : `−${ago(back)} · ${clock(this.to - back)}`;
    const half = this.tip.offsetWidth / 2;
    this.tip.style.left = `${Math.min(r.width - half, Math.max(half, x - r.left))}px`;
  }

  // A capture file has a latest moment, but nothing live.
  private get presentName() { return this.replay ? "Latest" : "Live"; }

  // Takes every live snapshot.
  update(s: Snapshot) {
    this.replay = s.source.mode === "replay";
    if (s.epoch !== this.epoch) {
      this.epoch = s.epoch;
      this.live();
    }
    this.root.hidden = !s.history;
    if (!s.history) return this.live();
    ({ from: this.from, to: this.to } = s.history);
    // History is bounded, so a view left alone eventually falls off its end.
    if (this.at !== null && this.at < this.from) this.seek(this.from);
    this.flag(s);
    this.draw();
  }

  // One request at a time; whatever was asked for last wins.
  private async load() {
    if (this.loading) return;
    this.loading = true;
    try {
      for (let wanted = this.at; wanted !== null; wanted = this.at) {
        const response = await fetch(`/history?t=${wanted}`);
        if (!response.ok) throw new Error(response.statusText);
        const past = (await response.json()) as Snapshot;
        if (this.at === null) break;
        this.show(past);
        if (this.at === wanted) break;
      }
    } catch {
      this.live(); // the program restarted or went away
    } finally {
      this.loading = false;
    }
  }

  private flag(s: Snapshot) {
    const names = new Map(s.devices.map((d) => [d.mac, d.label || d.name]));
    const hosts = new Map(s.hosts.map((h) => [h.id, h]));
    const kept = new Set<string>();
    for (const a of s.alerts) {
      if (a.time < this.from - 1 || a.time > this.to + 1) continue;
      const key = `${a.id}:${a.mac}:${a.time}`;
      kept.add(key);
      let b = this.flags.get(key);
      if (!b) {
        b = document.createElement("button");
        b.className = "flag";
        b.onclick = () => {
          this.stop();
          this.pick(a);
        };
        this.flags.set(key, b);
        this.marks.append(b);
      }
      const host = hosts.get(a.host_id);
      b.classList.toggle("back", !!a.away);
      b.title = a.program ? `New program ${a.program} at ${clock(a.time)}` : `${a.watched ? "Watched device:" : a.away ? "Device back:" : "New device"} ${names.get(a.mac) || (host ? hostTitle(host) : a.mac)} at ${clock(a.time)}`;
      b.setAttribute("aria-label", b.title);
      b.style.setProperty("--at", String(Math.min(1, Math.max(0, (a.time - this.from) / Math.max(1, this.to - this.from)))));
    }
    this.alerts = s.alerts.filter((a) => a.time >= this.from - 1 && a.time <= this.to + 1)
      .sort((a, b) => a.time - b.time);
    for (const [key, b] of this.flags) if (!kept.has(key)) { b.remove(); this.flags.delete(key); }
  }

  // Where the played part ends. It follows the handle's centre, which stops
  // half a handle short of each end, but the bar itself fills right up.
  private fill(p: number) {
    this.root.style.setProperty("--fill-to", p >= 1 ? "100%" : p <= 0 ? "0%" : `calc(6px + ${p} * (100% - 12px))`);
  }

  private draw() {
    const span = Math.max(0, Math.round(this.to - this.from));
    this.range.min = String(-span);
    this.range.max = "0";
    this.range.disabled = this.play.disabled = span < 2;
    // Always there, as in a player: lit in the present, grey behind it.
    this.present.textContent = this.presentName;
    this.present.setAttribute("aria-pressed", String(this.at === null));
    this.present.title = this.at === null ? "Showing the present" : "Return to the present";
    // With no new device to go to, the jump buttons are only clutter.
    this.previous.hidden = this.next.hidden = !this.alerts.length;
    this.previous.disabled = !this.neighbour(-1);
    this.next.disabled = !this.neighbour(1);
    if (!this.dragging) this.range.value = String(this.at === null ? 0 : Math.round(this.at - this.to));
    const running = this.at === null || this.playing !== null;
    icon(this.play, running ? "pause" : "play", `${running ? "Pause" : "Play"} (Space)`);
    this.fill(span ? 1 + Number(this.range.value) / span : 1);
    this.label.textContent = this.at === null ? `${ago(span)} of history`
      : `−${ago(this.to - this.at)} · ${clock(this.at)}`;
    this.label.title = this.at === null ? "How far back the timeline reaches" : "The moment shown";
    document.body.classList.toggle("rewound", this.at !== null);
  }
}
