import { timeAgo } from "./signals.ts";

export interface AudienceSource {
  tableId: string;
  viewId?: string;
  tableName?: string;
  viewName?: string;
}

/** A table's audience: its sources, the key rows are matched on, and its last refresh. */
export interface Audience {
  key: string;
  sources: AudienceSource[];
  refreshedAt?: string;
  rows: number;
  added: number;
  updated: number;
  removed: number;
  note?: string;
}

/** The form as edited: a source's viewId "" means all its rows. */
export interface AudienceForm {
  name: string;
  key: string;
  sources: { tableId: string; viewId: string }[];
}

const norm = (s: string) => s.trim().toLowerCase();

/** The column names every picked source has (any case), spelled as the first source spells them. */
export function keyChoices(tableIds: string[], columns: Record<string, string[]>): string[] {
  if (!tableIds.length || tableIds.some((id) => !columns[id])) return [];
  const others = tableIds.slice(1).map((id) => new Set(columns[id]!.map(norm)));
  const seen = new Set<string>();
  return columns[tableIds[0]!]!.filter((n) => {
    const k = norm(n);
    if (seen.has(k) || !others.every((o) => o.has(k))) return false;
    seen.add(k);
    return true;
  });
}

/** The request body for the form, or what's wrong with it. A new audience needs a name. */
export function audienceRequest(
  form: AudienceForm,
  creating: boolean,
  tables: { id: string; name: string }[],
): { name?: string; key: string; sources: { tableId: string; viewId?: string }[] } | { error: string } {
  const name = form.name.trim();
  if (creating && !name) return { error: "Name the audience." };
  if (!form.sources.length) return { error: "Add at least one source table." };
  if (form.sources.some((s) => !s.tableId)) return { error: "Pick a table for every source." };
  const seen = new Set<string>();
  for (const s of form.sources) {
    const k = `${s.tableId}/${s.viewId}`;
    if (seen.has(k)) return { error: `${tables.find((t) => t.id === s.tableId)?.name ?? "A table"} is a source twice.` };
    seen.add(k);
  }
  if (!form.key.trim()) return { error: "Pick the column rows are matched on." };
  const sources = form.sources.map((s) => (s.viewId ? { tableId: s.tableId, viewId: s.viewId } : { tableId: s.tableId }));
  return creating ? { name, key: form.key.trim(), sources } : { key: form.key.trim(), sources };
}

const list = (xs: string[]) => (xs.length < 2 ? xs.join("") : `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}`);

/** One line on an audience: where its rows come from, how many, and when it last caught up. */
export function audienceSummary(a: Audience, now = Date.now()): string {
  const from = list(a.sources.map((s) => (s.viewName ? `${s.tableName ?? "a deleted table"} (${s.viewName})` : (s.tableName ?? "a deleted table"))));
  const parts = [`${from}, matched on ${a.key}`, `${a.rows} row${a.rows === 1 ? "" : "s"}`];
  if (a.refreshedAt) parts.push(`refreshed ${timeAgo(a.refreshedAt, now)}`);
  if (a.note) parts.push(a.note);
  return parts.join(" · ");
}
