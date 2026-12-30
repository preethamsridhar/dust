// Find and merge duplicate rows: what to match on by default, and how a preview and a merge read.
import type { Column } from "@dust/core";

export interface DupConflict {
  rowId: string;
  columnId: string;
  kept: string;
  dropped: string;
}
export interface DupGroup {
  rows: string[];
  keep: string;
  fills: number;
  conflicts: DupConflict[];
}
export interface DupPreview {
  duplicates: number;
  groups: DupGroup[];
  more?: number;
}
export interface MergeResult {
  groups: number;
  removed: number;
  filled: number;
  conflicts: number;
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** The columns that most likely identify a person or company: an email, else a domain or website, else a name. */
export function guessDupColumns(columns: Column[]): string[] {
  const find = (re: RegExp) => columns.find((c) => re.test(c.name));
  const email = find(/e-?mail/i);
  if (email) return [email.id];
  const site = find(/domain|website|\burl\b/i);
  if (site) return [site.id];
  const first = find(/first ?name/i);
  const last = find(/last ?name|surname/i);
  if (first && last) return [first.id, last.id];
  const name = find(/\bname\b/i);
  return name ? [name.id] : [];
}

export function previewLine(p: DupPreview): string {
  if (p.duplicates === 0) return "No duplicates: every row is different in these columns.";
  const groups = p.groups.length + (p.more ?? 0);
  const fills = p.groups.reduce((n, g) => n + g.fills, 0);
  const drops = p.groups.reduce((n, g) => n + g.conflicts.length, 0);
  let line = `${count(p.duplicates, "duplicate row", "duplicate rows")} in ${count(groups, "group", "groups")}. Merging keeps the first row of each group`;
  line += fills > 0 ? `, fills ${fills} of its empty cells from the others and deletes them` : " and deletes the others";
  if (drops > 0) line += `; ${count(drops, "value in conflict is", "values in conflict are")} dropped (shown below)`;
  return line + ".";
}

export function mergeToast(r: MergeResult): string {
  if (r.groups === 0) return "Nothing to merge: the rows changed meanwhile.";
  const parts = [`${count(r.removed, "row", "rows")} removed`];
  if (r.filled > 0) parts.push(`${count(r.filled, "cell", "cells")} filled`);
  if (r.conflicts > 0) parts.push(`${count(r.conflicts, "value", "values")} in conflict dropped`);
  return `Merged ${count(r.groups, "group", "groups")}: ${parts.join(", ")}.`;
}
