// A speed picker styled like the rest of the page. A native select draws its
// open list with the system's look, which the themes cannot fully reach.
const text = (n: number) => `${n}×`;

export class SpeedMenu {
  readonly button = document.createElement("button");
  onchange?: (speed: number) => void;
  private list = document.createElement("div");
  private current = 1;

  // The list lives on the body so that a scrolling header cannot clip it.
  constructor(speeds: number[], label: string) {
    this.button.type = "button";
    this.button.className = "speed";
    this.button.title = label;
    this.button.setAttribute("aria-haspopup", "menu");
    this.button.setAttribute("aria-expanded", "false");
    this.list.className = "menu";
    this.list.setAttribute("role", "menu");
    this.list.setAttribute("aria-label", label);
    this.list.hidden = true;
    for (const n of speeds) {
      const item = document.createElement("button");
      item.type = "button";
      item.textContent = text(n);
      item.dataset.speed = String(n);
      item.setAttribute("role", "menuitemradio");
      item.onclick = () => {
        this.value = n;
        this.close(true);
        this.onchange?.(n);
      };
      this.list.append(item);
    }
    document.body.append(this.list);
    this.value = 1;

    this.button.onclick = () => (this.list.hidden ? this.open() : this.close(true));
    this.list.addEventListener("keydown", (e) => {
      const items = [...this.list.children] as HTMLButtonElement[];
      const i = items.indexOf(document.activeElement as HTMLButtonElement);
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length].focus();
      } else if (e.key === "Escape" || e.key === "Tab") this.close(true);
      else return;
      if (e.key !== "Tab") e.preventDefault();
      e.stopPropagation(); // leave the selection and the timeline alone
    });
    addEventListener("pointerdown", (e) => {
      const at = e.target as Node;
      if (!this.list.contains(at) && !this.button.contains(at)) this.close();
    });
    addEventListener("resize", () => this.close());
  }

  get value() { return this.current; }

  // A speed given on the command line may not be in the list; it still shows.
  set value(n: number) {
    this.current = n;
    this.button.textContent = `${text(n)} ▾`;
    for (const item of this.list.children) {
      item.setAttribute("aria-checked", String(Number((item as HTMLElement).dataset.speed) === n));
    }
  }

  // Opens below the button, or above it when there is no room below.
  private open() {
    this.list.hidden = false;
    this.button.setAttribute("aria-expanded", "true");
    const at = this.button.getBoundingClientRect();
    const { offsetWidth: w, offsetHeight: h } = this.list;
    this.list.style.minWidth = `${at.width}px`;
    this.list.style.left = `${Math.max(8, Math.min(at.left, innerWidth - Math.max(w, at.width) - 8))}px`;
    this.list.style.top = `${at.bottom + 4 + h <= innerHeight ? at.bottom + 4 : at.top - 4 - h}px`;
    (this.list.querySelector<HTMLElement>('[aria-checked="true"]') ?? this.list.querySelector("button"))?.focus();
  }

  private close(refocus = false) {
    if (this.list.hidden) return;
    this.list.hidden = true;
    this.button.setAttribute("aria-expanded", "false");
    if (refocus) this.button.focus();
  }
}
