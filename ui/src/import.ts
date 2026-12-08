// Reading a device list back in: the file Export CSV writes, edited. Names,
// notes and tags in it are applied to devices Wirewake already knows, after a
// preview. It never adds a device, and a column that is not in the file is left alone.
import type { Device } from "./types";

const MAX_BYTES = 1_000_000;
const MAX_ROWS = 5000;
const MAC = /^([0-9a-f]{2}:){5}[0-9a-f]{2}$/;

// A CSV file as rows of cells, with quoted cells and their line breaks.
export function parseCsv(text: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [], cell = "", quoted = false;
  const src = text.replace(/^﻿/, "");
  for (let i = 0; i < src.length; i++) {
    const c = src[i];
    if (quoted) {
      if (c === '"' && src[i + 1] === '"') { cell += '"'; i++; }
      else if (c === '"') quoted = false;
      else cell += c;
    } else if (c === '"' && cell === "") quoted = true;
    else if (c === ",") { row.push(cell); cell = ""; }
    else if (c === "\n" || c === "\r") {
      if (c === "\r" && src[i + 1] === "\n") i++;
      row.push(cell);
      cell = "";
      if (row.some((x) => x !== "")) rows.push(row);
      row = [];
    } else cell += c;
  }
  row.push(cell);
  if (row.some((x) => x !== "")) rows.push(row);
  return rows;
}

// Export marks text that looks like a formula with a leading quote.
const plain = (s: string) => (/^'[=+\-@\t\r]/.test(s) ? s.slice(1) : s);

const splitTags = (s: string) => s.split(/[,;]/).map((t) => t.replace(/\s+/g, " ").trim().slice(0, 24)).filter(Boolean);
const dedupe = (list: string[]) => {
  const seen = new Set<string>();
  return list.filter((t) => !seen.has(t.toLowerCase()) && seen.add(t.toLowerCase())).slice(0, 8);
};
const sameTags = (a: string[], b: string[]) => a.length === b.length && a.every((t, i) => t === b[i]);

export interface Change { mac: string; name?: string; note?: string; tags?: string[] }
export interface Plan {
  changes: Change[]; names: number; notes: number; tags: number; cleared: number;
  unknown: number; skipped: number; columns: string[]; error?: string;
}

export function plan(text: string, devices: Device[], current: { note: (mac: string) => string; tags: (mac: string) => string[] }): Plan {
  const out: Plan = { changes: [], names: 0, notes: 0, tags: 0, cleared: 0, unknown: 0, skipped: 0, columns: [] };
  if (text.length > MAX_BYTES) return { ...out, error: "That file is too large to be a device list." };
  const rows = parseCsv(text);
  if (rows.length < 2 || rows.length > MAX_ROWS) return { ...out, error: rows.length < 2 ? "That file has no rows." : "That file has too many rows." };
  const head = rows[0].map((h) => h.trim().toLowerCase());
  const col = (name: string) => head.indexOf(name);
  const [iMac, iName, iNote, iTags] = [col("mac"), col("your name"), col("note"), col("tags")];
  if (iMac < 0) return { ...out, error: "There is no MAC column. Start from a file made by Export CSV." };
  out.columns = [iName >= 0 ? "names" : "", iNote >= 0 ? "notes" : "", iTags >= 0 ? "tags" : ""].filter(Boolean);
  if (!out.columns.length) return { ...out, error: "There is no Your name, Note or Tags column to read." };
  const known = new Map(devices.map((d) => [d.mac.toLowerCase(), d]));
  const seen = new Set<string>();
  for (const row of rows.slice(1)) {
    const mac = (row[iMac] ?? "").trim().toLowerCase().replace(/-/g, ":");
    const d = known.get(mac);
    if (!MAC.test(mac) || !d) { out.unknown++; continue; }
    if (seen.has(mac)) { out.skipped++; continue; } // the first row for a device wins
    seen.add(mac);
    const change: Change = { mac: d.mac };
    if (iName >= 0) {
      const name = plain(row[iName] ?? "").replace(/\s+/g, " ").trim();
      if (name.length > 40) out.skipped++;
      else if (name !== (d.label ?? "")) { change.name = name; out.names++; if (!name) out.cleared++; }
    }
    if (iNote >= 0) {
      const note = plain(row[iNote] ?? "").replace(/\s+/g, " ").trim().slice(0, 200);
      if (note !== current.note(d.mac)) { change.note = note; out.notes++; if (!note) out.cleared++; }
    }
    if (iTags >= 0) {
      const tags = dedupe(splitTags(plain(row[iTags] ?? "")));
      if (!sameTags(tags, current.tags(d.mac))) { change.tags = tags; out.tags++; if (!tags.length) out.cleared++; }
    }
    if (change.name !== undefined || change.note !== undefined || change.tags !== undefined) out.changes.push(change);
  }
  return out;
}
