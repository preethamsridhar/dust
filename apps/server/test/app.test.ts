import type { Column, Row, TableEvent } from "@dust/core";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import type { ResearchRequest, Researcher } from "../src/ai.ts";
import { createApp } from "../src/app.ts";
import { Store } from "../src/db.ts";
import { EventBus, Runner } from "../src/runner.ts";
import { Scheduler } from "../src/scheduler.ts";
import { SignalHub } from "../src/signals.ts";
import { SIGNAL_PRESETS } from "@dust/core";
import { Settings } from "../src/settings.ts";

interface Snapshot {
  columns: Column[];
  rows: Row[];
}

function setup(opts: { token?: string; env?: Record<string, string> } = {}) {
  const store = new Store(":memory:");
  const settings = new Settings(store, opts.env ?? {});
  const bus = new EventBus();
  const hunterCalls: string[] = [];
  const webhooks: { text: string; signal: Record<string, unknown> }[] = [];
  /** What the fake company API answers; tests change it to simulate the world changing. */
  const world = { employees: 42, down: false };
  const clock = { now: Date.parse("2026-12-29T09:00:00.000Z") };
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    if (u.startsWith("https://api.hunter.io/v2/email-finder")) {
      hunterCalls.push(u);
      const q = new URL(u).searchParams;
      const email = q.get("first_name") === "Nobody" ? null : `${q.get("first_name")!.toLowerCase()}@${q.get("domain")}`;
      return Response.json({ data: { email, score: 91, verification: { status: "valid" } } });
    }
    if (u.startsWith("https://api.example.com/company")) {
      const q = new URL(u).searchParams;
      if (world.down) return new Response("maintenance", { status: 503 });
      if (q.get("domain") === "acme.io") return Response.json({ company: { name: "Acme Rockets", employees: world.employees }, auth: (init as RequestInit | undefined)?.headers ? new Headers((init as RequestInit).headers).get("x-api-key") : null });
      return Response.json({ error: "unknown company" }, { status: 404 });
    }
    if (u.startsWith("https://hooks.example.com/")) {
      webhooks.push(JSON.parse(String(init?.body)) as { text: string; signal: Record<string, unknown> });
      return new Response("ok");
    }
    if (u.startsWith("https://hooks-down.example.com/")) return new Response("boom", { status: 500 });
    if (u === "https://acme.io/") {
      return new Response('<title>Acme | Rockets</title><meta name="description" content="Rockets.">', {
        headers: { "content-type": "text/html" },
      });
    }
    return new Response("nope", { status: 404 });
  });
  const prompts: ResearchRequest[] = [];
  const researcher: Researcher = {
    async research(req) {
      prompts.push(req);
      return { text: req.prompt.includes("Beta") ? "Not found" : "Series B, 2025", sources: ["https://news.example/acme"] };
    },
  };
  // eslint-disable-next-line prefer-const
  let signals: SignalHub;
  const runner = new Runner({
    store,
    settings,
    bus,
    onSignal: (sig) => signals.record(sig),
    makeResearcher: () => researcher,
    fetch: fetchFn as unknown as typeof fetch,
    resolveMx: async (d) => (d === "acme.io" ? [{ exchange: "mx.acme.io", priority: 1 }] : []),
    resolveHost: async () => ["93.184.215.14"],
  });
  signals = new SignalHub({ store, bus, settings, fetch: fetchFn as unknown as typeof fetch, resolveHost: async (h) => (h.endsWith(".internal.example") ? ["10.0.0.5"] : ["93.184.215.14"]) });
  const scheduler = new Scheduler({ store, runner, now: () => clock.now });
  const app = createApp({ store, settings, runner, bus, scheduler, token: opts.token });

  const call = async <T = unknown>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}) => {
    const init: RequestInit = { method, headers: { ...headers } };
    if (body !== undefined) {
      init.body = typeof body === "string" ? body : JSON.stringify(body);
      (init.headers as Record<string, string>)["content-type"] = typeof body === "string" ? "text/csv" : "application/json";
    }
    const res = await app.request(`/api${path}`, init);
    const text = await res.text();
    let json: T | undefined;
    try {
      json = text ? (JSON.parse(text) as T) : undefined;
    } catch {
      json = undefined;
    }
    return { status: res.status, json: json as T, text };
  };

  return { store, settings, bus, runner, scheduler, signals, app, call, hunterCalls, prompts, world, clock, fetchFn, webhooks };
}

const CSV = "First name,Last name,Website\nAda,Lovelace,https://www.acme.io\nNobody,Here,acme.io\nGrace,,beta.dev\n";

async function importTable(t: ReturnType<typeof setup>) {
  const created = await t.call<{ id: string; rowCount: number }>("POST", "/tables/import?name=Leads", CSV);
  expect(created.status).toBe(201);
  const snap = await t.call<Snapshot>("GET", `/tables/${created.json.id}`);
  const col = (name: string) => snap.json.columns.find((c) => c.name === name)!.id;
  return { id: created.json.id, snap: snap.json, col };
}

describe("tables and CSV", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup()));
  afterEach(() => t.store.close());

  it("imports a CSV into text columns and exports it back", async () => {
    const { id, snap } = await importTable(t);
    expect(snap.columns.map((c) => c.name)).toEqual(["First name", "Last name", "Website"]);
    expect(snap.rows).toHaveLength(3);
    const out = await t.call("GET", `/tables/${id}/export.csv`);
    expect(out.text.split("\r\n")[0]).toBe("First name,Last name,Website");
    expect(out.text).toContain("Ada,Lovelace,https://www.acme.io");
  });

  it("rejects a duplicate column name and bad configs", async () => {
    const { id, col } = await importTable(t);
    expect((await t.call("POST", `/tables/${id}/columns`, { name: "website", config: { type: "text" } })).status).toBe(409);
    const bad = await t.call<{ error: string }>("POST", `/tables/${id}/columns`, {
      name: "Email",
      config: { type: "enrich", recipe: "work_email", output: "email", inputs: { first_name: col("First name") } },
    });
    expect(bad.status).toBe(400);
    expect(bad.json.error).toMatch(/Last name: pick a column/);
  });

  it("computes formula columns and keeps them in step with edits", async () => {
    const { id, col } = await importTable(t);
    const res = await t.call<Column>("POST", `/tables/${id}/columns`, {
      name: "Domain",
      config: { type: "formula", op: "domain", source: col("Website") },
    });
    expect(res.status).toBe(201);
    let snap = (await t.call<Snapshot>("GET", `/tables/${id}`)).json;
    expect(snap.rows.map((r) => r.cells[res.json.id]?.value)).toEqual(["acme.io", "acme.io", "beta.dev"]);

    const rowId = snap.rows[0]!.id;
    await t.call("PATCH", `/tables/${id}/rows/${rowId}`, { columnId: col("Website"), value: "http://example.org/x" });
    snap = (await t.call<Snapshot>("GET", `/tables/${id}`)).json;
    expect(snap.rows[0]!.cells[res.json.id]?.value).toBe("example.org");
  });

  it("tells open browsers to reload when columns, rows or the name change", async () => {
    const { id, col } = await importTable(t);
    const reasons: string[] = [];
    t.bus.subscribe(id, (e) => e.type === "reload" && reasons.push(e.reason));
    const c = await t.call<Column>("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    await t.call("PATCH", `/tables/${id}/columns/${c.json.id}`, { name: "Company domain" });
    const rows = await t.call<Row[]>("POST", `/tables/${id}/rows`, { count: 2 });
    await t.call("DELETE", `/tables/${id}/rows`, { ids: rows.json.map((r) => r.id) });
    await t.call("DELETE", `/tables/${id}/columns/${c.json.id}`);
    await t.call("PATCH", `/tables/${id}`, { name: "Renamed" });
    expect(reasons).toEqual(["column added", "column changed", "rows added", "rows deleted", "column deleted", "table renamed"]);
  });

  it("won't delete a column another column depends on", async () => {
    const { id, col } = await importTable(t);
    await t.call("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    const res = await t.call<{ error: string }>("DELETE", `/tables/${id}/columns/${col("Website")}`);
    expect(res.status).toBe(409);
    expect(res.json.error).toContain("Domain");
  });
});

describe("enrichment runs", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup({ env: { HUNTER_API_KEY: "test-key" } })));
  afterEach(() => t.store.close());

  async function emailColumn() {
    const imported = await importTable(t);
    const { id, col } = imported;
    const domain = await t.call<Column>("POST", `/tables/${id}/columns`, {
      name: "Domain",
      config: { type: "formula", op: "domain", source: col("Website") },
    });
    const email = await t.call<Column>("POST", `/tables/${id}/columns`, {
      name: "Email",
      config: {
        type: "enrich",
        recipe: "work_email",
        output: "email",
        inputs: { first_name: col("First name"), last_name: col("Last name"), domain: domain.json.id },
        providers: ["hunter", "pattern"],
      },
    });
    expect(email.status).toBe(201);
    return { id, emailId: email.json.id };
  }

  it("runs the waterfall per row, streams events and records where each value came from", async () => {
    const { id, emailId } = await emailColumn();
    const events: TableEvent[] = [];
    t.bus.subscribe(id, (e) => events.push(e));

    const started = performance.now();
    const run = await t.call<{ queued: number }>("POST", `/tables/${id}/columns/${emailId}/run`, {});
    expect(run.status).toBe(202);
    expect(run.json.queued).toBe(3);
    await t.runner.wait(emailId);
    // Three rows against in-process fakes should finish well under a second.
    expect(performance.now() - started).toBeLessThan(1000);

    const rows = (await t.call<Snapshot>("GET", `/tables/${id}`)).json.rows;
    const [ada, nobody, grace] = rows.map((r) => r.cells[emailId]!);
    expect(ada).toMatchObject({ value: "ada@acme.io", status: "done", meta: { provider: "hunter", credits: 1 } });
    // Hunter missed; the pattern guess is below min confidence, so it's kept but flagged.
    expect(nobody).toMatchObject({ value: "nobody.here@acme.io", status: "done", meta: { provider: "pattern", lowConfidence: true } });
    // No last name: nothing is called and the cell says why.
    expect(grace).toMatchObject({ value: null, status: "empty", meta: { error: "missing input: Last name" } });
    expect(t.hunterCalls).toHaveLength(2);
    expect(t.hunterCalls.every((u) => !u.includes("test-key"))).toBe(true);

    const statuses = events.filter((e) => e.type === "cell").map((e) => (e.type === "cell" ? e.cell.status : ""));
    expect(statuses).toContain("queued");
    expect(statuses).toContain("running");
    expect(events.at(-1)).toMatchObject({ type: "run", running: false, done: 3, total: 3 });
  });

  it("does not spend credits again on a re-run thanks to the cache", async () => {
    const { id, emailId } = await emailColumn();
    await t.call("POST", `/tables/${id}/columns/${emailId}/run`, {});
    await t.runner.wait(emailId);
    await t.call("POST", `/tables/${id}/columns/${emailId}/run`, { mode: "all" });
    await t.runner.wait(emailId);
    expect(t.hunterCalls).toHaveLength(2);
    const rows = (await t.call<Snapshot>("GET", `/tables/${id}`)).json.rows;
    expect(rows[0]!.cells[emailId]!.meta).toMatchObject({ credits: 0 });
  });

  it("only re-runs empty cells by default and refuses a second concurrent run", async () => {
    const { id, emailId } = await emailColumn();
    await t.call("POST", `/tables/${id}/columns/${emailId}/run`, {});
    const second = await t.call("POST", `/tables/${id}/columns/${emailId}/run`, {});
    expect(second.status).toBe(409);
    await t.runner.wait(emailId);
    const again = await t.call<{ queued: number }>("POST", `/tables/${id}/columns/${emailId}/run`, {});
    expect(again.json.queued).toBe(0);
  });

  it("enriches a company from its website for free", async () => {
    const { id, col } = await importTable(t);
    const name = await t.call<Column>("POST", `/tables/${id}/columns`, {
      name: "Company",
      config: { type: "enrich", recipe: "company_profile", output: "name", inputs: { domain: col("Website") } },
    });
    expect(name.json.config).toMatchObject({ providers: ["website", "apollo", "pdl"] });
    await t.call("POST", `/tables/${id}/columns/${name.json.id}/run`, { rowIds: [] });
    // rowIds: [] means "no rows"; run everything instead
    await t.call("POST", `/tables/${id}/columns/${name.json.id}/run`, {});
    await t.runner.wait(name.json.id);
    const rows = (await t.call<Snapshot>("GET", `/tables/${id}`)).json.rows;
    expect(rows[0]!.cells[name.json.id]).toMatchObject({ value: "Acme", meta: { provider: "website", credits: 0 } });
  });
});

describe("AI research column", () => {
  it("fills the prompt from the row and treats 'Not found' as empty", async () => {
    const t = setup();
    const { id } = await importTable(t);
    const ai = await t.call<Column>("POST", `/tables/${id}/columns`, {
      name: "Funding",
      config: { type: "ai", prompt: "Latest funding round for {{website}} ({{first name}})", webSearch: true, effort: "low" },
    });
    await t.call("POST", `/tables/${id}/columns/${ai.json.id}/run`, {});
    await t.runner.wait(ai.json.id);
    expect(t.prompts[0]).toMatchObject({
      prompt: "Latest funding round for https://www.acme.io (Ada)",
      webSearch: true,
      effort: "low",
      model: "claude-opus-5-5",
    });
    const rows = (await t.call<Snapshot>("GET", `/tables/${id}`)).json.rows;
    expect(rows[0]!.cells[ai.json.id]).toMatchObject({ value: "Series B, 2025", meta: { sources: ["https://news.example/acme"] } });
    t.store.close();
  });
});

describe("AI column without credentials", () => {
  it("marks every queued cell as an error instead of leaving them stuck", async () => {
    const t = setup();
    // Same wiring as setup(), but the AI client can't be created (no API key anywhere).
    const runner = new Runner({
      store: t.store,
      settings: t.settings,
      bus: t.bus,
      makeResearcher: () => {
        throw new Error("Could not resolve authentication method");
      },
    });
    const app = createApp({ store: t.store, settings: t.settings, runner, bus: t.bus });
    const { id } = await importTable(t);
    const col = await t.call<Column>("POST", `/tables/${id}/columns`, { name: "Notes", config: { type: "ai", prompt: "About {{Website}}", webSearch: false } });
    const res = await app.request(`/api/tables/${id}/columns/${col.json.id}/run`, { method: "POST", body: "{}" });
    expect(res.status).toBe(202);
    await runner.wait(col.json.id);
    const rows = (await t.call<Snapshot>("GET", `/tables/${id}`)).json.rows;
    for (const r of rows) {
      expect(r.cells[col.json.id]).toMatchObject({ status: "error", meta: { error: expect.stringMatching(/Anthropic API key/) } });
    }
    expect(runner.status(col.json.id).running).toBe(false);
    t.store.close();
  });
});

describe("settings and auth", () => {
  it("never returns key values, and keys saved in Settings win over env", async () => {
    const t = setup({ env: { APOLLO_API_KEY: "env-apollo" } });
    const put = await t.call<{ providers: { id: string; keySource: string | null }[] }>("PUT", "/settings", {
      keys: { hunter: "saved-hunter" },
    });
    expect(put.text).not.toContain("saved-hunter");
    expect(put.text).not.toContain("env-apollo");
    const src = Object.fromEntries(put.json.providers.map((p) => [p.id, p.keySource]));
    expect(src).toMatchObject({ hunter: "settings", apollo: "env", pdl: null, website: "free" });
    expect(t.settings.providerKeys()).toMatchObject({ hunter: "saved-hunter", apollo: "env-apollo" });
    expect((await t.call("PUT", "/settings", { keys: { evil: "x" } })).status).toBe(400);
    t.store.close();
  });

  it("requires the bearer token when one is set", async () => {
    const t = setup({ token: "s3cret" });
    expect((await t.call("GET", "/tables")).status).toBe(401);
    expect((await t.call("GET", "/tables", undefined, { authorization: "Bearer wrong" })).status).toBe(401);
    expect((await t.call("GET", "/tables", undefined, { authorization: "Bearer s3cret" })).status).toBe(200);
    t.store.close();
  });
});

describe("auto-run on new and changed rows", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup({ env: { HUNTER_API_KEY: "test-key" } })));
  afterEach(() => t.store.close());

  /** Leads table + Domain formula + a Hunter email column (auto-run on unless told otherwise). */
  async function emailTable(autoRun = true) {
    const base = await importTable(t);
    const domain = await t.call<Column>("POST", `/tables/${base.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: base.col("Website") } });
    const email = await t.call<Column>("POST", `/tables/${base.id}/columns`, {
      name: "Email",
      config: {
        type: "enrich",
        recipe: "work_email",
        output: "email",
        inputs: { first_name: base.col("First name"), last_name: base.col("Last name"), domain: domain.json.id },
        providers: ["hunter"],
        autoRun,
      },
    });
    expect(email.status).toBe(201);
    expect((email.json.config as { autoRun?: boolean }).autoRun).toBe(autoRun);
    const cellOf = async (rowId: string) => (await t.call<Row>("GET", `/tables/${base.id}`)).json && t.store.getRow(rowId)!.cells[email.json.id];
    return { ...base, domainId: domain.json.id, emailId: email.json.id, cellOf };
  }

  it("enriches a row added through the API without anyone pressing run", async () => {
    const tb = await emailTable();
    const started = performance.now();
    const added = await t.call<Row[]>("POST", `/tables/${tb.id}/rows`, {
      values: { [tb.col("First name")]: "Alan", [tb.col("Last name")]: "Turing", [tb.col("Website")]: "acme.io" },
    });
    expect(added.status).toBe(201);
    await t.runner.wait(tb.emailId);
    expect(await tb.cellOf(added.json[0]!.id)).toMatchObject({ value: "alan@acme.io", status: "done" });
    expect(performance.now() - started, "new row -> enriched cell").toBeLessThan(500);
  });

  it("leaves new rows alone when the column isn't set to auto-run", async () => {
    const tb = await emailTable(false);
    const added = await t.call<Row[]>("POST", `/tables/${tb.id}/rows`, {
      values: { [tb.col("First name")]: "Alan", [tb.col("Last name")]: "Turing", [tb.col("Website")]: "acme.io" },
    });
    await t.runner.wait(tb.emailId);
    expect(t.hunterCalls).toHaveLength(0);
    expect((await tb.cellOf(added.json[0]!.id))?.status ?? "idle").toBe("idle");
  });

  it("doesn't queue blank rows (no 'missing input' noise, no spend)", async () => {
    const tb = await emailTable();
    const added = await t.call<Row[]>("POST", `/tables/${tb.id}/rows`, { count: 3 });
    await t.runner.wait(tb.emailId);
    expect(t.hunterCalls).toHaveLength(0);
    for (const r of added.json) expect((await tb.cellOf(r.id))?.status ?? "idle").toBe("idle");
  });

  it("fills a blank row once its inputs are typed in, then re-runs when an input changes", async () => {
    const tb = await emailTable();
    const [row] = (await t.call<Row[]>("POST", `/tables/${tb.id}/rows`, { count: 1 })).json;
    const edit = (name: string, value: string) => t.call("PATCH", `/tables/${tb.id}/rows/${row!.id}`, { columnId: tb.col(name), value });
    await edit("First name", "Alan");
    await edit("Last name", "Turing");
    expect(t.hunterCalls).toHaveLength(0); // still no domain
    await edit("Website", "https://www.acme.io/about");
    await t.runner.wait(tb.emailId);
    expect(await tb.cellOf(row!.id)).toMatchObject({ value: "alan@acme.io" });

    // Changing the website changes the Domain formula, which re-runs the email.
    await edit("Website", "globex.io");
    await t.runner.wait(tb.emailId);
    expect(await tb.cellOf(row!.id)).toMatchObject({ value: "alan@globex.io" });
    expect(t.hunterCalls).toHaveLength(2);

    // An edit that doesn't touch the inputs doesn't spend anything.
    const notes = await t.call<Column>("POST", `/tables/${tb.id}/columns`, { name: "Notes", config: { type: "text" } });
    await t.call("PATCH", `/tables/${tb.id}/rows/${row!.id}`, { columnId: notes.json.id, value: "met at a conference" });
    await t.runner.wait(tb.emailId);
    expect(t.hunterCalls).toHaveLength(2);
  });

  it("never overwrites a value someone typed in by hand", async () => {
    const tb = await emailTable();
    const [row] = (await t.call<Row[]>("POST", `/tables/${tb.id}/rows`, {
      values: { [tb.col("First name")]: "Alan", [tb.col("Last name")]: "Turing", [tb.col("Website")]: "acme.io" },
    })).json;
    await t.runner.wait(tb.emailId);
    await t.call("PATCH", `/tables/${tb.id}/rows/${row!.id}`, { columnId: tb.emailId, value: "alan.t@acme.io" });
    await t.call("PATCH", `/tables/${tb.id}/rows/${row!.id}`, { columnId: tb.col("Website"), value: "globex.io" });
    await t.runner.wait(tb.emailId);
    expect(await tb.cellOf(row!.id)).toMatchObject({ value: "alan.t@acme.io" });
    expect(t.hunterCalls).toHaveLength(1);
  });

  it("chains: an auto-run AI column runs once the email it reads is found", async () => {
    const tb = await emailTable();
    const ai = await t.call<Column>("POST", `/tables/${tb.id}/columns`, {
      name: "Research",
      config: { type: "ai", prompt: "Who is {{Email}}?", webSearch: false, autoRun: true },
    });
    await t.call("POST", `/tables/${tb.id}/rows`, {
      values: { [tb.col("First name")]: "Alan", [tb.col("Last name")]: "Turing", [tb.col("Website")]: "acme.io" },
    });
    await t.runner.wait(tb.emailId);
    await t.runner.wait(ai.json.id);
    expect(t.prompts.map((p) => p.prompt)).toEqual(["Who is alan@acme.io?"]);
  });

  it("queues rows that arrive while the column is already running", async () => {
    const tb = await emailTable();
    const add = (first: string) =>
      t.call<Row[]>("POST", `/tables/${tb.id}/rows`, { values: { [tb.col("First name")]: first, [tb.col("Last name")]: "X", [tb.col("Website")]: "acme.io" } });
    const [a, b, c] = await Promise.all([add("Ann"), add("Bob"), add("Cat")]);
    for (let i = 0; i < 5 && t.runner.status(tb.emailId).running; i++) await t.runner.wait(tb.emailId);
    for (const [res, name] of [[a, "ann"], [b, "bob"], [c, "cat"]] as const) {
      expect(await tb.cellOf(res.json[0]!.id)).toMatchObject({ value: `${name}@acme.io`, status: "done" });
    }
  });
});

describe("adding rows from scripts and webhooks", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup()));
  afterEach(() => t.store.close());

  it("accepts values keyed by column name (any case) as well as column id", async () => {
    const { id, col } = await importTable(t);
    const res = await t.call<Row[]>("POST", `/tables/${id}/rows`, { values: { "first name": "Alan", [col("Last name")]: "Turing", WEBSITE: "acme.io" } });
    expect(res.status).toBe(201);
    expect(res.json[0]!.cells[col("First name")]?.value).toBe("Alan");
    expect(res.json[0]!.cells[col("Last name")]?.value).toBe("Turing");
    expect(res.json[0]!.cells[col("Website")]?.value).toBe("acme.io");
  });

  it("rejects unknown columns and computed columns instead of silently dropping data", async () => {
    const { id, col } = await importTable(t);
    const bad = await t.call<{ error: string }>("POST", `/tables/${id}/rows`, { values: { Phone: "555" } });
    expect(bad.status).toBe(400);
    expect(bad.json.error).toMatch(/unknown column: Phone/);
    const f = await t.call<Column>("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    const computed = await t.call<{ error: string }>("POST", `/tables/${id}/rows`, { values: { [f.json.id]: "x.io" } });
    expect(computed.status).toBe(400);
    expect(computed.json.error).toMatch(/Domain is a formula/);
  });
});

describe("HTTP request columns", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup({ env: { DUST_SECRET_EXAMPLE_KEY: "k-123" } })));
  afterEach(() => t.store.close());

  const httpCol = (id: string, extra: Record<string, unknown> = {}) =>
    t.call<Column>("POST", `/tables/${id}/columns`, {
      name: "Employees",
      config: {
        type: "http",
        method: "GET",
        url: "https://api.example.com/company?domain={{Domain}}",
        headers: [{ name: "X-Api-Key", value: "{{secret:EXAMPLE_KEY}}" }],
        extract: "company.employees",
        ...extra,
      },
    });

  it("calls the API once per row, extracts the field, and explains each cell", async () => {
    const { id, col } = await importTable(t);
    await t.call("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    const c = await httpCol(id);
    expect(c.status).toBe(201);
    expect(c.json.type).toBe("http");
    const started = performance.now();
    expect((await t.call("POST", `/tables/${id}/columns/${c.json.id}/run`, {})).status).toBe(202);
    await t.runner.wait(c.json.id);
    expect(performance.now() - started, "3 rows through a local API").toBeLessThan(500);

    const rows = (await t.call<Snapshot>("GET", `/tables/${id}`)).json.rows;
    expect(rows[0]!.cells[c.json.id]).toMatchObject({ value: "42", status: "done", meta: { provider: "http", sources: ["https://api.example.com/company?domain=acme.io"] } });
    expect(rows[2]!.cells[c.json.id]).toMatchObject({ status: "error", meta: { error: expect.stringMatching(/HTTP 404.*unknown company/) } });
  });

  it("sends secrets from the server environment, and never stores or returns them", async () => {
    const { id, col } = await importTable(t);
    await t.call("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    const c = await httpCol(id, { extract: "auth" });
    await t.call("POST", `/tables/${id}/columns/${c.json.id}/run`, {});
    await t.runner.wait(c.json.id);
    const snapText = (await t.call("GET", `/tables/${id}`)).text;
    // The fake API echoes the key back as the value, proving it was sent...
    expect(t.store.listRows(id)[0]!.cells[c.json.id]?.value).toBe("k-123");
    // ...but the column config only ever holds the reference.
    expect(JSON.stringify(t.store.getColumn(c.json.id)!.config)).not.toContain("k-123");
    const snap = JSON.parse(snapText) as Snapshot;
    expect(JSON.stringify(snap.columns)).not.toContain("k-123");
    expect(JSON.stringify(snap.rows.map((r) => r.cells[c.json.id]?.meta?.sources))).not.toContain("k-123");
    expect((await t.call("GET", "/meta")).text).not.toContain("k-123");
    expect((await t.call<{ secrets: string[] }>("GET", "/meta")).json.secrets).toEqual(["EXAMPLE_KEY"]);
  });

  it("rejects unsafe or broken configs with readable errors", async () => {
    const { id } = await importTable(t);
    const bad = async (extra: Record<string, unknown>) => (await httpCol(id, extra)).json as unknown as { error: string };
    expect((await bad({ url: "ftp://x.example/{{Website}}" })).error).toContain("http:// or https://");
    expect((await bad({ url: "{{Website}}" })).error).toContain("http:// or https://");
    expect((await bad({ method: "TRACE" })).error).toMatch(/method/);
    expect((await bad({ headers: [{ name: "Bad Header", value: "x" }] })).error).toMatch(/header name/);
    expect((await bad({ extract: "a..b" })).error).toMatch(/extract path/);
    expect((await bad({ url: "https://api.example.com/{{Nope}}" })).error).toMatch(/no column named "Nope"/);
  });

  it("auto-runs on new rows like any other enrichment column", async () => {
    const { id, col } = await importTable(t);
    await t.call("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    const c = await httpCol(id, { autoRun: true });
    const [row] = (await t.call<Row[]>("POST", `/tables/${id}/rows`, { values: { Website: "https://acme.io" } })).json;
    await t.runner.wait(c.json.id);
    expect(t.store.getRow(row!.id)!.cells[c.json.id]).toMatchObject({ value: "42" });
  });
});

describe("trying an HTTP column before saving it", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup({ env: { DUST_SECRET_EXAMPLE_KEY: "k-123" } })));
  afterEach(() => t.store.close());

  it("runs the request on the first row that has the inputs and shows the raw answer", async () => {
    const { id, col } = await importTable(t);
    await t.call("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    const res = await t.call<{ value: string | null; raw: string; url: string; rowLabel: string }>("POST", `/tables/${id}/http-preview`, {
      config: { type: "http", method: "GET", url: "https://api.example.com/company?domain={{Domain}}", headers: [], extract: "company.name" },
    });
    expect(res.status).toBe(200);
    expect(res.json).toMatchObject({ value: "Acme Rockets", url: "https://api.example.com/company?domain=acme.io", rowLabel: "Row 1" });
    expect(JSON.parse(res.json.raw)).toMatchObject({ company: { employees: 42 } });
    expect(t.store.listColumns(id)).toHaveLength(4); // nothing was saved
  });

  it("explains errors instead of failing the request", async () => {
    const { id } = await importTable(t);
    const res = await t.call<{ error: string }>("POST", `/tables/${id}/http-preview`, {
      config: { type: "http", method: "GET", url: "http://127.0.0.1:8787/api/settings", headers: [] },
    });
    expect(res.status).toBe(200);
    expect(res.json.error).toMatch(/private or local/);
    const invalid = await t.call<{ error: string }>("POST", `/tables/${id}/http-preview`, { config: { type: "http", method: "GET", url: "nope" } });
    expect(invalid.status).toBe(400);
  });
});

describe("scheduled re-runs", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup({ env: { HUNTER_API_KEY: "test-key" } })));
  afterEach(() => t.store.close());
  const HOUR = 60 * 60 * 1000;
  const companyCalls = () => t.fetchFn.mock.calls.filter(([u]) => String(u).startsWith("https://api.example.com/company")).length;

  /** Leads table, Domain formula and a daily "Employees" HTTP column, already run once. */
  async function refreshTable(refresh: string | undefined = "daily") {
    const base = await importTable(t);
    const domain = await t.call<Column>("POST", `/tables/${base.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: base.col("Website") } });
    const c = await t.call<Column>("POST", `/tables/${base.id}/columns`, {
      name: "Employees",
      config: { type: "http", method: "GET", url: "https://api.example.com/company?domain={{Domain}}", headers: [], extract: "company.employees", refresh },
    });
    expect(c.status).toBe(201);
    await t.call("POST", `/tables/${base.id}/columns/${c.json.id}/run`, {});
    await t.runner.wait(c.json.id);
    const rows = t.store.listRows(base.id);
    const cell = (i: number) => t.store.getRow(rows[i]!.id)!.cells[c.json.id];
    return { ...base, colId: c.json.id, domainId: domain.json.id, rows, cell };
  }

  async function tick() {
    const started = performance.now();
    const ran = t.scheduler.tick();
    for (const id of ran) await t.runner.wait(id);
    return { ran, ms: performance.now() - started };
  }

  it("saves the schedule and reports when the next run is", async () => {
    const tb = await refreshTable();
    expect((t.store.getColumn(tb.colId)!.config as { refresh?: string }).refresh).toBe("daily");
    const snap = await t.call<{ refresh: Record<string, { every: string; nextAt: string }> }>("GET", `/tables/${tb.id}`);
    expect(snap.json.refresh[tb.colId]).toEqual({ every: "daily", lastAt: "2026-12-29T09:00:00.000Z", nextAt: "2026-12-30T09:00:00.000Z" });
  });

  it("re-runs nothing before it's due", async () => {
    const tb = await refreshTable();
    const before = companyCalls();
    t.clock.now += 23 * HOUR;
    expect((await tick()).ran).toEqual([]);
    expect(companyCalls()).toBe(before);
    expect(tb.cell(0)!.meta?.checkedAt).toBeUndefined();
  });

  it("re-runs the column when due and records what changed", async () => {
    const tb = await refreshTable();
    expect(tb.cell(0)).toMatchObject({ value: "42" });
    t.world.employees = 58;
    t.clock.now += 24 * HOUR;
    const { ran, ms } = await tick();
    expect(ran).toEqual([tb.colId]);
    expect(ms, "due check + 3-row re-run").toBeLessThan(500);
    expect(tb.cell(0)).toMatchObject({ value: "58", status: "done", meta: { previous: "42", changedAt: expect.any(String), checkedAt: expect.any(String) } });
    // Next run is a full interval after this one, not a catch-up loop.
    expect((await tick()).ran).toEqual([]);
    t.clock.now += 24 * HOUR;
    t.world.employees = 58;
    await tick();
    // Same value again: the last change is kept, so filters on "changed" still find it.
    expect(tb.cell(0)!.meta).toMatchObject({ previous: "42" });
  });

  it("keeps good values when the API is down during a re-run", async () => {
    const tb = await refreshTable();
    t.world.down = true;
    t.clock.now += 24 * HOUR;
    await tick();
    expect(tb.cell(0)).toMatchObject({ value: "42", status: "done", meta: { refreshError: expect.stringMatching(/HTTP 503/) } });
  });

  it("never re-runs a value typed in by hand, or a row missing its inputs", async () => {
    const tb = await refreshTable();
    await t.call("PATCH", `/tables/${tb.id}/rows/${tb.rows[0]!.id}`, { columnId: tb.colId, value: "1000" });
    await t.call("PATCH", `/tables/${tb.id}/rows/${tb.rows[1]!.id}`, { columnId: tb.col("Website"), value: "" });
    const before = companyCalls();
    t.clock.now += 24 * HOUR;
    await tick();
    expect(tb.cell(0)).toMatchObject({ value: "1000" });
    expect(companyCalls() - before).toBe(1); // only row 3 (beta.dev)
  });

  it("asks paid providers again instead of answering from the 30-day cache", async () => {
    const base = await importTable(t);
    const domain = await t.call<Column>("POST", `/tables/${base.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: base.col("Website") } });
    const email = await t.call<Column>("POST", `/tables/${base.id}/columns`, {
      name: "Email",
      config: { type: "enrich", recipe: "work_email", output: "email", inputs: { first_name: base.col("First name"), last_name: base.col("Last name"), domain: domain.json.id }, providers: ["hunter"], refresh: "weekly" },
    });
    await t.call("POST", `/tables/${base.id}/columns/${email.json.id}/run`, {});
    await t.runner.wait(email.json.id);
    const first = t.hunterCalls.length;
    expect(first).toBeGreaterThan(0);
    t.clock.now += 7 * 24 * HOUR;
    await tick();
    expect(t.hunterCalls.length).toBe(first * 2);
  });

  it("feeds changes on to formulas that read the column", async () => {
    const tb = await refreshTable();
    const label = await t.call<Column>("POST", `/tables/${tb.id}/columns`, { name: "Label", config: { type: "formula", op: "template", template: "{{Employees}} people" } });
    t.world.employees = 99;
    t.clock.now += 24 * HOUR;
    await tick();
    expect(t.store.getRow(tb.rows[0]!.id)!.cells[label.json.id]?.value).toBe("99 people");
  });

  it("starts counting from when the schedule is turned on, and stops when it's turned off", async () => {
    const tb = await refreshTable(undefined);
    t.clock.now += 30 * 24 * HOUR;
    const cfg = t.store.getColumn(tb.colId)!.config;
    await t.call("PATCH", `/tables/${tb.id}/columns/${tb.colId}`, { config: { ...cfg, refresh: "hourly" } });
    expect((await tick()).ran).toEqual([]); // not immediately: it was just turned on
    t.clock.now += HOUR;
    expect((await tick()).ran).toEqual([tb.colId]);
    await t.call("PATCH", `/tables/${tb.id}/columns/${tb.colId}`, { config: { ...cfg, refresh: undefined } });
    t.clock.now += 10 * HOUR;
    expect((await tick()).ran).toEqual([]);
  });

  it("catches up once after downtime, from what's saved in the database", async () => {
    const tb = await refreshTable();
    t.clock.now += 5 * 24 * HOUR; // the server was off for days
    const fresh = new Scheduler({ store: t.store, runner: t.runner, now: () => t.clock.now });
    const ran = fresh.tick();
    expect(ran).toEqual([tb.colId]);
    await t.runner.wait(tb.colId);
    expect(fresh.tick()).toEqual([]);
  });

  it("rejects an unknown schedule", async () => {
    const { id } = await importTable(t);
    const bad = await t.call<{ error: string }>("POST", `/tables/${id}/columns`, {
      name: "X",
      config: { type: "ai", prompt: "hi {{Website}}", webSearch: false, refresh: "every minute" },
    });
    expect(bad.status).toBe(400);
    expect(bad.json.error).toMatch(/refresh/);
  });

  it("checks 300 scheduled columns that aren't due in under 30 ms", async () => {
    const { id } = await importTable(t);
    for (let i = 0; i < 300; i++) t.store.addColumn(id, `AI ${i}`, { type: "ai", prompt: "{{Website}}", webSearch: false, refresh: "daily" });
    t.scheduler.tick(); // first sight: starts their clocks
    const { value, ms } = await fastest(() => t.scheduler.tick());
    expect(value).toEqual([]);
    expect(ms).toBeLessThan(30);
  });
});

describe("signals", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup()));
  afterEach(() => t.store.close());
  const HOUR = 60 * 60 * 1000;
  interface SignalItem { tableName: string; columnName: string; rowLabel: string; previous: string; value: string; delivery: string | null }

  /** Leads table + Domain + a daily "Employees" HTTP column with a signal rule, run once. */
  async function watched(signal: Record<string, unknown> = { when: "changed" }) {
    const base = await importTable(t);
    await t.call("POST", `/tables/${base.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: base.col("Website") } });
    const c = await t.call<Column>("POST", `/tables/${base.id}/columns`, {
      name: "Employees",
      config: { type: "http", method: "GET", url: "https://api.example.com/company?domain={{Domain}}", headers: [], extract: "company.employees", refresh: "daily", signal },
    });
    expect(c.status).toBe(201);
    await t.call("POST", `/tables/${base.id}/columns/${c.json.id}/run`, {});
    await t.runner.wait(c.json.id);
    return { ...base, colId: c.json.id };
  }
  async function nextDay() {
    t.clock.now += 24 * HOUR;
    for (const id of t.scheduler.tick()) await t.runner.wait(id);
    await t.signals.flush();
  }
  const feed = async (q = "") => (await t.call<SignalItem[]>("GET", `/signals${q}`)).json;

  it("records a change from a scheduled re-run and posts it to the webhook", async () => {
    const saved = await t.call<{ signalWebhook: string | null }>("PUT", "/settings", { signalWebhook: "https://hooks.example.com/services/T0/B0/s3cretpath" });
    expect(saved.json.signalWebhook).toBe("hooks.example.com");
    expect(JSON.stringify((await t.call("GET", "/meta")).json)).not.toContain("s3cretpath");

    const w = await watched();
    expect(await feed()).toEqual([]); // the first run is a baseline, not news
    t.world.employees = 58;
    const started = performance.now();
    await nextDay();
    expect(performance.now() - started, "re-run -> signal stored and delivered").toBeLessThan(500);

    const items = await feed();
    expect(items).toHaveLength(2); // both acme.io rows changed; the 404 row stays an error
    expect(items.find((i) => i.rowLabel === "Ada Lovelace")).toMatchObject({ tableName: "Leads", columnName: "Employees", rowLabel: "Ada Lovelace", previous: "42", value: "58", delivery: "sent" });
    expect(t.webhooks).toHaveLength(2);
    expect(t.webhooks.map((h) => h.text).join(" | ")).toContain("Ada Lovelace");
    expect(t.webhooks[0]!.text).toContain("42 → 58");
    expect(t.webhooks[0]!.signal).toMatchObject({ table: "Leads", column: "Employees", previous: "42", value: "58" });
    expect(t.store.getRow(t.store.listRows(w.id)[0]!.id)!.cells[w.colId]!.meta?.signalAt).toEqual(expect.any(String));
  });

  it("only fires past the growth threshold", async () => {
    await watched({ when: "increased", minChangePct: 50 });
    t.world.employees = 58; // +38%
    await nextDay();
    expect(await feed()).toEqual([]);
    t.world.employees = 90; // +55% on 58
    await nextDay();
    expect((await feed()).map((s) => `${s.previous}->${s.value}`)).toEqual(["58->90", "58->90"]);
  });

  it("stays quiet without a rule, without a change, and on ordinary runs", async () => {
    const w = await watched();
    await nextDay(); // same value
    t.world.employees = 77;
    await t.call("POST", `/tables/${w.id}/columns/${w.colId}/run`, { mode: "all" }); // a manual re-run, not a scheduled one
    await t.runner.wait(w.colId);
    await t.signals.flush();
    expect(await feed()).toEqual([]);
    expect(t.webhooks).toEqual([]);
  });

  it("streams each signal to open tabs", async () => {
    const w = await watched();
    const events: TableEvent[] = [];
    t.bus.subscribe(w.id, (e) => events.push(e));
    t.world.employees = 60;
    await nextDay();
    expect(events.filter((e) => e.type === "signal")).toHaveLength(2);
  });

  it("refuses to post signals to a private address, but still records them", async () => {
    await t.call("PUT", "/settings", { signalWebhook: "https://hooks.internal.example/x" });
    await watched();
    t.world.employees = 61;
    await nextDay();
    const [item] = await feed();
    expect(item!.delivery).toMatch(/failed: .*private or local/);
    expect(t.webhooks).toEqual([]);
  });

  it("records a failed delivery", async () => {
    await t.call("PUT", "/settings", { signalWebhook: "https://hooks-down.example.com/x" });
    await watched();
    t.world.employees = 62;
    await nextDay();
    expect((await feed())[0]!.delivery).toMatch(/failed: .*500/);
  });

  it("rejects a webhook that isn't an http(s) URL", async () => {
    const bad = await t.call<{ error: string }>("PUT", "/settings", { signalWebhook: "ftp://hooks.example.com/x" });
    expect(bad.status).toBe(400);
    expect(bad.json.error).toMatch(/webhook/);
  });

  it("'Refresh now' re-runs a column at once, with change tracking and signals", async () => {
    const w = await watched();
    t.world.employees = 70;
    const res = await t.call<{ queued: number }>("POST", `/tables/${w.id}/columns/${w.colId}/refresh`, {});
    expect(res.status).toBe(202);
    expect(res.json.queued).toBe(3);
    await t.runner.wait(w.colId);
    await t.signals.flush();
    expect((await feed())[0]).toMatchObject({ previous: "42", value: "70" });
    // ...and the schedule counts from now.
    expect((await t.call<{ refresh: Record<string, { lastAt: string }> }>("GET", `/tables/${w.id}`)).json.refresh[w.colId]!.lastAt).toBe(new Date(t.clock.now).toISOString());
  });

  it("filters the feed by table, and deleting a table deletes its signals", async () => {
    const w = await watched();
    t.world.employees = 80;
    await nextDay();
    expect(await feed(`?tableId=${w.id}`)).toHaveLength(2);
    expect(await feed("?tableId=tbl_other")).toHaveLength(0);
    await t.call("DELETE", `/tables/${w.id}`);
    expect(await feed()).toHaveLength(0);
  });

  it("every ready-made signal saves as a valid column", async () => {
    const { id, col } = await importTable(t);
    const domain = await t.call<Column>("POST", `/tables/${id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: col("Website") } });
    for (const p of SIGNAL_PRESETS) {
      const config =
        p.kind === "ai"
          ? { type: "ai", prompt: p.prompt("Website", "Domain"), webSearch: p.webSearch, refresh: p.refresh, signal: p.signal }
          : {
              type: "enrich",
              recipe: p.recipe,
              output: p.output,
              providers: p.providers,
              inputs: { first_name: col("First name"), last_name: col("Last name"), domain: domain.json.id },
              refresh: p.refresh,
              signal: p.signal,
            };
      const res = await t.call<Column>("POST", `/tables/${id}/columns`, { name: p.name, config });
      expect(res.status, `${p.id}: ${res.text}`).toBe(201);
      expect(res.json.config).toMatchObject({ refresh: p.refresh, signal: p.signal });
    }
  });

  it("rejects a broken signal rule", async () => {
    const { id } = await importTable(t);
    const bad = await t.call<{ error: string }>("POST", `/tables/${id}/columns`, {
      name: "X",
      config: { type: "ai", prompt: "{{Website}}", webSearch: false, refresh: "daily", signal: { when: "sometimes" } },
    });
    expect(bad.status).toBe(400);
    expect(bad.json.error).toMatch(/signal/);
  });

  it("lists 2,000 signals in under 100 ms", async () => {
    const w = await watched();
    const row = t.store.listRows(w.id)[0]!;
    t.store.transaction(() => {
      for (let i = 0; i < 2000; i++) t.store.addSignal({ tableId: w.id, columnId: w.colId, rowId: row.id, previous: String(i), value: String(i + 1), at: new Date(1_800_000_000_000 + i).toISOString() });
    });
    const started = performance.now();
    const items = await feed("?limit=2000");
    expect(performance.now() - started).toBeLessThan(100);
    expect(items).toHaveLength(2000);
    expect(items[0]!.value).toBe("2000"); // newest first
  });
});
