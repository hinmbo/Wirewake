// The network's name in the header, and the list of saved networks behind it.
// Names come from the user, but are still only ever set as text.
import type { SavedNetwork, Source } from "./types";

type Send = (cmd: "network" | "record" | "drop", router: string, value?: number, name?: string) => void;

// Rows stay put while open, and only what the program changes is rewritten, so
// that typing and a half-confirmed deletion are left alone.
interface Row {
  root: HTMLElement; name: HTMLInputElement; tag: HTMLElement; about: HTMLElement;
  record: HTMLInputElement; remove: HTMLButtonElement;
  seen: { name?: string; off?: boolean };
  armed?: number; // the pending timer while a deletion awaits confirmation
}

const el = <K extends keyof HTMLElementTagNameMap>(tag: K, className = "", text = "") => {
  const e = document.createElement(tag);
  e.className = className;
  e.textContent = text;
  return e;
};

const day = (seconds: number) =>
  new Date(seconds * 1000).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

export class Networks {
  private source?: Source;
  private rows = new Map<string, Row>();
  private list = el("div", "list");

  constructor(private button: HTMLButtonElement, private dialog: HTMLDialogElement, private send: Send) {
    const close = el("button", "", "Close");
    close.type = "button";
    close.onclick = () => dialog.close();
    const foot = el("div", "foot");
    foot.append(close);
    dialog.append(el("h2", "", "Networks"), this.list,
      el("p", "muted", "Each is recognised by its router. With recording off, the map still works but no devices are saved or reported; turning it back on starts a fresh map."),
      foot);
    dialog.onclick = (e) => {
      if (e.target === dialog) dialog.close(); // a click on the backdrop
    };
    button.onclick = () => this.open();
  }

  private open() {
    if (!this.source?.networks?.length) return;
    this.rows.clear();
    this.list.replaceChildren();
    this.draw();
    this.dialog.showModal();
    // The usual reason to open it is to name the network just joined.
    const here = this.source.router ? this.rows.get(this.source.router) : undefined;
    if (here && !here.seen.name) here.name.focus();
  }

  update(source: Source) {
    this.source = source;
    const name = source.network || source.name;
    const [text, tip] =
      source.unrecognised ? [`${name} · network not recognised`, "No devices are recorded until the router is identified"]
      : source.not_recording ? [`${name} · not recording`, "Devices on this network are not saved or reported"]
      : source.router ? [`${name} ✎`, `${name}: your networks`]
      : [name, name]; // the header truncates, so the tooltip carries the whole name
    const b = this.button;
    b.disabled = !source.networks?.length;
    if (b.textContent !== text) { // rewriting would disturb a click
      b.textContent = text;
      b.title = tip;
    }
    if (this.dialog.open) this.draw();
  }

  private draw() {
    const saved = this.source?.networks ?? [];
    const kept = new Set(saved.map((n) => n.router));
    for (const [router, row] of this.rows) {
      if (!kept.has(router)) { row.root.remove(); this.rows.delete(router); }
    }
    for (const n of saved) this.fill(this.rows.get(n.router) ?? this.row(n.router), n);
  }

  private row(router: string): Row {
    const root = el("div", "net");
    const name = el("input"), tag = el("span", "tag"), about = el("div", "muted about"),
      record = el("input"), remove = el("button", "remove");
    name.maxLength = 40;
    name.autocomplete = "off";
    name.placeholder = "Unnamed network";
    name.setAttribute("aria-label", `Name of the network behind router ${router}`);
    name.onchange = () => this.send("network", router, undefined, name.value);
    name.onkeydown = (e) => {
      if (e.key === "Enter") name.blur();
    };
    record.type = "checkbox";
    record.onchange = () => this.send("record", router, record.checked ? 1 : 0);
    const check = el("label");
    check.append(record, " Record devices");
    remove.type = "button";
    const row: Row = { root, name, tag, about, record, remove, seen: {} };
    remove.onclick = () => {
      if (row.armed === undefined) {
        row.armed = window.setTimeout(() => {
          row.armed = undefined;
          this.draw();
        }, 4000);
        return this.draw();
      }
      clearTimeout(row.armed);
      row.armed = undefined;
      this.send("drop", router);
    };
    const top = el("div", "top"), bottom = el("div", "bottom");
    top.append(name, tag);
    bottom.append(check, remove);
    root.append(top, about, bottom);
    this.rows.set(router, row);
    this.list.append(root);
    return row;
  }

  private fill(row: Row, n: SavedNetwork) {
    const here = !!n.current && !this.source?.unrecognised;
    if (row.seen.name !== (n.name ?? "")) {
      row.seen.name = n.name ?? "";
      row.name.value = row.seen.name;
    }
    if (row.seen.off !== !!n.off) {
      row.seen.off = !!n.off;
      row.record.checked = !n.off;
    }
    row.tag.textContent = here ? "Connected" : "";
    const count = n.devices < 0 ? "list unreadable" : `${n.devices} saved ${n.devices === 1 ? "device" : "devices"}`;
    row.about.textContent = [`router ${n.router}`, count, here || !n.last ? "" : `last connected ${day(n.last)}`].filter(Boolean).join(" · ");
    // The network in use keeps its entry; only its devices can go, and only
    // once nothing would learn them straight back.
    const inUse = !!n.current;
    row.remove.textContent = row.armed !== undefined ? "Confirm delete" : inUse ? "Delete devices" : "Delete";
    row.remove.classList.toggle("armed", row.armed !== undefined);
    row.remove.disabled = n.devices < 0 || (inUse && (!n.off || !n.devices));
    row.remove.title = inUse && !n.off ? "Turn recording off first" : inUse ? "Delete this network's saved devices"
      : "Delete this network and its saved devices";
  }
}
