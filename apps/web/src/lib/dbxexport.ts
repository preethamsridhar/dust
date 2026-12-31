const NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

export interface DBXTarget {
  catalog?: string;
  schema: string;
  table: string;
}

/**
 * A Databricks target as typed: `table` (in the dust schema), `schema.table` or
 * `catalog.schema.table`. Names are lower-cased, as Databricks keeps them.
 */
export function parseDBXTarget(text: string): DBXTarget | { error: string } {
  const t = text.trim();
  if (!t) return { error: "Name the Databricks table, e.g. sales.leads." };
  const parts = t.split(".");
  if (parts.length > 3) return { error: "Write schema.table, or catalog.schema.table." };
  const [catalog, schema, table] = parts.length === 3 ? parts : parts.length === 2 ? [undefined, ...parts] : [undefined, "dust", parts[0]];
  for (const p of [catalog, schema, table]) {
    if (p !== undefined && (!NAME.test(p) || p.length > 255)) {
      return { error: `Use letters, digits and _ in Databricks names, starting with a letter or _: ${p} won't do.` };
    }
  }
  const out: DBXTarget = { schema: schema!.toLowerCase(), table: table!.toLowerCase() };
  return catalog ? { catalog: catalog.toLowerCase(), ...out } : out;
}

/** A target as it would be typed. */
export function dbxTargetText(t: DBXTarget): string {
  return [t.catalog, t.schema, t.table].filter(Boolean).join(".");
}
