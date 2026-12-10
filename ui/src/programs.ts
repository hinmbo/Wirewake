// The programs on this computer that are using the network, busiest first;
// clicking one filters the map to the hosts it talks to. Below, what each moved
// in the past week. Hidden unless the program can see which program owns each
// connection.
import { press } from "./press";
import { formatBytes, programIndex, type Snapshot } from "./types";

const SHOWN = 8, WEEK_EVERY_MS = 60_000;

interface Week { name: string; bytes: number; last: number }

const line = (cls: string, a: string, b: string) => {
  const row = document.createElement("div"), x = document.createElement("span"), y = document.createElement("span");
  row.className = cls;
  x.textContent = a;
  y.textContent = b;
  y.className = "muted";
  row.append(x, y);
  return row;
};

export class Programs {
  private rendered = "";
  private live = document.createElement("div");
  private weekBox = document.createElement("div");
  private week: Week[] = [];
  private asked = -Infinity;
  private available = false;

  constructor(private root: HTMLElement, private search: HTMLInputElement) {
    const section = root.parentElement as HTMLDetailsElement;
    section.hidden = true;
    const head = document.createElement("div");
    head.className = "muted small";
    head.textContent = "Last 7 days";
    head.hidden = true;
    this.weekBox.append(head);
    root.append(this.live, this.weekBox);
    press(this.live, (e) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-program]");
      if (!b) return;
      const query = `program:${b.dataset.program}`;
      this.search.value = this.search.value === query ? "" : query;
      this.search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    section.addEventListener("toggle", () => { if (section.open) this.ask(true); });
  }

  render(s: Snapshot) {
    const list = s.programs ?? [];
    programIndex.byHost.clear();
    for (const p of list) for (const id of p.peers ?? []) {
      const names = programIndex.byHost.get(id);
      if (names) names.push(p.name); else programIndex.byHost.set(id, [p.name]);
    }
    this.available = !!s.source.programs;
    (this.root.parentElement as HTMLElement).hidden = !this.available;
    if (this.available) this.ask(false);
    const top = list.slice(0, SHOWN);
    const signature = JSON.stringify([this.search.value, top.map((p) => [p.name, formatBytes(p.up), formatBytes(p.down), p.bps > 0])]);
    if (signature === this.rendered) return;
    this.rendered = signature;
    if (!top.length) {
      const none = document.createElement("div");
      none.className = "muted small";
      none.textContent = "Nothing from this computer yet.";
      this.live.replaceChildren(none);
      return;
    }
    this.live.replaceChildren(...top.map((p) => {
      const b = document.createElement("button"), name = document.createElement("span"), size = document.createElement("span");
      b.className = "item";
      b.dataset.program = p.name;
      b.title = `${p.name}: sent ${formatBytes(p.up)}, received ${formatBytes(p.down)} since Wirewake started`;
      b.setAttribute("aria-pressed", String(this.search.value === `program:${p.name}`));
      name.textContent = p.name;
      size.textContent = p.bps > 0 ? `${formatBytes(p.bps)}/s` : formatBytes(p.up + p.down);
      size.className = "muted";
      b.append(name, size);
      return b;
    }));
  }

  // The week changes slowly, so it is asked for when the section is open.
  private ask(now: boolean) {
    const section = this.root.parentElement as HTMLDetailsElement;
    if (!section.open || performance.now() - this.asked < (now ? 0 : WEEK_EVERY_MS)) return;
    this.asked = performance.now();
    void fetch("/programs")
      .then((r) => (r.ok ? (r.json() as Promise<Week[]>) : null))
      .then((all) => { if (all) { this.week = all; this.drawWeek(); } })
      .catch(() => {});
  }

  private drawWeek() {
    const head = this.weekBox.firstElementChild as HTMLElement;
    head.hidden = !this.week.length;
    this.weekBox.replaceChildren(head, ...this.week.slice(0, SHOWN).map((w) => {
      const row = line("weekrow", w.name, formatBytes(w.bytes));
      row.title = `${w.name}: ${formatBytes(w.bytes)} in the past 7 days, last used ${new Date(w.last * 1000).toLocaleString()}`;
      return row;
    }));
  }
}
