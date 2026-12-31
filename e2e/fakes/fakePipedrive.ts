// A stand-in Pipedrive (API v2) for the browser tests and demos, served by fakeProviders.ts under
// /pipedrive/api/v2: person and organization fields, exact search, list, create and update, held in
// memory. GET /pipedrive/debug/persons shows what it holds. Fictional people only.
import type { IncomingMessage, ServerResponse } from "node:http";

export const PIPEDRIVE_TOKEN = "pd-e2e-token";
// A custom field's 40-character key: "Job title" on persons.
export const PD_TITLE = "8f3c2a1b9d7e6f5a4c3b2a1d0e9f8a7b6c5d4e3f";

type Rec = Record<string, unknown> & { id: number };
const store: Record<"persons" | "organizations", Rec[]> = { persons: [], organizations: [] };
let next = 1000;

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
}

const field = (code: string, name: string, type: string, custom = false) => ({ field_code: code, field_name: name, field_type: type, is_custom_field: custom });
const FIELDS = {
  personFields: [field("name", "Name", "varchar"), field("emails", "Email", "varchar"), field(PD_TITLE, "Job title", "varchar", true)],
  organizationFields: [field("name", "Name", "varchar"), field("address", "Address", "address")],
};

const primary = (r: Rec) => ((r.emails as { value: string }[] | undefined) ?? [])[0]?.value ?? "";

export function pipedrive(req: IncomingMessage, res: ServerResponse, body: string, url: URL): boolean {
  if (!url.pathname.startsWith("/pipedrive/")) return false;
  const path = url.pathname.slice("/pipedrive".length);
  if (path === "/debug/persons") return json(res, 200, store.persons), true;
  if (req.headers["x-api-token"] !== PIPEDRIVE_TOKEN) return json(res, 401, { success: false, error: "unauthorized access" }), true;
  const p = path.replace(/^\/api\/v2/, "");
  let m: RegExpMatchArray | null;
  if (p === "/personFields" || p === "/organizationFields") {
    return json(res, 200, { success: true, data: FIELDS[p.slice(1) as keyof typeof FIELDS], additional_data: { next_cursor: null } }), true;
  }
  if ((m = p.match(/^\/(persons|organizations)\/search$/))) {
    const kind = m[1] as "persons" | "organizations";
    const term = (url.searchParams.get("term") ?? "").toLowerCase();
    const hits = store[kind].filter((r) => (kind === "persons" ? primary(r) : String(r.name)).toLowerCase() === term);
    return json(res, 200, { success: true, data: { items: hits.map((r) => ({ result_score: 1, item: { id: r.id, name: r.name } })) } }), true;
  }
  if ((m = p.match(/^\/(persons|organizations)$/))) {
    const kind = m[1] as "persons" | "organizations";
    if (req.method === "GET") return json(res, 200, { success: true, data: store[kind], additional_data: { next_cursor: null } }), true;
    const b = JSON.parse(body || "{}") as Record<string, unknown>;
    if (kind === "persons" && !b.name && !(b.first_name && b.last_name)) return json(res, 400, { success: false, error: "Name is required" }), true;
    const first = b.first_name as string | undefined;
    const rec: Rec = { ...b, id: ++next, name: b.name ?? (first ? `${first} ${String(b.last_name)}` : undefined), add_time: new Date().toISOString() };
    store[kind].push(rec);
    return json(res, 200, { success: true, data: rec }), true;
  }
  if ((m = p.match(/^\/(persons|organizations)\/(\d+)$/)) && req.method === "PATCH") {
    const rec = store[m[1] as "persons" | "organizations"].find((r) => r.id === Number(m![2]));
    if (!rec) return json(res, 404, { success: false, error: "Entity was not found" }), true;
    Object.assign(rec, JSON.parse(body || "{}"));
    return json(res, 200, { success: true, data: rec }), true;
  }
  return json(res, 404, { success: false, error: "no route" }), true;
}
