// A stand-in Attio (REST API v2) for the browser tests and demos, served by fakeProviders.ts under
// /attio: people and companies attributes, upsert (matched on email addresses or domains, lists
// added to), update by id and query, held in memory. GET /attio/debug/people shows what it holds.
// Fictional people only.
import type { IncomingMessage, ServerResponse } from "node:http";

export const ATTIO_TOKEN = "attio-e2e-token";

type Value = Record<string, unknown>;
type Rec = { id: { record_id: string }; created_at: string; values: Record<string, Value[]> };
const store: Record<"people" | "companies", Rec[]> = { people: [], companies: [] };
let next = 1;

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
}

const attr = (api_slug: string, title: string, type: string, is_multiselect = false) => ({ api_slug, title, type, is_multiselect, is_writable: true, is_archived: false });
const ATTRIBUTES = {
  people: [attr("name", "Name", "personal-name"), attr("email_addresses", "Email addresses", "email-address", true), attr("job_title", "Job title", "text"), attr("phone_numbers", "Phone numbers", "phone-number", true), attr("linkedin", "LinkedIn", "text")],
  companies: [attr("name", "Name", "text"), attr("domains", "Domains", "domain", true), attr("description", "Description", "text")],
};
const KEY = { people: ["email_addresses", "email_address"], companies: ["domains", "domain"] } as const;

/** Written values as Attio stores them: lists of value objects, lists added to. */
function write(rec: Rec, values: Record<string, unknown>) {
  for (const [slug, v] of Object.entries(values)) {
    if (slug === "name" && typeof v === "object" && v && !Array.isArray(v)) {
      rec.values.name = [{ ...(v as Value), active_until: null }];
      continue;
    }
    const field = slug === "email_addresses" ? "email_address" : slug === "domains" ? "domain" : slug === "phone_numbers" ? "phone_number" : "value";
    if (Array.isArray(v)) {
      const have = rec.values[slug] ?? [];
      for (const x of v) if (!have.some((h) => h[field] === x)) have.push({ [field]: x, active_until: null });
      rec.values[slug] = have;
    } else rec.values[slug] = [{ [field]: v, active_until: null }];
  }
}

export function attio(req: IncomingMessage, res: ServerResponse, body: string, url: URL): boolean {
  if (!url.pathname.startsWith("/attio/")) return false;
  const path = url.pathname.slice("/attio".length);
  if (path === "/debug/people") return json(res, 200, store.people), true;
  if (req.headers.authorization !== `Bearer ${ATTIO_TOKEN}`) return json(res, 401, { status_code: 401, type: "auth_error", code: "invalid_token", message: "Invalid token" }), true;
  const m = path.match(/^\/v2\/objects\/(people|companies)\/(attributes|records)(?:\/(query|[\w-]+))?$/);
  if (!m) return json(res, 404, { status_code: 404, type: "invalid_request_error", code: "not_found", message: "no route" }), true;
  const kind = m[1] as "people" | "companies";
  const b = JSON.parse(body || "{}") as { data?: { values?: Record<string, unknown> }; limit?: number; offset?: number };
  if (m[2] === "attributes") return json(res, 200, { data: ATTRIBUTES[kind] }), true;
  if (m[3] === "query") {
    const offset = b.offset ?? 0;
    return json(res, 200, { data: store[kind].slice(offset, offset + (b.limit ?? 500)) }), true;
  }
  const values = b.data?.values ?? {};
  if (m[3] && req.method === "PATCH") {
    const rec = store[kind].find((r) => r.id.record_id === m[3]);
    if (!rec) return json(res, 404, { status_code: 404, type: "invalid_request_error", code: "not_found", message: "Record not found." }), true;
    write(rec, values);
    return json(res, 200, { data: rec }), true;
  }
  if (!m[3] && req.method === "PUT") {
    const [slug, field] = KEY[kind];
    if (url.searchParams.get("matching_attribute") !== slug) return json(res, 400, { status_code: 400, type: "invalid_request_error", code: "value_not_found", message: "No attribute was found for matching_attribute slug/ID." }), true;
    const key = ((values[slug] as unknown[] | undefined) ?? [])[0];
    let rec = store[kind].find((r) => (r.values[slug] ?? []).some((v) => v[field] === key));
    const created = !rec;
    if (!rec) {
      rec = { id: { record_id: `rec-${kind}-${next++}` }, created_at: new Date().toISOString(), values: {} };
      store[kind].push(rec);
    }
    write(rec, values);
    return json(res, 200, { data: { ...rec, upsert_result: created ? "created" : "updated" } }), true;
  }
  return json(res, 404, { status_code: 404, type: "invalid_request_error", code: "not_found", message: "no route" }), true;
}
