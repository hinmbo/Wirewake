// Hiding the side panels and folding the left panel's sections. In a wide window
// both panels sit open and what you hide is remembered in this browser (storage
// can be unavailable, so best effort). In a compact one, such as half a screen,
// they would cover the map, so they open on request, one at a time.
type Side = "left" | "right";

const KEY = "panels";
let closed = new Set<string>(); // "left", "right" or a section's ID
let drawer: Side | null = null; // the panel open in a compact window
// Keep in step with the stylesheet.
const compact = matchMedia("(max-width: 1100px)");
export const isCompact = () => compact.matches;

function remember() {
  try { localStorage.setItem(KEY, JSON.stringify([...closed])); } catch { /* not remembered */ }
}

function apply() {
  for (const b of document.querySelectorAll<HTMLButtonElement>("#panels button")) {
    const hidden = panelHidden(b.dataset.panel as Side);
    document.body.classList.toggle(`hide-${b.dataset.panel}`, hidden);
    b.setAttribute("aria-pressed", String(!hidden));
  }
}

export const panelHidden = (side: Side) => (compact.matches ? drawer !== side : closed.has(side));

export function togglePanel(side: Side) {
  if (compact.matches) drawer = drawer === side ? null : side;
  else {
    if (!closed.delete(side)) closed.add(side);
    remember();
  }
  apply();
}

// Choosing something on the map should show its details. This is not saved.
export function revealDetails() {
  if (compact.matches) drawer = "right";
  else closed.delete("right");
  apply();
}

export function closeDrawer() {
  drawer = null;
  apply();
}

export function setupPanels() {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(KEY) ?? "[]");
    if (Array.isArray(saved)) closed = new Set(saved.map(String));
  } catch { /* keep everything open */ }
  for (const b of document.querySelectorAll<HTMLButtonElement>("#panels button")) {
    b.onclick = () => togglePanel(b.dataset.panel as Side);
  }
  for (const d of document.querySelectorAll<HTMLDetailsElement>("#filters details")) {
    d.open = !closed.has(d.id);
    d.ontoggle = () => {
      if (d.open) closed.delete(d.id);
      else closed.add(d.id);
      remember();
    };
  }
  compact.onchange = closeDrawer;
  apply();
}
