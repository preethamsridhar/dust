// A small in-memory HubSpot for tests: contacts upsert by email, company search, create and
// update, and property lists. Server tests call `handle` through a fake fetch; the browser tests
// run this file directly (`node fakeHubspot.ts 8798`) as an HTTP server.
// Only erasable TypeScript here, so Node runs it without a build step.

import { createServer } from "node:http";

type Props = Record<string, string>;

interface PropDef {
  name: string;
  label: string;
  type: string;
  fieldType: string;
  modificationMetadata: { readOnlyValue: boolean };
}

const def = (name: string, label: string, type = "string", readOnly = false): PropDef => ({
  name,
  label,
  type,
  fieldType: type === "number" ? "number" : "text",
  modificationMetadata: { readOnlyValue: readOnly },
});

export const FAKE_PROPERTIES: Record<string, PropDef[]> = {
  contacts: [
    def("email", "Email"),
    def("firstname", "First Name"),
    def("lastname", "Last Name"),
    def("jobtitle", "Job Title"),
    def("company", "Company Name"),
    def("website", "Website URL"),
    def("phone", "Phone Number"),
    def("hs_object_id", "Record ID", "number", true),
  ],
  companies: [
    def("name", "Company name"),
    def("domain", "Company Domain Name"),
    def("description", "Description"),
    def("industry", "Industry"),
    def("numberofemployees", "Number of Employees", "number"),
    def("annualrevenue", "Annual Revenue", "number"),
    def("city", "City"),
    def("hs_object_id", "Record ID", "number", true),
  ],
};

export interface FakeHubspot {
  token: string;
  contacts: Map<string, { id: string; properties: Props }>;
  companies: Map<string, { id: string; properties: Props }>;
  requests: { method: string; path: string; body: unknown }[];
  /** Wait this long before answering, to make pushes overlap. */
  delayMs: number;
  /** Answer every request with this status (e.g. 401) when set. */
  failWith: number | null;
  handle: (req: Request) => Promise<Response>;
}

export function createFakeHubspot(token = "pat-na1-test"): FakeHubspot {
  let next = 1000;
  const state: FakeHubspot = {
    token,
    contacts: new Map(),
    companies: new Map(),
    requests: [],
    failWith: null,
    delayMs: 0,
    handle,
  };
  const json = (body: unknown, status = 200) => Response.json(body, { status });
  const writable = (object: string) => new Set(FAKE_PROPERTIES[object]!.filter((p) => !p.modificationMetadata.readOnlyValue).map((p) => p.name));
  const invalid = (object: string, props: Props) => Object.keys(props).filter((k) => !writable(object).has(k));

  async function handle(req: Request): Promise<Response> {
    const url = new URL(req.url);
    const body = req.method === "POST" ? ((await req.json()) as { inputs?: { id?: string; properties: Props; objectWriteTraceId?: string }[] } & Record<string, unknown>) : undefined;
    state.requests.push({ method: req.method, path: url.pathname, body });
    if (state.delayMs) await new Promise((r) => setTimeout(r, state.delayMs));
    if (req.headers.get("authorization") !== `Bearer ${state.token}`) {
      return json({ status: "error", message: "Authentication credentials not found.", category: "INVALID_AUTHENTICATION" }, 401);
    }
    if (state.failWith) return json({ status: "error", message: `failing with ${state.failWith}` }, state.failWith);

    const props = /^\/crm\/properties\/2026-09\/(contacts|companies)$/.exec(url.pathname);
    if (props && req.method === "GET") return json({ results: FAKE_PROPERTIES[props[1]!] });

    if (url.pathname === "/crm/objects/2026-09/contacts/batch/upsert") {
      const bad = body!.inputs!.flatMap((i) => invalid("contacts", i.properties));
      if (bad.length) return json({ status: "error", category: "VALIDATION_ERROR", message: `Property values were not valid: ${bad.join(", ")}` }, 400);
      const results = body!.inputs!.map((i) => {
        const email = String(i.id).toLowerCase();
        const existing = state.contacts.get(email);
        const record = existing ?? { id: String(next++), properties: {} };
        Object.assign(record.properties, i.properties);
        state.contacts.set(email, record);
        return { id: record.id, new: !existing, properties: record.properties, objectWriteTraceId: i.objectWriteTraceId, archived: false };
      });
      return json({ status: "COMPLETE", results, startedAt: "", completedAt: "" });
    }

    if (url.pathname === "/crm/objects/2026-09/companies/search") {
      const values = ((body!.filterGroups as { filters: { values: string[] }[] }[])[0]!.filters[0]!.values ?? []).map((v) => v.toLowerCase());
      const results = values.flatMap((d) => {
        const c = state.companies.get(d);
        return c ? [{ id: c.id, properties: { domain: d } }] : [];
      });
      return json({ total: results.length, results });
    }

    if (url.pathname === "/crm/objects/2026-09/companies/batch/create") {
      const bad = body!.inputs!.flatMap((i) => invalid("companies", i.properties));
      if (bad.length) return json({ status: "error", category: "VALIDATION_ERROR", message: `Property values were not valid: ${bad.join(", ")}` }, 400);
      const results = body!.inputs!.map((i) => {
        const record = { id: String(next++), properties: { ...i.properties } };
        state.companies.set(String(i.properties.domain).toLowerCase(), record);
        return { id: record.id, properties: record.properties, objectWriteTraceId: i.objectWriteTraceId };
      });
      return json({ status: "COMPLETE", results }, 201);
    }

    if (url.pathname === "/crm/objects/2026-09/companies/batch/update") {
      const results: unknown[] = [];
      const errors: unknown[] = [];
      for (const i of body!.inputs!) {
        const record = [...state.companies.values()].find((c) => c.id === i.id);
        if (!record) {
          errors.push({ status: "error", category: "OBJECT_NOT_FOUND", message: `Company ${i.id} not found`, context: { objectWriteTraceId: [i.objectWriteTraceId] } });
          continue;
        }
        Object.assign(record.properties, i.properties);
        results.push({ id: record.id, properties: record.properties, objectWriteTraceId: i.objectWriteTraceId });
      }
      return json({ status: "COMPLETE", results, errors, numErrors: errors.length }, errors.length ? 207 : 200);
    }

    return json({ status: "error", message: `no route ${req.method} ${url.pathname}` }, 404);
  }

  return state;
}

// `node fakeHubspot.ts <port>`: serve over HTTP for the browser tests.
if (import.meta.main) {
  const fake = createFakeHubspot(process.env.FAKE_HUBSPOT_TOKEN ?? "pat-na1-test");
  const port = Number(process.argv[2] ?? 8798);
  createServer(async (req, res) => {
    if (req.url === "/health") return res.end("ok");
    // For the browser tests to check what arrived.
    if (req.url === "/_contacts") return res.end(JSON.stringify(Object.fromEntries(fake.contacts)));
    const chunks: Buffer[] = [];
    for await (const c of req) chunks.push(c as Buffer);
    const request = new Request(`http://127.0.0.1:${port}${req.url}`, {
      method: req.method,
      headers: req.headers as Record<string, string>,
      body: req.method === "POST" ? Buffer.concat(chunks) : undefined,
    });
    const response = await fake.handle(request);
    res.writeHead(response.status, { "content-type": "application/json" });
    res.end(await response.text());
  }).listen(port, "127.0.0.1");
}
