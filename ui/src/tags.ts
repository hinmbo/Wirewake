// The user's tags on devices ("kids", "work"). Kept by the program, so the page
// asks for them again whenever the program says they changed.
import { press } from "./press";
import { tagIndex } from "./types";

export class Tags {
  private rev = -1;
  private asking = false;
  silent: string[] = [];
  constructor(private changed: () => void) {}

  get(mac: string): string[] { return tagIndex.byMAC.get(mac) ?? []; }

  isSilent(mac: string): boolean {
    const quiet = new Set(this.silent.map((s) => s.toLowerCase()));
    return this.get(mac).some((t) => quiet.has(t.toLowerCase()));
  }

  // Every tag in use, with how many devices carry it; spelling follows the first seen.
  counts(): Map<string, { name: string; n: number }> {
    const out = new Map<string, { name: string; n: number }>();
    for (const list of tagIndex.byMAC.values()) {
      for (const t of list) {
        const key = t.toLowerCase(), have = out.get(key);
        if (have) have.n++;
        else out.set(key, { name: t, n: 1 });
      }
    }
    return out;
  }

  sync(rev: number, silent: string[]) {
    this.silent = silent;
    if (rev === this.rev || this.asking) return;
    this.asking = true;
    void fetch("/tags")
      .then((r) => (r.ok ? (r.json() as Promise<Record<string, string[]>>) : null))
      .then((all) => {
        if (!all) return;
        tagIndex.byMAC = new Map(Object.entries(all));
        this.rev = rev;
        this.changed();
      })
      .catch(() => {})
      .finally(() => (this.asking = false));
  }
}

// The Tags section of the left panel: tags to click to narrow the map and the
// device list to those devices, the way the owners do.
export class TagFilter {
  private rendered = "";

  constructor(private root: HTMLElement, private search: HTMLInputElement, private tags: Tags) {
    root.parentElement!.hidden = true;
    const pick = (e: Event) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-tag]");
      if (!b) return;
      const query = `tag:${b.dataset.tag}`;
      this.search.value = this.search.value.toLowerCase() === query.toLowerCase() ? "" : query;
      this.search.dispatchEvent(new Event("input", { bubbles: true }));
    };
    press(root, pick);
  }

  // The tag the search box is narrowed to, lower case, or "".
  static active(search: string): string {
    const q = search.trim().toLowerCase();
    return q.startsWith("tag:") ? q.slice(4).trim() : "";
  }

  render() {
    const counts = [...this.tags.counts().values()].sort((a, b) => b.n - a.n || a.name.localeCompare(b.name));
    const active = TagFilter.active(this.search.value);
    const signature = JSON.stringify([active, counts]);
    if (signature === this.rendered) return;
    this.rendered = signature;
    this.root.parentElement!.hidden = !counts.length;
    this.root.replaceChildren(...counts.map(({ name, n }) => {
      const b = document.createElement("button"), label = document.createElement("span"), count = document.createElement("span");
      b.className = "item";
      b.dataset.tag = name;
      b.title = `Show only devices tagged ${name}`;
      b.setAttribute("aria-pressed", String(active === name.toLowerCase()));
      label.textContent = name;
      count.textContent = String(n);
      count.className = "muted";
      b.append(label, count);
      return b;
    }));
  }
}

// In the Alerts section: tick the tags whose devices should not send desktop
// notifications. The banners in the page still show.
export class SilentTags {
  private rendered = "";

  constructor(private root: HTMLElement, private tags: Tags, private send: (tags: string[]) => void) {
    root.addEventListener("change", () => {
      const ticked = [...root.querySelectorAll<HTMLInputElement>("input:checked")].map((i) => i.value);
      this.send(ticked);
    });
  }

  render() {
    const names = new Map([...this.tags.counts()].map(([k, v]) => [k, v.name]));
    for (const s of this.tags.silent) if (!names.has(s.toLowerCase())) names.set(s.toLowerCase(), s); // still silenced, though no device has it
    const list = [...names].sort((a, b) => a[1].localeCompare(b[1]));
    const on = new Set(this.tags.silent.map((s) => s.toLowerCase()));
    const signature = JSON.stringify([list, [...on]]);
    this.root.hidden = !list.length;
    if (signature === this.rendered) return;
    this.rendered = signature;
    const head = Object.assign(document.createElement("div"), { className: "muted small", textContent: "No desktop notifications for devices tagged:" });
    this.root.replaceChildren(head, ...list.map(([key, name]) => {
      const label = document.createElement("label"), box = document.createElement("input");
      label.className = "row check";
      box.type = "checkbox";
      box.value = name;
      box.checked = on.has(key);
      label.append(box, name);
      return label;
    }));
  }
}
