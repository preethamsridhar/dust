import type { TableEvent } from "@dust/core";
import type { Snapshot } from "./api.ts";

/** Applies a batch of live events to the current table snapshot. */
export function applyEvents(snap: Snapshot, events: TableEvent[]): Snapshot {
  if (!events.length) return snap;
  let rows = snap.rows;
  let runs = snap.runs;
  let rowIndex: Map<string, number> | undefined;
  for (const e of events) {
    if (e.type === "cell") {
      rowIndex ??= new Map(rows.map((r, i) => [r.id, i]));
      const i = rowIndex.get(e.rowId);
      if (i === undefined) continue;
      if (rows === snap.rows) rows = [...rows];
      const row = rows[i]!;
      rows[i] = { ...row, cells: { ...row.cells, [e.columnId]: e.cell } };
    } else if (e.type === "run") {
      runs = { ...runs, [e.columnId]: { running: e.running, done: e.done, total: e.total, ...(e.credits ? { credits: e.credits, byProvider: e.byProvider ?? {} } : {}) } };
    }
    // "reload" needs a fresh snapshot from the server; the caller handles it.
  }
  return { ...snap, rows, runs };
}

/** Best-guess column for a recipe input, by name ("First name" -> first_name). */
export function guessColumn(input: string, columns: { id: string; name: string }[]): string | undefined {
  const norm = (s: string) => s.toLowerCase().replace(/[^a-z]/g, "");
  const aliases: Record<string, string[]> = {
    first_name: ["firstname", "first", "givenname"],
    last_name: ["lastname", "last", "surname", "familyname"],
    domain: ["domain", "companydomain", "website", "companywebsite", "url", "site"],
    email: ["email", "workemail", "emailaddress"],
    linkedin_url: ["linkedin", "linkedinurl", "linkedinprofile"],
  };
  const wanted = aliases[input] ?? [norm(input)];
  for (const w of wanted) {
    const hit = columns.find((c) => norm(c.name) === w);
    if (hit) return hit.id;
  }
  return columns.find((c) => wanted.some((w) => norm(c.name).includes(w)))?.id;
}
