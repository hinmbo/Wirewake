// Quiet hours: a daily stretch when notifications are held. The program keeps
// and applies them, so they hold with this page closed.
type Hours = { on: boolean; from: string; to: string; now: boolean } | undefined;

export class QuietHours {
  constructor(private on: HTMLInputElement, private from: HTMLInputElement, private to: HTMLInputElement,
    private note: HTMLElement, private send: (on: boolean, hours: string) => void) {
    for (const input of [on, from, to]) input.addEventListener("change", () => this.changed());
  }

  private changed() {
    const { from, to } = this;
    if (from.value && to.value && from.value === to.value) {
      this.note.textContent = "Pick two different times.";
      return;
    }
    if (!from.value || !to.value) return; // half-typed
    this.send(this.on.checked, `${from.value}-${to.value}`);
  }

  update(h: Hours) {
    if (!h) return;
    // Leave alone whatever is being edited.
    const editing = (e: HTMLInputElement) => document.activeElement === e;
    if (!editing(this.on)) this.on.checked = h.on;
    if (!editing(this.from)) this.from.value = h.from;
    if (!editing(this.to)) this.to.value = h.to;
    this.from.disabled = this.to.disabled = !h.on;
    if (this.from.value !== this.to.value) {
      const text = h.on ? (h.now ? `Quiet now, until ${h.to}.` : `Quiet from ${h.from} to ${h.to}.`) : "";
      if (this.note.textContent !== text) this.note.textContent = text;
    }
  }
}
