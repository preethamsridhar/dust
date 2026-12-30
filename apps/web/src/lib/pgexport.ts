import type { PgExportResult } from "./api.ts";

const NAME = /^[a-z_][a-z0-9_]{0,62}$/;

/** A Postgres target as typed: `table` (in public) or `schema.table`. */
export function parseTarget(text: string): { schema: string; table: string } | { error: string } {
  const t = text.trim();
  if (!t) return { error: "Name the Postgres table, e.g. leads or crm.leads." };
  const parts = t.split(".");
  if (parts.length > 2) return { error: "Write a table, or schema.table." };
  const [schema, table] = parts.length === 2 ? [parts[0]!, parts[1]!] : ["public", parts[0]!];
  for (const p of [schema, table]) {
    if (!NAME.test(p)) return { error: `Use lowercase letters, digits and _ (63 at most), starting with a letter: ${p} won't do.` };
  }
  return { schema, table };
}

/** A target as it would be typed: public tables without their schema. */
export function targetText(t: { schema: string; table: string }): string {
  return t.schema === "public" ? t.table : `${t.schema}.${t.table}`;
}

const list = (xs: string[]) => (xs.length < 2 ? xs.join("") : `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}`);

/** One line on what an export did. */
export function exportSummary(r: PgExportResult): string {
  const parts: string[] = [];
  if (r.inserted) parts.push(`${r.inserted} new`);
  if (r.updated) parts.push(`${r.updated} updated`);
  if (r.deleted) parts.push(`${r.deleted} removed`);
  if (r.added?.length) parts.push(`new column${r.added.length === 1 ? "" : "s"} ${list(r.added)}`);
  const rows = `${r.rows} row${r.rows === 1 ? "" : "s"}`;
  return `Exported ${rows} to ${r.name} in ${(r.ms / 1000).toFixed(1)} s${parts.length ? `: ${parts.join(", ")}` : ""}.`;
}
