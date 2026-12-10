// The programs on this computer that are using the network, busiest first;
// clicking one filters the map to the hosts it talks to. Hidden unless the
// program can see which program owns each connection.
import { press } from "./press";
import { formatBytes, programIndex, type Snapshot } from "./types";

const SHOWN = 8;

export class Programs {
  private rendered = "";

  constructor(private root: HTMLElement, private search: HTMLInputElement) {
    root.parentElement!.hidden = true;
    press(root, (e) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-program]");
      if (!b) return;
      const query = `program:${b.dataset.program}`;
      this.search.value = this.search.value === query ? "" : query;
      this.search.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  render(s: Snapshot) {
    const list = s.programs ?? [];
    programIndex.byHost.clear();
    for (const p of list) for (const id of p.peers ?? []) {
      const names = programIndex.byHost.get(id);
      if (names) names.push(p.name); else programIndex.byHost.set(id, [p.name]);
    }
    const top = list.slice(0, SHOWN);
    const signature = JSON.stringify([this.search.value, top.map((p) => [p.name, formatBytes(p.up), formatBytes(p.down), p.bps > 0])]);
    if (signature === this.rendered) return;
    this.rendered = signature;
    this.root.parentElement!.hidden = !s.source.programs; // shown even when quiet, so it is known to work
    if (!top.length) {
      const none = document.createElement("div");
      none.className = "muted small";
      none.textContent = "Nothing from this computer yet.";
      this.root.replaceChildren(none);
      return;
    }
    this.root.replaceChildren(...top.map((p) => {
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
}
