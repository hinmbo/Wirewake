// What the user wrote about each device. Kept by the program, so the page asks
// for them again whenever the program says they changed.
export class Notes {
  private map = new Map<string, string>();
  private rev = -1;
  private asking = false;
  constructor(private changed: () => void) {}

  get(mac: string): string { return this.map.get(mac) ?? ""; }

  sync(rev: number) {
    if (rev === this.rev || this.asking) return;
    this.asking = true;
    void fetch("/notes")
      .then((r) => (r.ok ? (r.json() as Promise<Record<string, string>>) : null))
      .then((all) => {
        if (!all) return;
        this.map = new Map(Object.entries(all));
        this.rev = rev;
        this.changed();
      })
      .catch(() => {})
      .finally(() => (this.asking = false));
  }
}
