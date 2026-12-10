// The record of alerts, newest first, for "what happened while I was out?".
// It is kept by the program, so the page asks for it again whenever the program
// says it changed, and only while the section is open.
import { csv, download, today } from "./capture";
import { press } from "./press";

interface Entry { time: number; kind: string; mac?: string; title: string; body?: string; network?: string }

const SHOWN = 60;
const KINDS: Record<string, string> = {
  new: "New device", back: "Back after a while", watched: "Watched device", newbusy: "New and busy",
  usage: "Busier than usual", night: "Overnight", program: "New program",
};

const when = (t: number) => new Date(t * 1000).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });

export class AlertHistory {
  private entries: Entry[] = [];
  private rev = -1;
  private wanted = 0;
  private asking = false;
  private filter = "";
  private readonly list = document.createElement("div");
  private readonly count = document.createElement("div");

  constructor(private section: HTMLDetailsElement, private box: HTMLElement, private search: HTMLInputElement,
    private clear: () => void) {
    section.hidden = true;
    const find = document.createElement("input");
    find.type = "search";
    find.placeholder = "Search alerts…";
    find.setAttribute("aria-label", "Search alerts");
    find.addEventListener("input", () => { this.filter = find.value.trim().toLowerCase(); this.draw(); });
    const save = document.createElement("button"), wipe = document.createElement("button");
    save.type = wipe.type = "button";
    save.textContent = "Export CSV";
    wipe.textContent = "Clear";
    wipe.title = "Forget the whole record";
    save.addEventListener("click", () => this.export());
    wipe.addEventListener("click", () => {
      if (window.confirm("Clear the whole record of alerts?")) { this.clear(); this.entries = []; this.draw(); }
    });
    const row = document.createElement("div");
    row.className = "row-buttons";
    row.append(save, wipe);
    this.count.className = "muted small";
    this.box.append(find, this.count, this.list, row);
    section.addEventListener("toggle", () => { if (section.open) this.ask(); });
    press(this.list, (e) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-mac]");
      if (!b?.dataset.mac) return;
      this.search.value = b.dataset.mac;
      this.search.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  // kept: the program records alerts; rev: how many changes it has made.
  sync(kept: boolean, rev: number) {
    this.section.hidden = !kept;
    this.wanted = rev;
    if (kept && this.section.open && rev !== this.rev) this.ask();
  }

  private ask() {
    if (this.asking || this.wanted === this.rev) return;
    this.asking = true;
    const rev = this.wanted;
    void fetch("/alerts")
      .then((r) => (r.ok ? (r.json() as Promise<Entry[]>) : null))
      .then((all) => { if (all) { this.entries = all; this.rev = rev; this.draw(); } })
      .catch(() => {})
      .finally(() => (this.asking = false));
  }

  private matching(): Entry[] {
    const q = this.filter;
    if (!q) return this.entries;
    return this.entries.filter((e) =>
      [e.title, e.body, e.network, e.mac, e.kind, KINDS[e.kind], when(e.time)].some((v) => v?.toLowerCase().includes(q)));
  }

  private draw() {
    const all = this.matching();
    this.count.textContent = !this.entries.length ? "Nothing recorded yet."
      : all.length > SHOWN ? `Showing the latest ${SHOWN} of ${all.length}. Export for the rest.` : `${all.length} recorded.`;
    this.list.replaceChildren(...all.slice(0, SHOWN).map((e) => {
      const item = document.createElement(e.mac ? "button" : "div");
      item.className = "item alertrow";
      if (e.mac) { (item as HTMLButtonElement).type = "button"; item.dataset.mac = e.mac; item.title = "Find this device"; }
      const head = document.createElement("span"), meta = document.createElement("span");
      head.textContent = e.title;
      meta.className = "muted small";
      meta.textContent = [when(e.time), e.network, e.body].filter(Boolean).join(" · ");
      item.append(head, meta);
      return item;
    }));
  }

  private export() {
    const rows = this.matching().map((e) => [new Date(e.time * 1000).toISOString(), e.kind, e.mac, e.title, e.body, e.network]);
    download(new Blob(["﻿", csv([["time (UTC)", "kind", "mac", "title", "details", "network"], ...rows])], { type: "text/csv;charset=utf-8" }),
      `wirewake-alerts-${today()}.csv`);
  }
}
