// Saving what is on screen: the map as a picture, and a device list as a file.

export function download(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const a = Object.assign(document.createElement("a"), { href: url, download: name });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

export const today = () => {
  const d = new Date(), p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
};

// A copy of a canvas on the page's own background, since the map is drawn
// without one. Anything else to draw (labels) is added by `extra`.
export function flatten(src: HTMLCanvasElement, extra?: (g: CanvasRenderingContext2D, ratio: number) => void): HTMLCanvasElement {
  const out = document.createElement("canvas");
  out.width = src.width;
  out.height = src.height;
  const g = out.getContext("2d")!;
  g.fillStyle = getComputedStyle(document.body).getPropertyValue("--bg").trim() || "#000";
  g.fillRect(0, 0, out.width, out.height);
  g.drawImage(src, 0, 0);
  extra?.(g, src.width / (src.clientWidth || innerWidth));
  return out;
}

// A small line in the corner, so a shared picture says what it is.
export function stamp(c: HTMLCanvasElement, text: string) {
  const g = c.getContext("2d")!, ratio = c.width / innerWidth;
  g.font = `${11 * ratio}px ui-monospace, monospace`;
  g.textAlign = "left";
  g.textBaseline = "bottom";
  g.fillStyle = "rgba(160,175,205,.75)";
  g.fillText(text, 12 * ratio, c.height - 10 * ratio);
}

export const savePng = (c: HTMLCanvasElement, name: string) =>
  new Promise<void>((done) => c.toBlob((b) => { if (b) download(b, name); done(); }, "image/png"));

// Spreadsheets run text that starts like a formula, and device names come from
// the network, so such text is made plain before it is written.
export function cell(v: string | number | boolean | undefined): string {
  let s = v === undefined ? "" : String(v);
  if (/^[=+\-@\t\r]/.test(s)) s = `'${s}`;
  return /[",\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}

export const csv = (rows: (string | number | boolean | undefined)[][]) => rows.map((r) => r.map(cell).join(",")).join("\r\n") + "\r\n";
