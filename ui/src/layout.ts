// Which part of the window is left for the map once the header, panels, timeline
// and tables are in place.
import { panelHidden } from "./panels";

export interface Insets { left: number; right: number; top: number; bottom: number }

export function insets(): Insets {
  const narrow = innerWidth <= 760; // panels become a sheet along the bottom
  const open = (side: "left" | "right") => !panelHidden(side);
  const box = (id: string) => document.getElementById(id)!;
  const timeline = box("timeline").offsetHeight;
  const sheet = narrow && (open("left") || open("right")) ? innerHeight * 0.45 : 0;
  return {
    left: !narrow && open("left") ? 246 : 0,
    right: !narrow && open("right") ? 324 : 0,
    top: box("bar").getBoundingClientRect().bottom + 8,
    bottom: Math.max(box("dock").offsetHeight + (timeline ? timeline + 20 : 12), sheet ? sheet + timeline + 20 : 0),
  };
}
