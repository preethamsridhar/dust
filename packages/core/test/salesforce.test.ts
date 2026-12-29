import { describe, expect, it } from "vitest";
import { CrmError, type CrmProperty, type CrmRecord } from "../src/crm/hubspot.ts";
import {
  SALESFORCE_BATCH,
  salesforceDomain,
  salesforceFields,
  salesforcePush,
  toSalesforceValue,
  type SalesforceContext,
} from "../src/crm/salesforce.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const ORG = "https://acme.my.salesforce.com";
const DATA = "/services/data/v66.0";

type Handler = (body: any, url: URL) => { status?: number; body: unknown };

/** A fake Salesforce org. Routes are "METHOD /path" (data paths without the version prefix). */
function fakeSalesforce(routes: Record<string, Handler>, token: Handler = () => ({ body: { access_token: "00Dtok!1", instance_url: ORG, token_type: "Bearer" } })) {
  const calls: { method: string; path: string; body: any; auth: string | null; form?: URLSearchParams }[] = [];
  let logins = 0;
  const ctx: SalesforceContext = {
    credentials: { domain: "acme.my.salesforce.com", clientId: "3MVG9key", clientSecret: "s3cret" },
    session: {},
    fetch: (async (input: string | URL, init?: RequestInit) => {
      const url = new URL(String(input));
      const method = init?.method ?? "GET";
      if (url.pathname === "/services/oauth2/token") {
        logins++;
        const form = new URLSearchParams(String(init?.body));
        calls.push({ method, path: url.pathname, body: undefined, auth: null, form });
        const r = token(form, url);
        return Response.json(r.body, { status: r.status ?? 200 });
      }
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      const path = url.pathname.startsWith(DATA) ? url.pathname.slice(DATA.length) : url.pathname;
      calls.push({ method, path, body, auth: new Headers(init?.headers).get("authorization") });
      const h = routes[`${method} ${path}`];
      if (!h) return Response.json([{ errorCode: "NOT_FOUND", message: `no route ${method} ${path}` }], { status: 404 });
      const r = h(body, url);
      return Response.json(r.body, { status: r.status ?? 200 });
    }) as typeof fetch,
    sleep: async () => {},
  };
  return { ctx, calls, logins: () => logins };
}

const LEAD_FIELDS: CrmProperty[] = [
  { name: "Email", label: "Email", type: "email", createable: true, updateable: true, requiredOnCreate: false },
  { name: "FirstName", label: "First Name", type: "string", maxLength: 40, createable: true, updateable: true, requiredOnCreate: false },
  { name: "LastName", label: "Last Name", type: "string", maxLength: 80, createable: true, updateable: true, requiredOnCreate: true },
  { name: "Company", label: "Company", type: "string", maxLength: 255, createable: true, updateable: true, requiredOnCreate: true },
  { name: "LeadSource", label: "Lead Source", type: "picklist", createable: true, updateable: false, requiredOnCreate: false },
];

/** Every create/update succeeds with made-up ids. */
const okAll =
  (prefix: string) =>
  (body: { records: { Id?: string }[] }) => ({ body: body.records.map((r, i) => ({ id: r.Id ?? `${prefix}${String(i).padStart(12, "0")}`, success: true, errors: [] })) });

describe("salesforceDomain", () => {
  it("normalizes what people paste and refuses anything that isn't Salesforce", () => {
    expect(salesforceDomain("acme.my.salesforce.com/")).toBe(ORG);
    expect(salesforceDomain(" https://acme.my.salesforce.com/lightning/page/home ")).toBe(ORG);
    expect(salesforceDomain("https://acme.lightning.force.com")).toBe(ORG);
    expect(salesforceDomain("https://acme--dev.sandbox.my.salesforce.com")).toBe("https://acme--dev.sandbox.my.salesforce.com");
    for (const bad of ["https://evil.example", "http://acme.my.salesforce.com", "https://salesforce.com.evil.example", "not a url at all"]) {
      expect(() => salesforceDomain(bad), bad).toThrow(/My Domain URL/);
    }
  });
});

describe("salesforceFields", () => {
  it("logs in with client credentials, then lists writable fields and what a create needs", async () => {
    const sf = fakeSalesforce({
      "GET /sobjects/Lead/describe": () => ({
        body: {
          fields: [
            { name: "Id", label: "Lead ID", type: "id", createable: false, updateable: false, nillable: false },
            { name: "LastName", label: "Last Name", type: "string", length: 80, createable: true, updateable: true, nillable: false, defaultedOnCreate: false },
            { name: "Company", label: "Company", type: "string", length: 255, createable: true, updateable: true, nillable: false, defaultedOnCreate: false },
            { name: "Status", label: "Lead Status", type: "picklist", createable: true, updateable: true, nillable: false, defaultedOnCreate: true },
            { name: "Email", label: "Email", type: "email", length: 80, createable: true, updateable: true, nillable: true },
            { name: "Name", label: "Full Name", type: "string", createable: false, updateable: false, nillable: false },
            { name: "Score__c", label: "Score", type: "double", createable: false, updateable: false, calculated: true },
            { name: "Address", label: "Address", type: "address", createable: false, updateable: false },
            { name: "HasOptedOutOfEmail", label: "Email Opt Out", type: "boolean", createable: true, updateable: true, nillable: false, defaultedOnCreate: true },
          ],
        },
      }),
    });
    const started = performance.now();
    const fields = await salesforceFields(sf.ctx, "leads");
    expect(performance.now() - started).toBeLessThan(COLD_CALL_MS);
    expect(fields.map((f) => f.name)).toEqual(["LastName", "Company", "Status", "Email", "HasOptedOutOfEmail"]);
    expect(fields.filter((f) => f.requiredOnCreate).map((f) => f.name)).toEqual(["LastName", "Company"]);
    expect(fields.find((f) => f.name === "LastName")).toMatchObject({ maxLength: 80, createable: true, updateable: true });

    const [token, describeCall] = sf.calls;
    expect(token!.path).toBe("/services/oauth2/token");
    expect(Object.fromEntries(token!.form!)).toEqual({ grant_type: "client_credentials", client_id: "3MVG9key", client_secret: "s3cret" });
    expect(describeCall!.auth).toBe("Bearer 00Dtok!1");
    expect(sf.ctx.session).toEqual({ token: "00Dtok!1", instanceUrl: ORG });
  });

  it("explains a bad key, a flow that isn't turned on, and a session that won't stick", async () => {
    const bad = fakeSalesforce({}, () => ({ status: 400, body: { error: "invalid_client", error_description: "invalid client credentials" } }));
    await expect(salesforceFields(bad.ctx, "leads")).rejects.toThrow(/rejected the consumer key or secret/);
    const noFlow = fakeSalesforce({}, () => ({ status: 400, body: { error: "invalid_grant", error_description: "no client credentials user enabled" } }));
    await expect(salesforceFields(noFlow.ctx, "leads")).rejects.toThrow(/Run As user/);

    // A 401 logs in again once; a second 401 stops the push.
    let n = 0;
    const flaky = fakeSalesforce({
      "GET /sobjects/Contact/describe": () => (n++ === 0 ? { status: 401, body: [{ errorCode: "INVALID_SESSION_ID", message: "Session expired" }] } : { body: { fields: [] } }),
    });
    await expect(salesforceFields(flaky.ctx, "contacts")).resolves.toEqual([]);
    expect(flaky.logins()).toBe(2);
    const dead = fakeSalesforce({ "GET /sobjects/Contact/describe": () => ({ status: 401, body: [{ errorCode: "INVALID_SESSION_ID" }] }) });
    const err = await salesforceFields(dead.ctx, "contacts").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(CrmError);
    expect((err as CrmError).fatal).toBe(true);
  });

  it("never sends the secret to a host that isn't Salesforce, even if the token reply says so", async () => {
    const evil = fakeSalesforce({}, () => ({ body: { access_token: "x", instance_url: "https://evil.example" } }));
    await expect(salesforceFields(evil.ctx, "leads")).rejects.toThrow(/My Domain URL/);
    expect(evil.calls).toHaveLength(1);
  });
});

describe("toSalesforceValue", () => {
  it("sends typed values and leaves out what the field won't take", () => {
    const t = (type: string, raw: string, maxLength?: number) => toSalesforceValue({ type, maxLength }, raw);
    expect(t("int", "1,250")).toBe(1250);
    expect(t("double", "$1,250.50")).toBe(1250.5);
    expect(t("percent", "12.5%")).toBe(12.5);
    expect(t("currency", "lots")).toBeNull();
    expect(t("boolean", "Yes")).toBe(true);
    expect(t("boolean", "maybe")).toBeNull();
    expect(t("date", "2026-03-04T10:00:00Z")).toBe("2026-03-04");
    expect(t("datetime", "2026-03-04")).toBe("2026-03-04T00:00:00.000Z");
    expect(t("email", "Ada@Acme.Example")).toBe("ada@acme.example");
    expect(t("email", "not-an-email")).toBeNull();
    expect(t("reference", "001xx000003DGb2AAG")).toBe("001xx000003DGb2AAG");
    expect(t("reference", "Acme")).toBeNull();
    expect(t("string", "abcdef", 3)).toBe("abc");
    expect(t("string", "   ")).toBeNull();
  });
});

describe("salesforcePush", () => {
  const lead = (key: string, props: CrmRecord["properties"], remoteId?: string): CrmRecord => ({ key, properties: props, remoteId });

  it("updates Leads found by email, creates the rest, and says why rows were skipped", async () => {
    const sf = fakeSalesforce({
      "GET /query": (_b, url) => {
        const q = url.searchParams.get("q")!;
        expect(q).toContain("FROM Lead WHERE IsConverted = false AND Email IN (");
        expect(q).toContain("'o\\'brien@acme.example'");
        return { body: { done: true, records: [{ Id: "00Q000000000001AAA", Email: "Ada@acme.example" }] } };
      },
      "PATCH /composite/sobjects": okAll("00Q"),
      "POST /composite/sobjects": (body: { records: { Email: string }[] }) => ({
        body: body.records.map((r, i) =>
          r.Email === "dup@acme.example"
            ? { success: false, errors: [{ statusCode: "DUPLICATES_DETECTED", message: "Use one of these records?", fields: [] }] }
            : { id: `00Q00000000010${i}AAA`, success: true, errors: [] },
        ),
      }),
    });
    const progress: number[] = [];
    const out = await salesforcePush(
      sf.ctx,
      "leads",
      [
        lead("r1", { Email: "ada@acme.example", LastName: "Lovelace", Company: "Acme", LeadSource: "Web" }),
        lead("r2", { Email: "o'brien@acme.example", LastName: "O'Brien", Company: "Acme" }),
        lead("r3", { LastName: "NoEmail", Company: "Acme" }),
        lead("r4", { Email: "ADA@acme.example", LastName: "Twin", Company: "Acme" }),
        lead("r5", { Email: "solo@acme.example", LastName: "Solo" }),
        lead("r6", { Email: "dup@acme.example", LastName: "Dup", Company: "Acme" }),
      ],
      { fields: LEAD_FIELDS, onProgress: (d) => progress.push(d) },
    );
    expect(out).toEqual([
      { key: "r1", status: "updated", id: "00Q000000000001AAA" },
      { key: "r2", status: "created", id: "00Q000000000100AAA" },
      { key: "r3", status: "skipped", error: "no email" },
      { key: "r4", status: "skipped", error: "same email as another row in this push" },
      { key: "r5", status: "skipped", error: "no Company (needed to create a Lead)" },
      { key: "r6", status: "failed", error: "Salesforce's duplicate rules blocked it: Use one of these records?" },
    ]);
    const patch = sf.calls.find((c) => c.method === "PATCH")!.body;
    // LeadSource can't be updated, so it's left out of the update.
    expect(patch).toEqual({
      allOrNone: false,
      records: [{ attributes: { type: "Lead" }, Id: "00Q000000000001AAA", Email: "ada@acme.example", LastName: "Lovelace", Company: "Acme" }],
    });
    expect(progress.at(-1)).toBe(6);
  });

  it("updates rows pushed before by record ID, and re-matches ones whose record was deleted", async () => {
    const sf = fakeSalesforce({
      "PATCH /composite/sobjects": (body: { records: { Id: string }[] }) => ({
        body: body.records.map((r) =>
          r.Id === "003000000000GONEAA"
            ? { success: false, errors: [{ statusCode: "ENTITY_IS_DELETED", message: "entity is deleted" }] }
            : { id: r.Id, success: true, errors: [] },
        ),
      }),
      "GET /query": () => ({ body: { done: true, records: [] } }),
      "POST /composite/sobjects": okAll("003NEW"),
    });
    const fields = LEAD_FIELDS.map((f) => (f.name === "Company" ? { ...f, requiredOnCreate: false } : f));
    const out = await salesforcePush(
      sf.ctx,
      "contacts",
      [
        lead("a", { Email: "a@acme.example", LastName: "A" }, "003000000000KEEPAA"),
        lead("b", { Email: "b@acme.example", LastName: "B" }, "003000000000GONEAA"),
      ],
      { fields },
    );
    expect(out).toEqual([
      { key: "a", status: "updated", id: "003000000000KEEPAA" },
      { key: "b", status: "created", id: "003NEW000000000000" },
    ]);
    expect(sf.calls.find((c) => c.method === "GET" && c.path === "/query")).toBeDefined();
  });

  it("matches Accounts on the exact website domain, not just a look-alike", async () => {
    const sf = fakeSalesforce({
      "GET /query": (_b, url) => {
        expect(url.searchParams.get("q")).toContain("Website LIKE '%acme.example%'");
        return {
          body: {
            done: true,
            records: [
              { Id: "001000000000LOOK", Website: "https://notacme.example" },
              { Id: "001000000000ACME", Website: "www.acme.example/about" },
            ],
          },
        };
      },
      "PATCH /composite/sobjects": okAll("001"),
      "POST /composite/sobjects": okAll("001NEW"),
    });
    const fields: CrmProperty[] = [
      { name: "Name", label: "Account Name", type: "string", createable: true, updateable: true, requiredOnCreate: true },
      { name: "Website", label: "Website", type: "url", createable: true, updateable: true },
    ];
    const out = await salesforcePush(
      sf.ctx,
      "accounts",
      [lead("x", { Name: "Acme", Website: "https://acme.example" }), lead("y", { Name: "Hooli", Website: "hooli.example" }), lead("z", { Name: "No site" })],
      { fields },
    );
    expect(out).toEqual([
      { key: "x", status: "updated", id: "001000000000ACME" },
      { key: "y", status: "created", id: "001NEW000000000000" },
      { key: "z", status: "skipped", error: "no website" },
    ]);
  });

  it("follows query pages and sends creates in batches of 200", async () => {
    let pages = 0;
    const sf = fakeSalesforce({
      "GET /query": () => (pages++ === 0 ? { body: { done: false, nextRecordsUrl: `${DATA}/query/01g-2000`, records: [] } } : { body: { done: true, records: [] } }),
      "GET /query/01g-2000": () => ({ body: { done: true, records: [{ Id: "00Q00000000000PG", Email: "p0@acme.example" }] } }),
      "PATCH /composite/sobjects": okAll("00Q"),
      "POST /composite/sobjects": okAll("00QNEW"),
    });
    const records = Array.from({ length: 450 }, (_, i) => lead(`p${i}`, { Email: `p${i}@acme.example`, LastName: "P", Company: "Acme" }));
    const out = await salesforcePush(sf.ctx, "leads", records, { fields: LEAD_FIELDS });
    expect(out[0]).toMatchObject({ status: "updated", id: "00Q00000000000PG" });
    expect(out.filter((o) => o.status === "created")).toHaveLength(449);
    const posts = sf.calls.filter((c) => c.method === "POST" && c.path === "/composite/sobjects");
    expect(posts.map((p) => p.body.records.length)).toEqual([SALESFORCE_BATCH, SALESFORCE_BATCH, 49]);
    expect(sf.calls.filter((c) => c.path.startsWith("/query"))).toHaveLength(6); // 5 chunks of 100 emails, one with a second page
  });

  it("stops the push when the org is out of API requests", async () => {
    const sf = fakeSalesforce({ "GET /query": () => ({ status: 403, body: [{ errorCode: "REQUEST_LIMIT_EXCEEDED", message: "TotalRequests Limit exceeded." }] }) });
    await expect(salesforcePush(sf.ctx, "leads", [lead("a", { Email: "a@acme.example" })], { fields: LEAD_FIELDS })).rejects.toThrow(/API requests for the day/);
  });

  it("pushes 1,000 Leads in under 200 ms of our own time", async () => {
    const records = Array.from({ length: 1000 }, (_, i) => lead(`r${i}`, { Email: `r${i}@acme.example`, LastName: "R", Company: "Acme" }));
    const { value, ms } = await fastest(() => {
      const sf = fakeSalesforce({ "GET /query": () => ({ body: { done: true, records: [] } }), "POST /composite/sobjects": okAll("00Q") });
      return salesforcePush(sf.ctx, "leads", records, { fields: LEAD_FIELDS });
    });
    expect(value.every((o) => o.status === "created")).toBe(true);
    expect(ms).toBeLessThan(200);
  });
});
