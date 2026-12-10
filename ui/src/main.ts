import "@fontsource-variable/space-grotesk";
import "@fontsource-variable/jetbrains-mono";
import "./style.css";
import { Alerts } from "./alerts";
import { Dock } from "./dock";
import { FlatView } from "./flat";
import { Inspector } from "./inspector";
import { insets } from "./layout";
import { Legend } from "./legend";
import { SpeedMenu } from "./menu";
import { Owners } from "./owners";
import { Programs } from "./programs";
import { AlertHistory } from "./alerthistory";
import { closeDrawer, isCompact, revealDetails, setupPanels, togglePanel } from "./panels";
import { Scene3D, type Selection } from "./scene3d";
import { Notes } from "./notes";
import { SilentTags, TagFilter, Tags } from "./tags";
import { plan, type Plan } from "./import";
import { QuietHours } from "./quiet";
import { StatsPop } from "./statspop";
import { savePng, stamp, today } from "./capture";
import { isDefault, loadSettings, saveSettings, setDefaults, type Controls } from "./settings";
import { Networks } from "./networks";
import { Timeline } from "./timeline";
import { CATEGORY_COLORS, formatBytes, count, protocolName, type Snapshot } from "./types";
import { RemoteAccess } from "./remote";
import { Rules } from "./rules";
import { connect } from "./wsClient";

const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T;

let latest: Snapshot | undefined; // what the views show: live, or a past moment
let now: Snapshot | undefined; // always the newest
let connected: boolean | undefined; // unknown until the first answer

const THEMES = ["observatory", "control"] as const;
let theme: (typeof THEMES)[number] = "observatory";

const select = (s: Selection) => {
  if (s) revealDetails();
  scene.select(s);
  flat.select(s);
  if (!latest) return;
  inspector.render(latest, s);
  if (theme === "control") dock.render(latest, true);
};
const scene = new Scene3D($("scene"), select);
// Both views and the tables share one set of filters.
const filters = scene.filters;
const flat = new FlatView($("flat"), filters, select, insets);
const notes = new Notes(() => {
  if (latest) inspector.render(latest, scene.selection);
});
const tags = new Tags(() => {
  if (latest) inspector.render(latest, scene.selection);
  tagFilter.render();
  silentTags.render();
  if (latest && search.value.trim().toLowerCase().startsWith("tag:")) owners.render(latest);
});
const inspector = new Inspector($("inspector"), select, (mac) => client.send("forget", undefined, mac),
  (mac, name) => client.send("name", undefined, mac, name), (mac, on) => client.send("watch", on ? 1 : 0, mac),
  (old, now) => client.send("merge", undefined, old, now),
  notes, (mac, text) => client.send("note", undefined, mac, text),
  tags, (mac, text) => client.send("tags", undefined, mac, text), () => TagFilter.active(search.value),
  () => $<HTMLInputElement>("importFile").click());
const dock = new Dock($("dock"), filters, select, () => scene.selection);
const view = () => (theme === "observatory" ? scene : flat);
const timeline = new Timeline($("timeline"), (past) => {
  inspector.past = dock.past = past !== null;
  const s = past ? withCurrentNames(past) : now;
  if (s) show(s, true);
  badge();
}, (a) => {
  timeline.seek(a.time + 1);
  if (a.host_id) select({ kind: "host", id: a.host_id });
});
// A banner is about the present, so opening one leaves the past.
const alerts = new Alerts($("banners"), $<HTMLInputElement>("notify"), $("notifyNote"), (s) => {
  timeline.live();
  select(s);
}, $("mute"), (mode) => client.send("mute", mode),
new QuietHours($<HTMLInputElement>("quietOn"), $<HTMLInputElement>("quietFrom"), $<HTMLInputElement>("quietTo"), $("quietNote"),
  (on, hours) => client.send("quiet", on ? 1 : 0, undefined, hours)), (mac) => notes.get(mac), (mac) => tags.isSilent(mac));
const rules = new Rules($("rulesBox"), (rule, on) => client.send("rule", on ? 1 : 0, undefined, rule));
const remoteAccess = new RemoteAccess($("remoteBox"), $("remoteOn"));
const owners = new Owners($("ownersBox"), $<HTMLInputElement>("search"));
const programs = new Programs($("programsBox"), $<HTMLInputElement>("search"));
const alertHistory = new AlertHistory($<HTMLDetailsElement>("sec-history"), $("historyBox"), $<HTMLInputElement>("search"),
  () => client.send("clearalerts"));
const tagFilter = new TagFilter($("tagsBox"), $<HTMLInputElement>("search"), tags);
const silentTags = new SilentTags($("silentTags"), tags, (list) => client.send("silence", undefined, undefined, list.join(",")));
const legend = new Legend($("legend"), filters);
const seenCategories = new Set<string>();
const categoryRows = new Map<string, HTMLElement>();

// Only the kinds of traffic that have turned up are worth a row.
function showSeen(s: Snapshot) {
  for (const f of s.flows) seenCategories.add(f.category in CATEGORY_COLORS ? f.category : "other");
  for (const [category, row] of categoryRows) row.hidden = !seenCategories.has(category);
  $("noTraffic").hidden = seenCategories.size > 0;
}

// Names given since then apply to the past too.
function withCurrentNames(past: Snapshot): Snapshot {
  const labels = new Map(now?.devices.map((d) => [d.mac, d.label]));
  for (const h of past.hosts) {
    const mac = h.macs?.find((m) => labels.has(m));
    if (mac) h.label = labels.get(mac);
  }
  return past;
}

function show(s: Snapshot, force = false) {
  latest = s;
  view().apply(s); // the hidden view catches up when it is shown
  inspector.render(s, scene.selection);
  if (theme === "control") dock.render(s, force);
  owners.render(s);
  programs.render(s);
  tagFilter.render();
  legend.render(s);
  showSeen(s);
  status(s);
}

// A clicked notification opens the page at #device=<MAC>: select that device,
// or show the device list if it has already left the map.
let wanted = new URLSearchParams(location.hash.slice(1)).get("device");
window.addEventListener("hashchange", () => {
  wanted = new URLSearchParams(location.hash.slice(1)).get("device");
});
function openWanted(s: Snapshot) {
  if (!wanted) return;
  const mac = wanted;
  wanted = null;
  history.replaceState(null, "", location.pathname + location.search);
  timeline.live();
  const host = s.hosts.find((h) => h.macs?.includes(mac));
  if (host) select({ kind: "host", id: host.id });
  else {
    inspector.openList();
    revealDetails();
    select(null);
  }
}

const client = connect(
  (s) => {
    now = s;
    alerts.apply(s); // warnings continue while looking back
    rules.update(s.source.rules, !!s.source.programs);
    remoteAccess.update(s.source.remote);
    inspector.record(s);
    dock.record(s);
    timeline.update(s);
    if (!timeline.rewound) show(s);
    else status(latest ?? s);
    openWanted(s);
  },
  (up) => {
    connected = up;
    if (!up) timeline.live(); // a restarted program has a different past
    badge();
  },
);

const replaySpeed = new SpeedMenu([0.5, 1, 2, 5, 10], "Replay speed");
$("restart").before(replaySpeed.button);

function setTheme(next: typeof theme) {
  theme = next;
  document.body.dataset.theme = next;
  for (const b of document.querySelectorAll<HTMLButtonElement>("#themes button")) {
    b.setAttribute("aria-pressed", String(b.dataset.theme === next));
  }
  scene.setActive(next === "observatory");
  flat.setActive(next !== "observatory");
  if (latest) {
    view().apply(latest);
    if (next === "control") dock.render(latest, true);
  }
  try { localStorage.setItem("theme", next); } catch { /* not remembered */ }
}
for (const b of document.querySelectorAll<HTMLButtonElement>("#themes button")) {
  b.onclick = () => setTheme(b.dataset.theme as typeof theme);
}
let saved: string | null = null;
try { saved = localStorage.getItem("theme"); } catch { /* keep the default */ }
setTheme(THEMES.find((t) => t === saved) ?? "observatory");

// Filter changes show in the tables at once, even while paused.
for (const type of ["input", "change"]) {
  $("filters").addEventListener(type, () => queueMicrotask(() => {
    if (latest && theme === "control") dock.render(latest, true);
  }));
}

// One place says what is on screen: the present, the past, or nothing current.
function badge() {
  const src = now?.source;
  const [text, kind, tip] =
    connected === undefined ? ["Connecting", "", "Connecting to Wirewake"]
    : !connected ? ["Reconnecting", "bad", "Lost contact with Wirewake"]
    : timeline.rewound ? ["Viewing the past", "past", "Return to the present"]
    : src?.ended ? ["Replay ended", "", "The capture file has played through"]
    : src?.paused ? ["Replay paused", "", "The capture file is paused"]
    : src?.mode === "replay" ? ["Replay", "ok", "Playing a capture file"]
    : src?.mode === "synthetic" ? ["Demo", "ok", "Generated traffic"]
    : ["Live", "ok", "Showing live traffic"];
  const b = $("conn");
  if (b.textContent === text) return; // rewriting would disturb a click
  b.textContent = text;
  b.className = `pill ${kind}`;
  b.title = tip;
}
$("conn").onclick = () => timeline.live(); // does nothing in the present

// Beside the badge: which network this is, and the saved ones.
const networks = new Networks($<HTMLButtonElement>("source"), $<HTMLDialogElement>("networks"),
  (cmd, router, value, name) => client.send(cmd, value, router, name));

const statsPop = new StatsPop($<HTMLButtonElement>("stats"), $("statsPop"), () => inspector.traffic(), select);

function status(s: Snapshot) {
  const src = (now ?? s).source; // playback controls always act on the present
  networks.update(src);
  notes.sync(src.notes_rev ?? 0);
  alertHistory.sync(!!src.alert_kept, src.alert_rev ?? 0);
  tags.sync(src.tags_rev ?? 0, src.silent_tags ?? []);
  silentTags.render();
  $("version").textContent = src.version ? `Wirewake v${src.version}` : "";
  // An update that is installed but not running yet.
  const pending = src.update_pending, news = $("pending");
  news.hidden = !pending;
  news.textContent = pending ? (pending === "?" ? "A newer version is installed. " : `v${pending} is installed. `) + "To use it, run: systemctl --user restart wirewake" : "";
  const available = src.update_available && /^[0-9][0-9A-Za-z.-]{0,20}$/.test(src.update_available) ? src.update_available : "";
  const avail = $("available");
  avail.hidden = !available;
  avail.textContent = available ? `v${available} is available. To update, run in a terminal: ~/.local/bin/wirewake update` : "";
  $("help").classList.toggle("pending", !!pending || !!available);
  $("help").title = pending ? "Help (an update is waiting for a restart)" : available ? "Help (a newer version is available)" : "Help and shortcuts (?)";
  badge();
  const t = s.totals;
  const dropped = t.dropped ? ` · ${t.dropped} over limit or lost` : "";
  const brief = `${count(t.hosts, "host")} · ${count(t.flows, "conversation")} · ${formatBytes(t.bps)}/s`;
  const [full, short] = $("stats").children;
  full.textContent = brief + dropped;
  short.textContent = `${formatBytes(t.bps)}/s`;
  $("stats").title = `${brief} · ${Math.round(t.pps)} pkt/s · ${formatBytes(t.bytes)} total${dropped}. Click for more.`;
  statsPop.update(s);
  const live = src.mode === "live";
  $("pause").textContent = src.paused ? "Resume replay" : "Pause replay";
  // Live traffic cannot pause; the timeline holds the view instead.
  $("playback").hidden = live;
  $<HTMLButtonElement>("pause").disabled = src.ended;
  replaySpeed.value = src.speed;
}

$("saveImage").onclick = async () => {
  const picture = await view().snapshot();
  stamp(picture, `Wirewake v${(now ?? latest)?.source.version ?? ""} · ${new Date().toLocaleString()}`);
  await savePng(picture, `wirewake-map-${today()}.png`);
};

$("pause").onclick = () => {
  if (now) client.send(now.source.paused ? "resume" : "pause");
};
replaySpeed.onchange = (speed) => client.send("speed", speed);
$("restart").onclick = () => client.send("restart");
$("home").onclick = () => view().home();

const categoryBoxes = new Map<string, HTMLInputElement>();
for (const [category, color] of Object.entries(CATEGORY_COLORS)) {
  const label = document.createElement("label");
  label.className = "row";
  const box = document.createElement("input");
  box.type = "checkbox";
  const swatch = document.createElement("i");
  swatch.className = "swatch";
  swatch.style.background = swatch.style.color = color;
  label.append(box, swatch, protocolName(category));
  $("categories").append(label);
  label.hidden = true;
  categoryRows.set(category, label);
  categoryBoxes.set(category, box);
}

// The view's settings are remembered; the search and the selection are not.
const controls: Controls = {
  idle: $<HTMLInputElement>("idle"),
  neighbors: $<HTMLInputElement>("neighbors"),
  labels: $<HTMLInputElement>("labels"),
  effects: $<HTMLInputElement>("effects"),
  categories: categoryBoxes,
  speed: timeline.speed,
};
const search = $<HTMLInputElement>("search");
const applySettings = () => {
  const { idle } = controls;
  const never = idle.value === idle.max;
  filters.maxIdle = never ? Infinity : Number(idle.value);
  $("idleOut").textContent = never ? "(off)" : `${idle.value} s`;
  filters.dimOthers = controls.neighbors.checked;
  filters.labels = controls.labels.checked;
  for (const [category, box] of controls.categories) {
    if (box.checked) filters.hidden.delete(category);
    else filters.hidden.add(category);
  }
  scene.setEffects(controls.effects.checked);
  document.body.classList.toggle("plain", !controls.effects.checked);
};
// Restore defaults is offered only when something differs, which also shows
// that a filter may be why something is missing.
const restore = $<HTMLButtonElement>("restore");
const offerRestore = () => {
  restore.disabled = isDefault(controls) && !search.value && !filters.role;
};
const changed = () => {
  applySettings();
  saveSettings(controls);
  offerRestore();
};
search.oninput = () => {
  filters.search = search.value;
  if (latest) { owners.render(latest); programs.render(latest); }
  tagFilter.render();
};
for (const type of ["input", "change"]) $("filters").addEventListener(type, changed);
controls.speed.onchange = changed;
restore.onclick = () => {
  setDefaults(controls);
  search.value = "";
  search.dispatchEvent(new Event("input", { bubbles: true }));
  legend.pick(null); // also tells the tables to follow
};
loadSettings(controls);
search.value = ""; // a browser may keep what was typed before a reload
applySettings();
offerRestore();
setupPanels();
// The header wraps in small windows; the panels start below wherever it ends.
new ResizeObserver(() => {
  document.documentElement.style.setProperty("--top", `${$("bar").getBoundingClientRect().bottom + 8}px`);
}).observe($("bar"));
const keys = $<HTMLDialogElement>("keys");
$("help").onclick = () => keys.showModal();
keys.onclick = (e) => {
  if (e.target === keys) keys.close(); // a click on the backdrop
};
addEventListener("keydown", (e) => {
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  if (keys.open || $<HTMLDialogElement>("networks").open || $<HTMLDialogElement>("importDlg").open) return; // a dialog closes itself on Escape
  if (e.key === "?" && !(e.target as HTMLElement).closest("input, textarea")) return keys.showModal();
  // Leave keys to a control that uses them itself.
  const at = e.target as HTMLElement;
  const busy = !!at.closest("input, select, textarea, button, summary, a");
  // A slider has no use for Space, and keeps focus after being dragged.
  const slider = at instanceof HTMLInputElement && at.type === "range";
  if ((!busy || slider) && e.key === " ") {
    e.preventDefault();
    if (!e.repeat) timeline.toggle();
  } else if (!busy && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
    e.preventDefault();
    timeline.step((e.key === "ArrowLeft" ? -1 : 1) * (e.shiftKey ? 10 : 1));
  } else if (!at.closest("input, textarea") && (e.key === "[" || e.key === "]")) {
    togglePanel(e.key === "[" ? "left" : "right");
  }
  if (e.key !== "Escape") return;
  if (statsPop.isOpen) { // it goes first, leaving the selection alone
    statsPop.close();
    $("stats").focus();
    return;
  }
  if (isCompact()) closeDrawer();
  inspector.closeList();
  legend.pick(null);
  select(null);
});

// Import CSV: read the file, say what it would change, and apply only on request.
const importDlg = $<HTMLDialogElement>("importDlg"), importBody = $("importBody"), importApply = $<HTMLButtonElement>("importApply");
let importPlan: Plan | null = null;
$<HTMLInputElement>("importFile").onchange = async (e) => {
  const input = e.target as HTMLInputElement, file = input.files?.[0];
  input.value = ""; // so the same file can be chosen again
  if (!file || !latest) return;
  const text = file.size > 1_000_000 ? "x".repeat(1_000_001) : await file.text();
  importPlan = plan(text, latest.devices, { note: (mac) => notes.get(mac), tags: (mac) => tags.get(mac) });
  const p = importPlan, lines: HTMLElement[] = [];
  const say = (t: string, tag = "p") => lines.push(Object.assign(document.createElement(tag), { textContent: t }));
  if (p.error) say(p.error);
  else if (!p.changes.length) say(`Nothing to change: ${file.name} matches what Wirewake already has.`);
  else {
    say(`${file.name} would change ${p.changes.length} ${p.changes.length === 1 ? "device" : "devices"}: ${p.names} ${p.names === 1 ? "name" : "names"}, ${p.notes} ${p.notes === 1 ? "note" : "notes"}, ${p.tags} ${p.tags === 1 ? "tag list" : "tag lists"}${p.cleared ? `, ${p.cleared} of them emptied` : ""}.`);
    const list = document.createElement("ul");
    for (const c of p.changes.slice(0, 40)) {
      const d = latest.devices.find((x) => x.mac === c.mac);
      const parts = [c.name !== undefined ? (c.name ? `name “${c.name}”` : "name cleared") : "", c.note !== undefined ? (c.note ? `note “${c.note}”` : "note cleared") : "", c.tags ? (c.tags.length ? `tags “${c.tags.join(", ")}”` : "tags cleared") : ""].filter(Boolean);
      list.append(Object.assign(document.createElement("li"), { textContent: `${d?.label || d?.name || c.mac}: ${parts.join(", ")}` }));
    }
    lines.push(list);
    if (p.changes.length > 40) say(`and ${p.changes.length - 40} more`);
  }
  const extra = [p.unknown ? `${p.unknown} ${p.unknown === 1 ? "row was" : "rows were"} ignored: not a device Wirewake knows.` : "", p.skipped ? `${p.skipped} ${p.skipped === 1 ? "value was" : "values were"} skipped: a repeat or too long.` : "",
    p.columns.length ? `Only ${p.columns.join(", ")} are read; other columns are ignored.` : ""].filter(Boolean);
  for (const t of extra) lines.push(Object.assign(document.createElement("p"), { textContent: t, className: "muted small" }));
  importBody.replaceChildren(...lines);
  importApply.hidden = !!p.error || !p.changes.length;
  importDlg.showModal();
};
importApply.onclick = () => {
  for (const c of importPlan?.changes ?? []) {
    if (c.name !== undefined) client.send("name", undefined, c.mac, c.name);
    if (c.note !== undefined) client.send("note", undefined, c.mac, c.note);
    if (c.tags) client.send("tags", undefined, c.mac, c.tags.join(","));
  }
  importPlan = null;
  importDlg.close();
};
