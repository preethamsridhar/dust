// A small in-memory Salesforce org for tests: the client-credentials token endpoint, describe
// for Lead / Contact / Account, the SOQL queries Dust sends (Email IN (...), Website LIKE ...),
// and sObject Collections create / update. Server tests call `handle` through a fake fetch;
// the browser tests run this file directly (`node fakeSalesforce.ts 8796`) as an HTTP server.
// Only erasable TypeScript here, so Node runs it without a build step.

import { createServer } from "node:http";

type Fields = Record<string, unknown>;
interface FieldDef {
  name: string;
  label: string;
  type: string;
  length?: number;
  createable: boolean;
  updateable: boolean;
  nillable: boolean;
  defaultedOnCreate: boolean;
}

const f = (name: string, label: string, type = "string", opts: Partial<FieldDef> = {}): FieldDef => ({
  name,
  label,
  type,
  length: type === "string" ? 255 : undefined,
  createable: true,
  updateable: true,
  nillable: true,
  defaultedOnCreate: false,
  ...opts,
});
const ID = f("Id", "Record ID", "id", { createable: false, updateable: false, nillable: false });
const required = { nillable: false };

export const FAKE_FIELDS: Record<string, FieldDef[]> = {
  Lead: [
    ID,
    f("FirstName", "First Name", "string", { length: 40 }),
    f("LastName", "Last Name", "string", { length: 80, ...required }),
    f("Company", "Company", "string", required),
    f("Email", "Email", "email"),
    f("Title", "Title"),
    f("Phone", "Phone", "phone"),
    f("Website", "Website", "url"),
    f("NumberOfEmployees", "Employees", "int"),
    f("Status", "Lead Status", "picklist", { nillable: false, defaultedOnCreate: true }),
    f("IsConverted", "Converted", "boolean", { createable: false, updateable: false, nillable: false, defaultedOnCreate: true }),
  ],
  Contact: [
    ID,
    f("FirstName", "First Name", "string", { length: 40 }),
    f("LastName", "Last Name", "string", { length: 80, ...required }),
    f("Email", "Email", "email"),
    f("Title", "Title"),
    f("Phone", "Business Phone", "phone"),
  ],
  Account: [ID, f("Name", "Account Name", "string", required), f("Website", "Website", "url"), f("Industry", "Industry", "picklist"), f("NumberOfEmployees", "Employees", "int")],
};

export interface FakeSalesforce {
  clientId: string;
  clientSecret: string;
  /** Records by sObject type, then by Id. */
  records: Record<string, Map<string, Fields>>;
  requests: { method: string; path: string; body?: unknown }[];
  logins: number;
  /** Next data call answers with this, once. */
  failWith: { status: number; body: unknown } | null;
  handle(req: Request): Promise<Response>;
}

const PREFIX: Record<string, string> = { Lead: "00Q", Contact: "003", Account: "001" };
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
const unquote = (s: string) => s.slice(1, -1).replace(/\\'/g, "'").replace(/\\\\/g, "\\");

export function createFakeSalesforce(clientId = "3MVG9test", clientSecret = "test-secret"): FakeSalesforce {
  let seq = 0;
  let token = "";
  const nextId = (type: string) => `${PREFIX[type]}${String(++seq).padStart(12, "0")}AAA`;
  const fake: FakeSalesforce = {
    clientId,
    clientSecret,
    records: { Lead: new Map(), Contact: new Map(), Account: new Map() },
    requests: [],
    logins: 0,
    failWith: null,
    async handle(req) {
      const url = new URL(req.url);
      const text = req.method === "GET" ? "" : await req.text();
      if (url.pathname === "/services/oauth2/token") {
        const form = new URLSearchParams(text);
        fake.requests.push({ method: req.method, path: url.pathname });
        if (form.get("grant_type") !== "client_credentials" || form.get("client_id") !== clientId || form.get("client_secret") !== clientSecret) {
          return json({ error: "invalid_client", error_description: "invalid client credentials" }, 400);
        }
        fake.logins++;
        token = `00Dfake!${fake.logins}`;
        return json({ access_token: token, instance_url: url.origin, token_type: "Bearer", issued_at: String(Date.now()) });
      }
      const path = url.pathname.replace(/^\/services\/data\/v\d+\.\d+/, "");
      const body = text ? (JSON.parse(text) as unknown) : undefined;
      fake.requests.push({ method: req.method, path, body });
      if (req.headers.get("authorization") !== `Bearer ${token}`) return json([{ errorCode: "INVALID_SESSION_ID", message: "Session expired or invalid" }], 401);
      if (fake.failWith) {
        const f = fake.failWith;
        fake.failWith = null;
        return json(f.body, f.status);
      }

      const describe = /^\/sobjects\/(\w+)\/describe$/.exec(path);
      if (describe && req.method === "GET") {
        const fields = FAKE_FIELDS[describe[1]!];
        return fields ? json({ name: describe[1], fields }) : json([{ errorCode: "NOT_FOUND", message: "The requested resource does not exist" }], 404);
      }

      if (path === "/query" && req.method === "GET") {
        const q = url.searchParams.get("q") ?? "";
        const type = /FROM (\w+)/.exec(q)?.[1] ?? "";
        const all = [...(fake.records[type]?.values() ?? [])].filter((r) => !(type === "Lead" && /IsConverted = false/.test(q) && r.IsConverted));
        let hits: Fields[] = [];
        const emails = /Email IN \((.*)\)/.exec(q);
        if (emails) {
          const wanted = new Set((emails[1]!.match(/'(?:\\.|[^'\\])*'/g) ?? []).map((s) => unquote(s).toLowerCase()));
          hits = all.filter((r) => wanted.has(String(r.Email ?? "").toLowerCase()));
        } else {
          const likes = (q.match(/Website LIKE '%((?:\\.|[^'\\])*)%'/g) ?? []).map((m) => /'%(.*)%'/.exec(m)![1]!.replace(/\\(.)/g, "$1").toLowerCase());
          hits = all.filter((r) => likes.some((d) => String(r.Website ?? "").toLowerCase().includes(d)));
        }
        return json({ totalSize: hits.length, done: true, records: hits.map((r) => ({ attributes: { type }, Id: r.Id, Email: r.Email ?? null, Website: r.Website ?? null })) });
      }

      if (path === "/composite/sobjects" && (req.method === "POST" || req.method === "PATCH")) {
        const { records } = body as { records: (Fields & { attributes: { type: string } })[] };
        if (records.length > 200) return json([{ errorCode: "EXCEEDED_ID_LIMIT", message: "record limit reached. cannot submit more than 200 records into this call" }], 400);
        return json(
          records.map(({ attributes, ...fields }) => {
            const defs = FAKE_FIELDS[attributes.type] ?? [];
            const unknown = Object.keys(fields).filter((k) => k !== "Id" && !defs.some((d) => d.name === k));
            if (unknown.length) return { success: false, errors: [{ statusCode: "INVALID_FIELD", message: `No such column '${unknown[0]}' on sobject of type ${attributes.type}`, fields: unknown }] };
            const store = fake.records[attributes.type]!;
            if (req.method === "PATCH") {
              const existing = store.get(String(fields.Id));
              if (!existing) return { success: false, errors: [{ statusCode: "ENTITY_IS_DELETED", message: "entity is deleted", fields: [] }] };
              Object.assign(existing, fields);
              return { id: existing.Id, success: true, errors: [] };
            }
            const missing = defs.filter((d) => d.createable && !d.nillable && !d.defaultedOnCreate && d.type !== "boolean" && fields[d.name] === undefined);
            if (missing.length) return { success: false, errors: [{ statusCode: "REQUIRED_FIELD_MISSING", message: `Required fields are missing: [${missing.map((m) => m.name).join(", ")}]`, fields: missing.map((m) => m.name) }] };
            const id = nextId(attributes.type);
            store.set(id, { Id: id, ...(attributes.type === "Lead" ? { IsConverted: false } : {}), ...fields });
            return { id, success: true, errors: [] };
          }),
        );
      }
      return json([{ errorCode: "NOT_FOUND", message: `no route ${req.method} ${path}` }], 404);
    },
  };
  return fake;
}


if (import.meta.main) {
  const fake = createFakeSalesforce(process.env.FAKE_SALESFORCE_CLIENT_ID ?? "3MVG9test", process.env.FAKE_SALESFORCE_CLIENT_SECRET ?? "test-secret");
  const port = Number(process.argv[2] ?? 8796);
  createServer(async (req, res) => {
    if (req.url === "/health") return res.end("ok");
    // For the browser tests to check what arrived.
    if (req.url === "/_leads") return res.end(JSON.stringify([...fake.records.Lead!.values()]));
    const chunks: Buffer[] = [];
    for await (const c of req) chunks.push(c as Buffer);
    const request = new Request(`http://127.0.0.1:${port}${req.url}`, {
      method: req.method,
      headers: req.headers as Record<string, string>,
      body: req.method === "GET" ? undefined : Buffer.concat(chunks),
    });
    const response = await fake.handle(request);
    res.writeHead(response.status, { "content-type": "application/json" });
    res.end(await response.text());
  }).listen(port, "127.0.0.1");
}
