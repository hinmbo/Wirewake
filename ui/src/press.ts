// Acts on a press at once, so a list that redraws every second does not lose the
// row under the finger. A finger is different: it may be starting a scroll, so a
// touch only counts when it lifts nearly where it landed. Keyboard clicks work too.
export function press(root: HTMLElement, fn: (e: Event) => void) {
  let down: PointerEvent | null = null;
  const moved = (e: PointerEvent) => !down || Math.hypot(e.clientX - down.clientX, e.clientY - down.clientY) >= 10;
  root.addEventListener("pointerdown", (e) => {
    if (e.pointerType === "touch") down = e;
    else fn(e);
  });
  root.addEventListener("pointermove", (e) => { if (down && moved(e)) down = null; });
  root.addEventListener("pointerup", (e) => {
    const start = down;
    down = null;
    if (start && Math.hypot(e.clientX - start.clientX, e.clientY - start.clientY) < 10) fn(start);
  });
  root.addEventListener("pointercancel", () => (down = null));
  root.addEventListener("click", (e) => { if (e.detail === 0) fn(e); });
}
