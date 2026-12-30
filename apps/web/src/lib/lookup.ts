import type { Column, LookupConfig } from "@dust/core";

const norm = (s: string) => s.trim().toLowerCase();

/** The other table's column that most likely holds this table's key: same name, else one containing it. */
export function guessMatch(keyName: string, other: Column[]): string {
  const k = norm(keyName);
  if (!k) return "";
  return (other.find((c) => norm(c.name) === k) ?? other.find((c) => norm(c.name).includes(k)))?.id ?? "";
}

/** "Employees from Companies, matching Domain". */
export function lookupSummary(cfg: Pick<LookupConfig, "match" | "return" | "output">, tableName: string | undefined, other: Column[]): string {
  if (!tableName) return "Looks up a deleted table";
  const name = (id: string | undefined) => other.find((c) => c.id === id)?.name ?? "(deleted column)";
  if (cfg.output === "count") return `How many rows of ${tableName} match on ${name(cfg.match)}`;
  return `${cfg.output === "all" ? "Every " : ""}${name(cfg.return)} from ${tableName}, matching ${name(cfg.match)}`;
}
