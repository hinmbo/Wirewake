// Remote access: pairing phones and other computers, from the page on the
// computer itself. Device names are typed by whoever pairs, so only textContent
// is used. The program does the real checking; this only asks it.
import { qrSvg } from "./qr";
import type { Source } from "./types";

type Info = Source["remote"];
interface Device { id: string; name: string; added: string; last: string }

const el = <K extends keyof HTMLElementTagNameMap>(tag: K, text = "", cls = "") => {
  const e = document.createElement(tag);
  if (text) e.textContent = text;
  if (cls) e.className = cls;
  return e;
};

const ago = (iso: string) => {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 90) return "just now";
  for (const [n, u] of [[86400, "day"], [3600, "hour"], [60, "minute"]] as const) {
    if (s >= n) { const k = Math.floor(s / n); return `${k} ${u}${k === 1 ? "" : "s"} ago`; }
  }
  return "";
};

export class RemoteAccess {
  private state = el("div", "", "muted small");
  private finger = el("div", "", "muted small mono");
  private make = el("button", "Make a pairing link");
  private link = el("div");
  private list = el("div");
  private note = el("div", "", "muted small");
  private paired = -1;
  private timer = 0;
  private local = true; // false when this page is itself a paired device

  constructor(root: HTMLElement, private banner: HTMLElement) {
    this.make.type = "button";
    this.make.onclick = () => void this.newLink();
    this.note.setAttribute("aria-live", "polite");
    root.append(this.state, this.finger, this.make, this.note, this.link, this.list);
  }

  update(r: Info) {
    this.banner.hidden = !r;
    if (!r) {
      this.state.textContent = "Off. To see Wirewake from a phone on this network, start it with -remote 8443, or install the service with -r 8443.";
      this.finger.textContent = "";
      this.make.hidden = true;
      this.link.replaceChildren();
      this.list.replaceChildren();
      this.paired = -1;
      return;
    }
    this.state.textContent = `On, at ${r.addr}. Only devices you pair can use it.`;
    this.finger.textContent = `Certificate fingerprint (SHA-256): ${r.fingerprint}`;
    this.make.hidden = !this.local;
    if (r.paired !== this.paired) {
      this.paired = r.paired;
      void this.refresh();
    }
  }

  private async newLink() {
    this.note.textContent = "";
    try {
      const r = await fetch("/remote/pair", { method: "POST" });
      if (!r.ok) throw new Error(String(r.status));
      const { url, expires } = (await r.json()) as { url: string; expires: number };
      const text = el("div", url, "pairlink");
      const count = el("div", "", "muted small");
      const hint = el("div", "Scan this with the phone's camera, or type the address. Your phone will warn that the certificate is not trusted: compare its fingerprint with the one above, then continue. The link works once.", "muted small");
      this.link.replaceChildren(qrSvg(url), text, count, hint);
      window.clearInterval(this.timer);
      const tick = () => {
        const left = Math.round(expires - Date.now() / 1000);
        if (left <= 0) {
          window.clearInterval(this.timer);
          this.link.replaceChildren(el("div", "That link has expired. Make a new one.", "muted small"));
        } else count.textContent = `Expires in ${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
      };
      tick();
      this.timer = window.setInterval(tick, 1000);
    } catch {
      this.note.textContent = "Could not make a link.";
    }
  }

  private async refresh() {
    try {
      const r = await fetch("/remote/devices");
      if (r.status === 404) {
        this.local = false; // this page is a paired device
        this.make.hidden = true;
        this.list.replaceChildren(el("div", "Pairing and unpairing happen on the computer running Wirewake.", "muted small"));
        return;
      }
      if (r.ok) this.show((await r.json()) as Device[] | null);
    } catch { /* try again at the next change */ }
  }

  private show(devices: Device[] | null) {
    const rows = (devices ?? []).map((d) => {
      const row = el("div", "", "pairedrow");
      const name = el("span", d.name, "name");
      const when = el("span", `paired ${ago(d.added)}, used ${ago(d.last)}`, "muted small");
      const b = el("button", "Unpair");
      b.type = "button";
      b.title = "Stops this device at once. Pair it again to let it back in.";
      b.onclick = () => void this.revoke(d);
      row.append(name, when, b);
      return row;
    });
    this.list.replaceChildren(el("h4", rows.length ? "Paired devices" : "No devices paired yet"), ...rows);
  }

  private async revoke(d: Device) {
    if (!confirm(`Unpair ${d.name}? It will be cut off at once.`)) return;
    try {
      const r = await fetch(`/remote/revoke?id=${encodeURIComponent(d.id)}`, { method: "POST" });
      if (r.ok) this.show((await r.json()) as Device[] | null);
    } catch { this.note.textContent = "Could not unpair."; }
  }
}
