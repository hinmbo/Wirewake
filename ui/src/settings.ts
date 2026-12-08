// The view's settings, remembered in this browser. Storage can be unavailable,
// so it is best effort. Theme, panels and notifications are kept elsewhere.
import type { SpeedMenu } from "./menu";

export interface Controls {
  idle: HTMLInputElement; // its maximum means never
  neighbors: HTMLInputElement;
  labels: HTMLInputElement;
  effects: HTMLInputElement;
  categories: Map<string, HTMLInputElement>; // checked means shown
  speed: SpeedMenu; // timeline playback; a replay's speed belongs to the program
}

const KEY = "view";
const OLD_EFFECTS = "effects"; // where this one setting used to be kept
const SPEEDS = [1, 2, 5, 10];

export function setDefaults(c: Controls) {
  c.idle.value = c.idle.max;
  c.neighbors.checked = c.labels.checked = c.effects.checked = true;
  for (const box of c.categories.values()) box.checked = true;
  c.speed.value = 1;
}

export const isDefault = (c: Controls) =>
  c.idle.value === c.idle.max && c.neighbors.checked && c.labels.checked && c.effects.checked &&
  c.speed.value === 1 && [...c.categories.values()].every((box) => box.checked);

export function loadSettings(c: Controls) {
  setDefaults(c);
  try {
    c.effects.checked = localStorage.getItem(OLD_EFFECTS) !== "off";
    const saved = JSON.parse(localStorage.getItem(KEY) ?? "null") as Record<string, unknown> | null;
    if (!saved) return;
    if (typeof saved.idle === "number") c.idle.value = String(saved.idle); // the slider keeps it in range
    for (const name of ["neighbors", "labels", "effects"] as const) {
      const on = saved[name];
      if (typeof on === "boolean") c[name].checked = on;
    }
    const hidden = new Set(Array.isArray(saved.hidden) ? saved.hidden : []);
    for (const [category, box] of c.categories) box.checked = !hidden.has(category);
    if (SPEEDS.includes(saved.speed as number)) c.speed.value = saved.speed as number;
  } catch { /* keep the defaults */ }
}

export function saveSettings(c: Controls) {
  try {
    localStorage.setItem(KEY, JSON.stringify({
      idle: Number(c.idle.value),
      neighbors: c.neighbors.checked,
      labels: c.labels.checked,
      effects: c.effects.checked,
      hidden: [...c.categories].filter(([, box]) => !box.checked).map(([category]) => category),
      speed: c.speed.value,
    }));
  } catch { /* not remembered */ }
}
