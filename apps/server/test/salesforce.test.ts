import type { Column, CrmPushSummary, Row } from "@dust/core";
import { describe, expect, it } from "vitest";
import { createApp } from "../src/app.ts";
import { CrmPusher } from "../src/crm.ts";
import { Store } from "../src/db.ts";
import { EventBus, Runner } from "../src/runner.ts";
import { Settings } from "../src/settings.ts";
import { createFakeSalesforce } from "./fakeSalesforce.ts";

const ORG = "https://acme.my.salesforce.com";
const ENV = { SALESFORCE_DOMAIN: "acme.my.salesforce.com", SALESFORCE_CLIENT_ID: "3MVG9test", SALESFORCE_CLIENT_SECRET: "test-secret" };

function setup(env: Record<string, string> = ENV) {
  const store = new Store(":memory:");
  const settings = new Settings(store, env);
  const bus = new EventBus();
  const sf = createFakeSalesforce();
  const fetchFn = (async (input: string | URL, init?: RequestInit) => {
    const u = String(input);
    if (u.startsWith(`${ORG}/`)) return sf.handle(new Request(u, init));
    return new Response("nope", { status: 404 });
  }) as typeof fetch;
  const runner = new Runner({ store, settings, bus, makeResearcher: () => ({ research: async () => ({ text: "", sources: [] }) }), fetch: fetchFn });
  const crm = new CrmPusher({ store, settings, bus, fetch: fetchFn, sleep: async () => {} });
  const app = createApp({ store, settings, runner, bus, crm });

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
  const table = async (csv: string) => {
    const created = await call<{ id: string }>("POST", "/tables/import?name=Leads", csv);
    const snap = await call<{ columns: Column[]; rows: Row[] }>("GET", `/tables/${created.json.id}`);
    const col = (name: string) => snap.json.columns.find((c) => c.name === name)!.id;
    return { id: created.json.id, col };
  };
  const snapshot = async (id: string) => (await call<{ columns: Column[]; rows: Row[] }>("GET", `/tables/${id}`)).json;
  const waitForPush = async (id: string): Promise<CrmPushSummary> => {
    for (let i = 0; i < 400; i++) {
      const p = await call<CrmPushSummary>("GET", `/crm/pushes/${id}`);
      if (p.json.status !== "running") return p.json;
      await new Promise((r) => setTimeout(r, 5));
    }
    throw new Error("push never finished");
  };
  return { store, sf, call, table, snapshot, waitForPush };
}

const PEOPLE = 'First name,Last name,Company,Email,Employees\nAda,Lovelace,Acme,ada@acme.example,"1,200"\nGrace,Hopper,,grace@navy.example,\nAlan,Turing,Bletchley,,\n';

describe("Salesforce connection", () => {
  it("needs all three settings, normalizes the domain, and never sends the secret to the browser", async () => {
    const t = setup({});
    const sfInfo = async () => ((await t.call("GET", "/settings")).json.crm as { id: string }[]).find((c) => c.id === "salesforce") as Record<string, unknown>;
    expect(await sfInfo()).toMatchObject({ keySource: null, domain: null, clientId: null });
    expect((await t.call("GET", "/crm/salesforce/properties/leads")).status).toBe(400);

    expect((await t.call("PUT", "/settings", { salesforce: { domain: "https://evil.example" } })).status).toBe(400);
    const saved = await t.call("PUT", "/settings", { salesforce: { domain: "https://acme.lightning.force.com", clientId: "3MVG9test" }, keys: { salesforce: "test-secret" } });
    expect(saved.status).toBe(200);
    expect(saved.text).not.toContain("test-secret");
    expect(await sfInfo()).toMatchObject({ keySource: "settings", domain: ORG, clientId: "3MVG9test" });
    expect((await t.call("GET", "/meta")).text).not.toContain("test-secret");
    t.store.close();
  });

  it("lists writable fields and says which a new Lead needs", async () => {
    const t = setup();
    const started = performance.now();
    const res = await t.call<{ properties: { name: string; requiredOnCreate?: boolean }[] }>("GET", "/crm/salesforce/properties/leads");
    expect(performance.now() - started).toBeLessThan(250); // one cold call: sign-in + describe (see core/test/timing.ts)
    expect(res.json.properties.map((p) => p.name)).toEqual(["FirstName", "LastName", "Company", "Email", "Title", "Phone", "Website", "NumberOfEmployees", "Status"]);
    expect(res.json.properties.filter((p) => p.requiredOnCreate).map((p) => p.name)).toEqual(["LastName", "Company"]);
    expect((await t.call("GET", "/crm/salesforce/properties/opportunities")).status).toBe(400);
    t.store.close();
  });

  it("explains a wrong consumer secret", async () => {
    const t = setup({ ...ENV, SALESFORCE_CLIENT_SECRET: "wrong" });
    const res = await t.call("GET", "/crm/salesforce/properties/leads");
    expect(res.status).toBe(502);
    expect(res.json.error).toMatch(/rejected the consumer key or secret/);
    t.store.close();
  });
});

describe("Salesforce push", () => {
  it("creates Leads, writes their IDs back, and updates the same Leads next time", async () => {
    const t = setup();
    const { id, col } = await t.table(PEOPLE);
    const mapping = { [col("First name")]: "FirstName", [col("Last name")]: "LastName", [col("Company")]: "Company", [col("Email")]: "Email", [col("Employees")]: "NumberOfEmployees" };
    const started = performance.now();
    const first = await t.call<CrmPushSummary>("POST", `/tables/${id}/crm/salesforce/leads/push`, { mapping, writeBack: true });
    expect(first.status).toBe(202);
    const done = await t.waitForPush(first.json.id);
    expect(performance.now() - started, "push of 3 rows").toBeLessThan(300);
    expect(done).toMatchObject({ crm: "salesforce", object: "leads", status: "done", created: 1, updated: 0, skipped: 2, failed: 0 });
    expect(done.problems.map((p) => [p.rowLabel, p.error])).toEqual([
      ["Grace Hopper", "no Company (needed to create a Lead)"],
      ["Alan Turing", "no email"],
    ]);
    const [lead] = [...t.sf.records.Lead!.values()];
    // Typed: the employee count goes over as a number.
    expect(lead).toMatchObject({ FirstName: "Ada", LastName: "Lovelace", Company: "Acme", Email: "ada@acme.example", NumberOfEmployees: 1200 });

    const snap = await t.snapshot(id);
    const idCol = snap.columns.find((c) => c.name === "Salesforce lead ID")!;
    expect(snap.rows[0]!.cells[idCol.id]?.value).toBe(lead!.Id);

    // Second push: same Lead, by its record ID; no search needed for it.
    lead!.Title = "Countess";
    const again = await t.waitForPush((await t.call<CrmPushSummary>("POST", `/tables/${id}/crm/salesforce/leads/push`, { mapping, writeBack: true })).json.id);
    expect(again).toMatchObject({ created: 0, updated: 1, skipped: 2 });
    expect(t.sf.records.Lead!.size).toBe(1);
    expect(t.sf.logins).toBe(1);
    expect((await t.call("GET", `/tables/${id}/crm/salesforce/leads`)).json).toMatchObject({ mapping, writeBack: true, lastPush: { id: again.id } });
    t.store.close();
  });

  it("refuses a mapping Salesforce couldn't use, before pushing anything", async () => {
    const t = setup();
    const { id, col } = await t.table(PEOPLE);
    const push = (mapping: Record<string, string>) => t.call("POST", `/tables/${id}/crm/salesforce/leads/push`, { mapping });
    expect((await push({ [col("Last name")]: "LastName" })).json.error).toMatch(/Map a column to Email/);
    expect((await push({ [col("Email")]: "Email", [col("Last name")]: "LastName" })).json.error).toMatch(/Company \(Company\).*create new leads/);
    expect((await push({ [col("Email")]: "Email", [col("Last name")]: "LastName", [col("Company")]: "Rating__c" })).json.error).toMatch(/no writable leads field "Rating__c"/);
    expect(t.sf.records.Lead!.size).toBe(0);
    t.store.close();
  });

  it("updates an Account that already has the website, and creates the others", async () => {
    const t = setup();
    t.sf.records.Account!.set("001000000000999AAA", { Id: "001000000000999AAA", Name: "Acme Corp", Website: "https://www.acme.example" });
    const { id, col } = await t.table("Company,Site,Industry\nAcme,acme.example,Rockets\nHooli,https://hooli.example/about,Tech\n");
    const done = await t.waitForPush(
      (await t.call<CrmPushSummary>("POST", `/tables/${id}/crm/salesforce/accounts/push`, { mapping: { [col("Company")]: "Name", [col("Site")]: "Website", [col("Industry")]: "Industry" } })).json.id,
    );
    expect(done).toMatchObject({ created: 1, updated: 1 });
    expect(t.sf.records.Account!.get("001000000000999AAA")).toMatchObject({ Name: "Acme", Industry: "Rockets" });
    t.store.close();
  });

  it("pushes 500 Leads in under a second", async () => {
    const t = setup();
    const csv = ["Last name,Company,Email", ...Array.from({ length: 500 }, (_, i) => `L${i},Acme,l${i}@acme.example`)].join("\n");
    const { id, col } = await t.table(csv);
    const started = performance.now();
    const done = await t.waitForPush(
      (await t.call<CrmPushSummary>("POST", `/tables/${id}/crm/salesforce/leads/push`, { mapping: { [col("Last name")]: "LastName", [col("Company")]: "Company", [col("Email")]: "Email" } })).json.id,
    );
    expect(done.created).toBe(500);
    expect(performance.now() - started).toBeLessThan(1000);
    t.store.close();
  });
});
