// The busiest owners of external addresses; clicking one filters to it. Hidden
// unless the program was started with an ownership database.
import { press } from "./press";
import { formatBytes, shortOrg, type Snapshot } from "./types";

const SHOWN = 5;

export class Owners {
  private rendered = "";

  constructor(private root: HTMLElement, private search: HTMLInputElement) {
    root.parentElement!.hidden = true;
    const pick = (e: Event) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-owner]");
      if (!b) return;
      const query = `owner:${b.dataset.owner}`;
      this.search.value = this.search.value === query ? "" : query;
      this.search.dispatchEvent(new Event("input", { bubbles: true }));
    };
    // pointerdown beats the periodic redraw; click covers the keyboard.
    press(root, pick);
  }

  render(s: Snapshot) {
    const totals = new Map<string, number>();
    for (const h of s.hosts) if (h.org) {
      const owner = shortOrg(h.org); // one provider can hold several networks
      totals.set(owner, (totals.get(owner) ?? 0) + h.bytes);
    }
    const top = [...totals].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, SHOWN);
    const signature = JSON.stringify([this.search.value, top.map(([o, n]) => [o, formatBytes(n)])]);
    if (signature === this.rendered) return;
    this.rendered = signature;
    this.root.parentElement!.hidden = !top.length; // the whole section
    this.root.replaceChildren(...top.map(([org, bytes]) => {
      const b = document.createElement("button"), name = document.createElement("span"), size = document.createElement("span");
      b.className = "item";
      b.dataset.owner = org;
      b.title = org;
      b.setAttribute("aria-pressed", String(this.search.value === `owner:${org}`));
      name.textContent = org;
      size.textContent = formatBytes(bytes);
      size.className = "muted";
      b.append(name, size);
      return b;
    }));
  }
}
