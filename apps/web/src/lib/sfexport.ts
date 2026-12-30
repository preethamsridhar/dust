const NAME = /^[A-Za-z_][A-Za-z0-9_$]*$/;

export interface SFTarget {
  database?: string;
  schema: string;
  table: string;
}

/**
 * A Snowflake target as typed: `table` (in the DUST schema), `schema.table` or
 * `database.schema.table`. Names are upper-cased, as Snowflake folds unquoted ones, so the table
 * can be queried without quotes.
 */
export function parseSFTarget(text: string): SFTarget | { error: string } {
  const t = text.trim();
  if (!t) return { error: "Name the Snowflake table, e.g. SALES.LEADS." };
  const parts = t.split(".");
  if (parts.length > 3) return { error: "Write schema.table, or database.schema.table." };
  const [database, schema, table] = parts.length === 3 ? parts : parts.length === 2 ? [undefined, ...parts] : [undefined, "DUST", parts[0]];
  for (const p of [database, schema, table]) {
    if (p !== undefined && (!NAME.test(p) || p.length > 255)) {
      return { error: `Use letters, digits and _ in Snowflake names, starting with a letter or _: ${p} won't do.` };
    }
  }
  const out: SFTarget = { schema: schema!.toUpperCase(), table: table!.toUpperCase() };
  return database ? { database: database.toUpperCase(), ...out } : out;
}

/** A target as it would be typed. */
export function sfTargetText(t: SFTarget): string {
  return [t.database, t.schema, t.table].filter(Boolean).join(".");
}

/** The user in a connection as Settings shows it (USER@account/DATABASE); "USER" without one. */
export function snowflakeUser(target: string | undefined): string {
  const at = target?.lastIndexOf("@") ?? -1;
  return at > 0 ? target!.slice(0, at) : "USER";
}

/** The statement an admin runs so the user can sign in with Dust's key. */
export function snowflakeGrantSQL(user: string, publicKey: string): string {
  const who = NAME.test(user) ? user.toUpperCase() : `"${user.replaceAll('"', '""')}"`;
  return `ALTER USER ${who} SET RSA_PUBLIC_KEY='${publicKey}';`;
}
