// The extra alerts, each switched on or off here. Only the names and plain
// descriptions live in the page; the program decides when one fires.
import type { Source } from "./types";

type State = NonNullable<Source["rules"]>;

const RULES: { id: keyof State; label: string; hint: string }[] = [
  { id: "newbusy", label: "A new device sends a lot at once", hint: "More than 250 kB to the internet in its first 10 minutes." },
  { id: "usage", label: "A watched device is far busier than usual", hint: "Five times its usual hour of traffic. Only for devices marked Watch." },
  { id: "night", label: "A usually quiet device is active overnight", hint: "Midnight to 6:00, for devices that were quiet on most nights this week." },
];

export class Rules {
  private boxes = new Map<keyof State, HTMLInputElement>();

  constructor(root: HTMLElement, private send: (rule: string, on: boolean) => void) {
    for (const r of RULES) {
      const label = document.createElement("label"), input = document.createElement("input"), hint = document.createElement("span");
      label.className = "row check";
      input.type = "checkbox";
      input.onchange = () => this.send(r.id, input.checked);
      hint.className = "muted small";
      hint.textContent = r.hint;
      label.append(input, ` ${r.label}`);
      root.append(label, hint);
      this.boxes.set(r.id, input);
    }
  }

  update(s?: State) {
    if (!s) return;
    for (const [id, box] of this.boxes) if (document.activeElement !== box) box.checked = !!s[id];
  }
}
