import type { SignalRule } from "@dust/core";

// The column editor's signal fields.

/** Whether a column can track champions: an enrichment of a person's current company. */
export function tracksChampions(c: { kind: string; recipe?: string; output?: string }): boolean {
  return c.kind === "enrich" && c.recipe === "person_profile" && c.output === "company_name";
}

/** The editor's "When they move" choice for a saved rule: "" off, "same" this table, or another
 * table's id. A table since deleted shows as this table, which is where the server adds them. */
export function championChoice(rule: SignalRule["champions"], tableId: string, tableIds: string[]): string {
  if (!rule) return "";
  return rule.table && rule.table !== tableId && tableIds.includes(rule.table) ? rule.table : "same";
}

/** The signal rule from the column editor's fields. champions is "" (off), "same" (this table)
 * or another table's id; it only applies when a value changes. */
export function buildSignal(f: { when: string; pct: string; champions: string }): SignalRule | undefined {
  if (!f.when) return undefined;
  const pct = Number(f.pct);
  if (f.when !== "changed") {
    return { when: f.when as SignalRule["when"], ...(f.pct.trim() && pct > 0 ? { minChangePct: pct } : {}) };
  }
  if (!f.champions) return { when: "changed" };
  return { when: "changed", champions: f.champions === "same" ? {} : { table: f.champions } };
}

// Display helpers for the signals feed.

const clip = (s: string, n = 60) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

export function describeChange(previous: string, value: string): string {
  return previous ? `${clip(previous)} → ${clip(value)}` : `now ${clip(value)}`;
}

export function timeAgo(at: string, now = Date.now()): string {
  const s = Math.max(0, (now - Date.parse(at)) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86_400) return `${Math.floor(s / 3600)} h ago`;
  const d = Math.floor(s / 86_400);
  return d === 1 ? "yesterday" : `${d} days ago`;
}

const WEEK = 7 * 24 * 60 * 60 * 1000;

/** Signals from the last 7 days. */
export function recentCount(items: { at: string }[], now = Date.now()): number {
  // The server's times (2026-12-31T19:20:19.241Z) sort as text, so most need no parsing: compare
  // with the cutoff in the same form, and parse only a time written another way.
  const cutoff = new Date(now - WEEK).toISOString();
  let n = 0;
  for (const { at } of items) {
    if (at.length === 24 && at.endsWith("Z") ? at > cutoff : now - Date.parse(at) < WEEK) n++;
  }
  return n;
}
