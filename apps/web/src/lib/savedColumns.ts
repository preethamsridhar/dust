/** Saved columns: a column set up once and added to any table, its inputs matched by name. */
import type { ColumnType } from "@dust/core";

export interface SavedColumn {
  id: string;
  name: string;
  type: ColumnType;
  /** The config, with the columns it reads named rather than by id. */
  config: Record<string, unknown>;
  /** The columns it reads, by name. */
  needs: string[];
  savedAt: string;
}

const KIND_LABEL: Record<string, string> = { enrich: "Enrichment", ai: "AI", http: "HTTP request", formula: "Formula", lookup: "Lookup" };

/** Each needed column -> this table's column of the same name (case ignored), or "". */
export function matchInputs(needs: string[], columns: { id: string; name: string }[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const n of needs) out[n] = columns.find((c) => c.name.trim().toLowerCase() === n.trim().toLowerCase())?.id ?? "";
  return out;
}

/** The add request, or what is still missing. */
export function savedRequest(
  saved: SavedColumn,
  picks: Record<string, string>,
  name: string,
): { ok: true; name: string; inputs: Record<string, string> } | { ok: false; error: string } {
  const inputs: Record<string, string> = {};
  for (const n of saved.needs) {
    if (!picks[n]) return { ok: false, error: `Pick a column for ${n}.` };
    inputs[n] = picks[n];
  }
  return { ok: true, name: name.trim() || saved.name, inputs };
}

export function describeSaved(s: SavedColumn): string {
  const kind = KIND_LABEL[s.type] ?? s.type;
  return s.needs.length ? `${kind} · reads ${s.needs.join(", ")}` : kind;
}
