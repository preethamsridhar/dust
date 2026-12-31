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

/**
 * Live events and snapshot fetches together. A fetch (after a column is added, say) returns a
 * snapshot the server made when the request arrived, but its response can land after events that
 * happened since: those are kept from the moment a fetch begins and replayed onto its result, so a
 * new column's first values aren't lost.
 */
export class LiveSnapshot {
  private kept: TableEvent[] | null = null;
  private inFlight = 0;

  /** A snapshot fetch begins. */
  begin(): void {
    if (this.inFlight++ === 0) this.kept = [];
  }

  /** Events arrived: kept while a fetch is in flight. */
  keep(batch: TableEvent[]): void {
    if (this.kept) this.kept.push(...batch.filter((e) => e.type !== "reload"));
  }

  /** Events arrived: kept while a fetch is in flight, and applied to the current snapshot. */
  events(snap: Snapshot, batch: TableEvent[]): Snapshot {
    this.keep(batch);
    return applyEvents(snap, batch);
  }

  /** A fetch returned fresh: what arrived since it began, replayed in order. */
  end(fresh: Snapshot): Snapshot {
    const out = applyEvents(fresh, this.kept ?? []);
    this.settle();
    return out;
  }

  /** A fetch failed. */
  fail(): void {
    this.settle();
  }

  private settle() {
    if (this.inFlight > 0 && --this.inFlight === 0) this.kept = null;
  }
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
    // Digits are dropped, so "email_sha256" reads as "emailsha" and "email_md5" as "emailmd".
    email_hash: ["emailhash", "hashedemail", "emailsha", "emailmd", "hash", "hashed"],
    company_name: ["companyname", "company", "organization", "organisation", "accountname", "account"],
    company_number: ["companynumber", "companieshousenumber", "registrationnumber", "crn", "companyno", "regno"],
  };
  // Only "company name" may match inside a longer header: "Company domain" also contains "company".
  const loose: Record<string, string[]> = { company_name: ["companyname"] };
  const wanted = aliases[input] ?? [norm(input)];
  for (const w of wanted) {
    const hit = columns.find((c) => norm(c.name) === w);
    if (hit) return hit.id;
  }
  const inside = loose[input] ?? wanted;
  return columns.find((c) => inside.some((w) => norm(c.name).includes(w)))?.id;
}
