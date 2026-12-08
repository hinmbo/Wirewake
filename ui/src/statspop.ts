// The numbers in the top bar, opened up. A pill in the bar; a small panel under it.
import { count, formatBytes, hostTitle, span, type Snapshot } from "./types";
import type { Selection } from "./scene3d";

const row = (k: string, v: string) => {
  const dt = Object.assign(document.createElement("dt"), { textContent: k });
  const dd = Object.assign(document.createElement("dd"), { textContent: v });
  return [dt, dd];
};

export class StatsPop {
  private shown = "";

  constructor(private button: HTMLButtonElement, private pop: HTMLElement, private spark: () => HTMLElement,
    private select: (s: Selection) => void) {
    button.onclick = () => (this.pop.hidden ? this.open() : this.close());
    // A click elsewhere puts it away; one inside it does not.
    addEventListener("pointerdown", (e) => {
      const t = e.target as Node;
      if (!pop.hidden && !pop.contains(t) && !button.contains(t)) this.close();
    });
    pop.addEventListener("click", (e) => {
      const b = (e.target as HTMLElement).closest<HTMLElement>("[data-id]");
      if (b) this.select({ kind: "host", id: b.dataset.id! });
    });
  }

  get isOpen() { return !this.pop.hidden; }
  open() { this.pop.hidden = false; this.button.setAttribute("aria-expanded", "true"); this.shown = ""; }
  close() { this.pop.hidden = true; this.button.setAttribute("aria-expanded", "false"); }

  update(s: Snapshot) {
    if (this.pop.hidden) return;
    const t = s.totals, here = s.devices.filter((d) => d.here).length;
    const busiest = s.hosts.reduce<Snapshot["hosts"][number] | undefined>((a, h) => (h.bps > (a?.bps ?? 0) ? h : a), undefined);
    const src = s.source;
    const where = src.mode === "live" ? `Listening on ${src.name}` : src.mode === "replay" ? `Replaying ${src.name}` : "Generated traffic";
    const head = (text: string) => Object.assign(document.createElement("h3"), { textContent: text });
    const list = (rows: string[][]) => {
      const dl = document.createElement("dl");
      for (const [k, v] of rows) dl.append(...row(k, v));
      return dl;
    };
    const out: HTMLElement[] = [
      head("Traffic now"),
      list([["Rate", `${formatBytes(t.bps)}/s · ${Math.round(t.pps)} pkt/s`]]),
      this.spark(),
      head("Right now"),
      list([["Hosts", String(t.hosts)], ["Conversations", String(t.flows)],
        ["Devices", `${s.device_count} known${here ? `, ${here} here` : ""}`]]),
    ];
    if (busiest && busiest.bps > 0) {
      const b = Object.assign(document.createElement("button"), { className: "item", type: "button" });
      b.dataset.id = busiest.id;
      b.append(Object.assign(document.createElement("span"), { textContent: hostTitle(busiest) }),
        Object.assign(document.createElement("span"), { className: "muted", textContent: `${formatBytes(busiest.bps)}/s` }));
      b.title = "Busiest host right now. Click to select it.";
      out.push(head("Busiest host"), b);
    }
    out.push(head("Since the start"), list([
      ["Total", `${formatBytes(t.bytes)} · ${t.packets.toLocaleString()} packets`],
      ["Source", where],
      ...(s.history ? [["Timeline", `${span(s.history.to - s.history.from)} of history`]] : []),
    ]));
    if (t.dropped) {
      out.push(Object.assign(document.createElement("p"), {
        className: "muted small",
        textContent: `${count(t.dropped, "packet")} not counted: over a limit, or lost before reaching Wirewake. Totals are slightly low.`,
      }));
    }
    const html = out.map((n) => n.outerHTML).join("");
    if (html === this.shown) return; // a click in progress is left alone
    this.shown = html;
    this.pop.replaceChildren(...out);
  }
}
