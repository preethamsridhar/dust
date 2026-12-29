import type { Column, CrmPushSummary, Row, TableEvent } from "@dust/core";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { createApp } from "../src/app.ts";
import { CrmPusher } from "../src/crm.ts";
import { Store } from "../src/db.ts";
import { EventBus, Runner } from "../src/runner.ts";
import { Settings } from "../src/settings.ts";
import { createFakeHubspot, type FakeHubspot } from "./fakeHubspot.ts";

const TOKEN = "pat-na1-test";

function setup(env: Record<string, string> = { HUBSPOT_ACCESS_TOKEN: TOKEN }) {
  const store = new Store(":memory:");
  const settings = new Settings(store, env);
  const bus = new EventBus();
  const hubspot: FakeHubspot = createFakeHubspot(TOKEN);
  const fetchFn = (async (input: string | URL, init?: RequestInit) => {
    const u = String(input);
    if (u.startsWith("https://api.hubapi.com/")) return hubspot.handle(new Request(u, init));
    return new Response("nope", { status: 404 });
  }) as typeof fetch;
  const runner = new Runner({ store, settings, bus, makeResearcher: () => ({ research: async () => ({ text: "", sources: [] }) }), fetch: fetchFn });
  const crm = new CrmPusher({ store, settings, bus, fetch: fetchFn, sleep: async () => {} });
  const app = createApp({ store, settings, runner, bus, crm });
  const events: TableEvent[] = [];

  const call = async <T = any>(method: string, path: string, body?: unknown) => {
    const init: RequestInit = { method, headers: {} };
    if (body !== undefined) {
      init.body = typeof body === "string" ? body : JSON.stringify(body);
      (init.headers as Record<string, string>)["content-type"] = typeof body === "string" ? "text/csv" : "application/json";
    }
    const res = await app.request(`/api${path}`, init);
    const text = await res.text();
    return { status: res.status, json: (text ? JSON.parse(text) : undefined) as T, text };
  };

  /** A table of people; returns ids by column name. */
  const leads = async (csv: string) => {
    const created = await call<{ id: string }>("POST", "/tables/import?name=Leads", csv);
    const snap = await call<{ columns: Column[]; rows: Row[] }>("GET", `/tables/${created.json.id}`);
    bus.subscribe(created.json.id, (e) => events.push(e));
    const col = (name: string) => snap.json.columns.find((c) => c.name === name)!.id;
    return { id: created.json.id, col, rows: snap.json.rows };
  };

  const waitForPush = async (id: string): Promise<CrmPushSummary> => {
    for (let i = 0; i < 200; i++) {
      const p = await call<CrmPushSummary>("GET", `/crm/pushes/${id}`);
      if (p.json.status !== "running") return p.json;
      await new Promise((r) => setTimeout(r, 5));
    }
    throw new Error("push never finished");
  };

  return { store, settings, bus, hubspot, crm, app, call, leads, waitForPush, events };
}

const PEOPLE = "First name,Last name,Email,Title,Employees\nAda,Lovelace,ada@acme.example,CTO,\"1,200\"\nGrace,Hopper,,Admiral,\nAlan,Turing,alan@bletchley.example,,lots\n";

describe("HubSpot key", () => {
  it("comes from HUBSPOT_ACCESS_TOKEN or Settings, and is never sent to the browser", async () => {
    const t = setup({});
    expect((await t.call("GET", "/settings")).json.crm).toEqual([
      expect.objectContaining({ id: "hubspot", name: "HubSpot", keyEnv: "HUBSPOT_ACCESS_TOKEN", keySource: null }),
      expect.objectContaining({ id: "salesforce", name: "Salesforce", keySource: null }),
    ]);
    const saved = await t.call("PUT", "/settings", { keys: { hubspot: "pat-na1-saved" } });
    expect(saved.json.crm[0].keySource).toBe("settings");
    expect(saved.text).not.toContain("pat-na1-saved");
    expect((await t.call("GET", "/meta")).text).not.toContain("pat-na1-saved");
    const env = setup();
    expect((await env.call("GET", "/settings")).json.crm[0].keySource).toBe("env");
  });
});

describe("HubSpot properties", () => {
  let t: ReturnType<typeof setup>;
  afterEach(() => t.store.close());

  it("lists the writable properties for contacts and companies", async () => {
    t = setup();
    const started = performance.now();
    const res = await t.call<{ properties: { name: string }[] }>("GET", "/crm/hubspot/properties/contacts");
    expect(res.status).toBe(200);
    expect(res.json.properties.map((p) => p.name)).toContain("jobtitle");
    expect(res.json.properties.map((p) => p.name)).not.toContain("hs_object_id");
    expect(performance.now() - started).toBeLessThan(100);
    expect((await t.call("GET", "/crm/hubspot/properties/deals")).status).toBe(400);
  });

  it("asks for a key when there is none, and explains a rejected one", async () => {
    t = setup({});
    const none = await t.call("GET", "/crm/hubspot/properties/contacts");
    expect(none.status).toBe(400);
    expect(none.json.error).toMatch(/HubSpot key/);
    t.store.close();
    t = setup({ HUBSPOT_ACCESS_TOKEN: "pat-na1-wrong" });
    const bad = await t.call("GET", "/crm/hubspot/properties/contacts");
    expect(bad.status).toBe(502);
    expect(bad.json.error).toMatch(/rejected the token/);
  });
});

describe("pushing to HubSpot", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup()));
  afterEach(() => t.store.close());

  const contactMapping = (col: (n: string) => string) => ({
    [col("First name")]: "firstname",
    [col("Last name")]: "lastname",
    [col("Email")]: "email",
    [col("Title")]: "jobtitle",
  });

  it("upserts contacts, skips rows without an email, and writes the record ID back", async () => {
    const { id, col } = await t.leads(PEOPLE);
    t.hubspot.contacts.set("alan@bletchley.example", { id: "55", properties: { email: "alan@bletchley.example" } });

    const started = await t.call<CrmPushSummary>("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col), writeBack: true });
    expect(started.status).toBe(202);
    expect(started.json).toMatchObject({ status: "running", total: 3, object: "contacts" });

    const done = await t.waitForPush(started.json.id);
    expect(done).toMatchObject({ status: "done", total: 3, done: 3, created: 1, updated: 1, failed: 0, skipped: 1 });
    expect(done.problems).toEqual([expect.objectContaining({ status: "skipped", error: "no email", rowLabel: "Grace Hopper" })]);

    // HubSpot got clean values; empty cells were left out rather than clearing anything.
    expect(t.hubspot.contacts.get("ada@acme.example")!.properties).toEqual({ email: "ada@acme.example", firstname: "Ada", lastname: "Lovelace", jobtitle: "CTO" });
    expect(t.hubspot.contacts.get("alan@bletchley.example")!.properties).toEqual({ email: "alan@bletchley.example", firstname: "Alan", lastname: "Turing" });

    const snap = await t.call<{ columns: Column[]; rows: Row[] }>("GET", `/tables/${id}`);
    const idCol = snap.json.columns.find((c) => c.name === "HubSpot contact ID")!;
    expect(idCol).toBeDefined();
    expect(snap.json.rows.map((r) => r.cells[idCol.id]?.value ?? null)).toEqual([t.hubspot.contacts.get("ada@acme.example")!.id, null, "55"]);
    expect(t.events.some((e) => e.type === "push" && e.push.status === "done")).toBe(true);

    // The mapping is remembered for next time.
    const cfg = await t.call("GET", `/tables/${id}/crm/hubspot/contacts`);
    expect(cfg.json).toMatchObject({ mapping: contactMapping(col), writeBack: true, lastPush: { id: started.json.id, status: "done" } });
  });

  it("a second push updates the same records and reuses the ID column", async () => {
    const { id, col } = await t.leads(PEOPLE);
    const first = await t.waitForPush((await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col), writeBack: true })).json.id);
    expect(first.created).toBe(2);
    const second = await t.waitForPush((await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col), writeBack: true })).json.id);
    expect(second).toMatchObject({ created: 0, updated: 2 });
    const snap = await t.call<{ columns: Column[] }>("GET", `/tables/${id}`);
    expect(snap.json.columns.filter((c) => c.name.startsWith("HubSpot contact ID"))).toHaveLength(1);
  });

  it("pushes only the rows asked for", async () => {
    const { id, col, rows } = await t.leads(PEOPLE);
    const done = await t.waitForPush(
      (await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col), rowIds: [rows[2]!.id] })).json.id,
    );
    expect(done).toMatchObject({ total: 1, created: 1 });
    expect([...t.hubspot.contacts.keys()]).toEqual(["alan@bletchley.example"]);
  });

  it("companies: cleans numbers, finds existing ones by domain, then remembers their IDs", async () => {
    const { id, col } = await t.leads("Company,Domain,Employees\nAcme,https://www.acme.example,\"1,200\"\nGlobex,globex.example,unknown\n");
    t.hubspot.companies.set("acme.example", { id: "900", properties: { domain: "acme.example", name: "ACME old" } });
    const mapping = { [col("Company")]: "name", [col("Domain")]: "domain", [col("Employees")]: "numberofemployees" };
    const done = await t.waitForPush((await t.call("POST", `/tables/${id}/crm/hubspot/companies/push`, { mapping })).json.id);
    expect(done).toMatchObject({ created: 1, updated: 1, failed: 0 });
    expect(t.hubspot.companies.get("acme.example")!.properties).toEqual({ domain: "acme.example", name: "Acme", numberofemployees: "1200" });
    expect(t.hubspot.companies.get("globex.example")!.properties).toEqual({ domain: "globex.example", name: "Globex" });

    t.hubspot.requests.length = 0;
    await t.waitForPush((await t.call("POST", `/tables/${id}/crm/hubspot/companies/push`, { mapping })).json.id);
    expect(t.hubspot.requests.map((r) => r.path)).toEqual(["/crm/objects/2026-09/companies/batch/update"]);
  });

  it("validates the mapping before anything is sent", async () => {
    const { id, col } = await t.leads(PEOPLE);
    const push = (body: unknown, object = "contacts") => t.call("POST", `/tables/${id}/crm/hubspot/${object}/push`, body);
    expect((await push({ mapping: { [col("First name")]: "firstname" } })).json.error).toMatch(/Email/i);
    expect((await push({ mapping: { [col("Email")]: "email", [col("Title")]: "hs_object_id" } })).json.error).toMatch(/hs_object_id/);
    expect((await push({ mapping: { col_nope: "email" } })).status).toBe(400);
    expect((await push({ mapping: { [col("Email")]: "email", [col("Title")]: "email" } })).json.error).toMatch(/twice/);
    expect((await push({ mapping: { [col("Email")]: "name" } }, "companies")).json.error).toMatch(/domain/i);
    expect(t.hubspot.requests.filter((r) => r.method === "POST")).toHaveLength(0);
  });

  it("refuses a second push on the same table while one runs", async () => {
    const { id, col } = await t.leads(PEOPLE);
    t.hubspot.delayMs = 30;
    const first = await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col) });
    const second = await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col) });
    expect(second.status).toBe(409);
    await t.waitForPush(first.json.id);
  });

  it("a rejected token fails the push with a reason and writes nothing back", async () => {
    const { id, col } = await t.leads(PEOPLE);
    await t.call("GET", "/crm/hubspot/properties/contacts"); // warm the property cache
    t.hubspot.token = "rotated";
    const done = await t.waitForPush((await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: contactMapping(col), writeBack: true })).json.id);
    expect(done.status).toBe("failed");
    expect(done.error).toMatch(/rejected the token/);
    const snap = await t.call<{ columns: Column[] }>("GET", `/tables/${id}`);
    expect(snap.json.columns.some((c) => c.name === "HubSpot contact ID")).toBe(false);
  });

  it("pushes 500 contacts end to end in under a second", async () => {
    const csv = "Email,First name\n" + Array.from({ length: 500 }, (_, i) => `p${i}@acme.example,P${i}`).join("\n") + "\n";
    const { id, col } = await t.leads(csv);
    const started = performance.now();
    const done = await t.waitForPush(
      (await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: { [col("Email")]: "email", [col("First name")]: "firstname" }, writeBack: true })).json.id,
    );
    expect(done).toMatchObject({ status: "done", created: 500 });
    expect(performance.now() - started).toBeLessThan(1000);
  });
});

describe("deleting a table", () => {
  it("drops its saved HubSpot mapping, push history and record links", async () => {
    const t = setup();
    const { id, col } = await t.leads(PEOPLE);
    await t.waitForPush((await t.call("POST", `/tables/${id}/crm/hubspot/contacts/push`, { mapping: { [col("Email")]: "email" }, writeBack: true })).json.id);
    expect(t.store.getSetting(`crm_mapping:${id}:hubspot:contacts`)).toBeDefined();
    expect((await t.call("DELETE", `/tables/${id}`)).status).toBe(204);
    const left = (sql: string) => (t.store.db.prepare(sql).get() as { n: number }).n;
    expect(left("SELECT COUNT(*) AS n FROM settings WHERE key LIKE 'crm_%'")).toBe(0);
    expect(left("SELECT COUNT(*) AS n FROM crm_pushes")).toBe(0);
    expect(left("SELECT COUNT(*) AS n FROM crm_links")).toBe(0);
    t.store.close();
  });
});
