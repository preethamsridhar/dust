import { describe, expect, it } from "vitest";
import { COLD_CALL_MS, fastest } from "./timing.ts";
import { HUBSPOT_BATCH, hubspotProperties, hubspotPush, toHubspotValue, type CrmContext } from "../src/crm/hubspot.ts";

const API = "https://api.hubapi.com";

type Handler = (body: any, url?: URL) => { status?: number; body: unknown; headers?: Record<string, string> };

/** A fake HubSpot. Routes are "METHOD /path"; every request is recorded. */
function fakeHubspot(routes: Record<string, Handler>) {
  const calls: { method: string; path: string; body: any; auth: string | null }[] = [];
  const sleeps: number[] = [];
  const ctx: CrmContext = {
    token: "pat-na1-test",
    fetch: (async (input: string | URL, init?: RequestInit) => {
      const url = new URL(String(input));
      const method = init?.method ?? "GET";
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, path: url.pathname, body, auth: new Headers(init?.headers).get("authorization") });
      const h = routes[`${method} ${url.pathname}`];
      if (!h) return new Response(JSON.stringify({ status: "error", message: "no route" }), { status: 404 });
      const r = h(body, url);
      return new Response(JSON.stringify(r.body), { status: r.status ?? 200, headers: { "content-type": "application/json", ...r.headers } });
    }) as typeof fetch,
    sleep: async (ms) => {
      sleeps.push(ms);
    },
  };
  return { ctx, calls, sleeps };
}

const UPSERT = "POST /crm/objects/2026-09/contacts/batch/upsert";
const SEARCH = "POST /crm/objects/2026-09/companies/search";
const CREATE = "POST /crm/objects/2026-09/companies/batch/create";
const UPDATE = "POST /crm/objects/2026-09/companies/batch/update";

/** Upsert that creates every contact whose email has "new" in it. */
const upsertAll: Handler = (body) => ({
  body: {
    status: "COMPLETE",
    results: body.inputs.map((inp: any, i: number) => ({
      id: `c${inp.id}`,
      new: inp.id.includes("new"),
      properties: { email: inp.id },
      objectWriteTraceId: inp.objectWriteTraceId,
      archived: false,
      createdAt: "",
      updatedAt: "",
      _i: i,
    })),
  },
});

async function timed<T>(fn: () => Promise<T>) {
  const t = performance.now();
  const value = await fn();
  return { value, ms: performance.now() - t };
}

describe("hubspot properties", () => {
  it("lists writable, visible properties with their types, using a Bearer token", async () => {
    const { ctx, calls } = fakeHubspot({
      "GET /crm/properties/2026-09/contacts": () => ({
        body: {
          results: [
            { name: "email", label: "Email", type: "string", fieldType: "text", hasUniqueValue: false, modificationMetadata: { readOnlyValue: false } },
            { name: "jobtitle", label: "Job Title", type: "string", fieldType: "text", modificationMetadata: { readOnlyValue: false } },
            { name: "hs_object_id", label: "Record ID", type: "number", fieldType: "number", modificationMetadata: { readOnlyValue: true } },
            { name: "secret_flag", label: "Hidden", type: "bool", fieldType: "booleancheckbox", hidden: true, modificationMetadata: { readOnlyValue: false } },
            { name: "score", label: "Score", type: "number", fieldType: "calculation_equation", calculated: true, modificationMetadata: { readOnlyValue: false } },
            { name: "numemployees", label: "Employees", type: "number", fieldType: "number", modificationMetadata: { readOnlyValue: false } },
          ],
        },
      }),
    });
    const { value: props, ms } = await timed(() => hubspotProperties(ctx, "contacts"));
    expect(props.map((p) => p.name)).toEqual(["email", "jobtitle", "numemployees"]);
    expect(props[0]).toEqual({ name: "email", label: "Email", type: "string" });
    // Kept in HubSpot's own order, which groups related fields.
    expect(calls[0]!.auth).toBe("Bearer pat-na1-test");
    expect(ms).toBeLessThan(COLD_CALL_MS);
  });

  it("explains a rejected token and a missing scope", async () => {
    const rejected = fakeHubspot({ "GET /crm/properties/2026-09/contacts": () => ({ status: 401, body: { status: "error", message: "Authentication credentials not found." } }) });
    await expect(hubspotProperties(rejected.ctx, "contacts")).rejects.toThrow("HubSpot rejected the token");
    const scope = fakeHubspot({
      "GET /crm/properties/2026-09/companies": () => ({ status: 403, body: { status: "error", message: "This app hasn't been granted all required scopes", category: "MISSING_SCOPES" } }),
    });
    await expect(hubspotProperties(scope.ctx, "companies")).rejects.toThrow(/scope/i);
  });
});

describe("toHubspotValue", () => {
  it("cleans values for the property's type, and drops what HubSpot would reject", () => {
    expect(toHubspotValue("number", "$1,200,000")).toBe("1200000");
    expect(toHubspotValue("number", " 42.5 ")).toBe("42.5");
    expect(toHubspotValue("number", "51-200")).toBeNull();
    expect(toHubspotValue("bool", "Yes")).toBe("true");
    expect(toHubspotValue("bool", "false")).toBe("false");
    expect(toHubspotValue("bool", "maybe")).toBeNull();
    expect(toHubspotValue("date", "2026-03-04")).toBe("2026-03-04");
    expect(toHubspotValue("date", "2026-03-04T10:00:00Z")).toBe("2026-03-04");
    expect(toHubspotValue("date", "last spring")).toBeNull();
    expect(toHubspotValue("string", "  Head of Sales ")).toBe("Head of Sales");
    expect(toHubspotValue("string", "")).toBeNull();
    expect(toHubspotValue("string", "x".repeat(70_000))!.length).toBe(65_536);
  });
});

describe("hubspot push: contacts", () => {
  it("upserts by email in batches of 100 and reports created vs updated", async () => {
    const { ctx, calls } = fakeHubspot({ [UPSERT]: upsertAll });
    const records = Array.from({ length: 250 }, (_, i) => ({
      key: `row${i}`,
      properties: { email: i % 2 ? `new${i}@acme.example` : `old${i}@acme.example`, firstname: "Ada" },
    }));
    const progress: number[] = [];
    const out = await hubspotPush(ctx, "contacts", records, (done) => progress.push(done));
    expect(HUBSPOT_BATCH).toBe(100);
    expect(calls.map((c) => c.body.inputs.length)).toEqual([100, 100, 50]);
    expect(calls[0]!.body.inputs[0]).toEqual({
      id: "old0@acme.example",
      idProperty: "email",
      objectWriteTraceId: "row0",
      properties: { email: "old0@acme.example", firstname: "Ada" },
    });
    expect(out).toHaveLength(250);
    expect(out[0]).toEqual({ key: "row0", status: "updated", id: "cold0@acme.example" });
    expect(out[1]).toEqual({ key: "row1", status: "created", id: "cnew1@acme.example" });
    expect(progress).toEqual([100, 200, 250]);
  });

  it("skips rows without a usable email, and duplicate emails after the first", async () => {
    const { ctx, calls } = fakeHubspot({ [UPSERT]: upsertAll });
    const out = await hubspotPush(ctx, "contacts", [
      { key: "a", properties: { email: "Ada@Acme.example" } },
      { key: "b", properties: { firstname: "No email" } },
      { key: "c", properties: { email: "not an email" } },
      { key: "d", properties: { email: "ada@acme.example" } },
    ]);
    expect(calls[0]!.body.inputs.map((i: any) => i.id)).toEqual(["ada@acme.example"]);
    expect(out.map((o) => [o.key, o.status, o.error ?? ""])).toEqual([
      ["a", "updated", ""],
      ["b", "skipped", "no email"],
      ["c", "skipped", "no email"],
      ["d", "skipped", "same email as another row in this push"],
    ]);
  });

  it("maps a 207's per-record errors back to rows", async () => {
    const { ctx } = fakeHubspot({
      [UPSERT]: (body) => ({
        status: 207,
        body: {
          status: "COMPLETE",
          results: [{ id: "1", new: true, properties: { email: body.inputs[0].id }, objectWriteTraceId: "a" }],
          numErrors: 1,
          errors: [{ status: "error", category: "VALIDATION_ERROR", message: "Property values were not valid: lifecyclestage", context: { objectWriteTraceId: ["b"] } }],
        },
      }),
    });
    const out = await hubspotPush(ctx, "contacts", [
      { key: "a", properties: { email: "a@acme.example" } },
      { key: "b", properties: { email: "b@acme.example", lifecyclestage: "bogus" } },
    ]);
    expect(out).toEqual([
      { key: "a", status: "created", id: "1" },
      { key: "b", status: "failed", error: "Property values were not valid: lifecyclestage" },
    ]);
  });

  it("when HubSpot rejects a whole batch, retries rows one by one so only the bad one fails", async () => {
    const { ctx, calls } = fakeHubspot({
      [UPSERT]: (body) =>
        body.inputs.some((i: any) => i.properties.lifecyclestage === "bogus")
          ? { status: 400, body: { status: "error", message: "Property values were not valid", category: "VALIDATION_ERROR" } }
          : upsertAll(body),
    });
    const out = await hubspotPush(ctx, "contacts", [
      { key: "a", properties: { email: "new-a@acme.example" } },
      { key: "b", properties: { email: "b@acme.example", lifecyclestage: "bogus" } },
      { key: "c", properties: { email: "c@acme.example" } },
    ]);
    expect(calls.map((c) => c.body.inputs.length)).toEqual([3, 1, 1, 1]);
    expect(out.map((o) => o.status)).toEqual(["created", "failed", "updated"]);
    expect(out[1]!.error).toContain("not valid");
  });

  it("waits and retries when rate limited", async () => {
    let n = 0;
    const { ctx, sleeps } = fakeHubspot({
      [UPSERT]: (body) => (n++ === 0 ? { status: 429, body: { status: "error", message: "rate limit", errorType: "RATE_LIMIT" }, headers: { "retry-after": "2" } } : upsertAll(body)),
    });
    const out = await hubspotPush(ctx, "contacts", [{ key: "a", properties: { email: "a@acme.example" } }]);
    expect(out[0]!.status).toBe("updated");
    expect(sleeps).toEqual([2000]);
  });

  it("stops with a clear error on a rejected token rather than failing every row", async () => {
    const { ctx, calls } = fakeHubspot({ [UPSERT]: () => ({ status: 401, body: { status: "error", message: "expired" } }) });
    const records = Array.from({ length: 150 }, (_, i) => ({ key: `r${i}`, properties: { email: `r${i}@acme.example` } }));
    await expect(hubspotPush(ctx, "contacts", records)).rejects.toThrow("HubSpot rejected the token");
    expect(calls).toHaveLength(1);
  });

  it("pushes 1,000 contacts in under 200 ms of our own time", async () => {
    const { ctx } = fakeHubspot({ [UPSERT]: upsertAll });
    const records = Array.from({ length: 1000 }, (_, i) => ({ key: `r${i}`, properties: { email: `r${i}@acme.example`, firstname: "A", lastname: "B" } }));
    const { value, ms } = await fastest(() => hubspotPush(ctx, "contacts", records));
    expect(value.every((o) => o.status === "updated")).toBe(true);
    expect(ms).toBeLessThan(200);
  });
});

describe("hubspot push: companies", () => {
  it("finds existing companies by domain, updates them, and creates the rest", async () => {
    const { ctx, calls } = fakeHubspot({
      [SEARCH]: (body) => {
        const values: string[] = body.filterGroups[0].filters[0].values;
        return { body: { total: 1, results: values.includes("acme.example") ? [{ id: "900", properties: { domain: "acme.example" } }] : [] } };
      },
      [UPDATE]: (body) => ({ body: { status: "COMPLETE", results: body.inputs.map((i: any) => ({ id: i.id, properties: i.properties })) } }),
      [CREATE]: (body) => ({
        status: 201,
        body: { status: "COMPLETE", results: body.inputs.map((i: any, n: number) => ({ id: `new${n}`, properties: i.properties })) },
      }),
    });
    const out = await hubspotPush(ctx, "companies", [
      { key: "a", properties: { domain: "https://www.Acme.example/about", name: "Acme" } },
      { key: "b", properties: { domain: "globex.example", name: "Globex" } },
      { key: "c", properties: { name: "No domain" } },
    ]);
    const search = calls.find((c) => c.path.endsWith("/search"))!;
    expect(search.body.filterGroups[0].filters[0]).toEqual({ propertyName: "domain", operator: "IN", values: ["acme.example", "globex.example"] });
    const update = calls.find((c) => c.path.endsWith("/batch/update"))!;
    expect(update.body.inputs).toEqual([{ id: "900", objectWriteTraceId: "a", properties: { domain: "acme.example", name: "Acme" } }]);
    const create = calls.find((c) => c.path.endsWith("/batch/create"))!;
    expect(create.body.inputs).toEqual([{ associations: [], objectWriteTraceId: "b", properties: { domain: "globex.example", name: "Globex" } }]);
    expect(out).toEqual([
      { key: "a", status: "updated", id: "900" },
      { key: "b", status: "created", id: "new0" },
      { key: "c", status: "skipped", error: "no domain" },
    ]);
  });

  it("updates a company it pushed before by its record ID, without searching", async () => {
    const { ctx, calls } = fakeHubspot({
      [UPDATE]: (body) => ({ body: { status: "COMPLETE", results: body.inputs.map((i: any) => ({ id: i.id, properties: i.properties })) } }),
    });
    const out = await hubspotPush(ctx, "companies", [{ key: "a", remoteId: "777", properties: { domain: "acme.example", name: "Acme Inc" } }]);
    expect(calls.map((c) => c.path)).toEqual(["/crm/objects/2026-09/companies/batch/update"]);
    expect(out).toEqual([{ key: "a", status: "updated", id: "777" }]);
  });
});
