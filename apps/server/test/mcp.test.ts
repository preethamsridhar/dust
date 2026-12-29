// The MCP server, driven the way Claude or a coding agent would: through the real MCP client,
// over Streamable HTTP, against the app in memory. Every step also has a time budget.
import { Client, StreamableHTTPClientTransport } from "@modelcontextprotocol/client";
import type { Researcher } from "../src/ai.ts";
import { afterEach, describe, expect, it } from "vitest";
import { createApp } from "../src/app.ts";
import { Store } from "../src/db.ts";
import { EventBus, Runner } from "../src/runner.ts";
import { Settings } from "../src/settings.ts";

/** A cold call (first MCP round trip on a fresh server) may include JIT warm-up; see core/test/timing.ts. */
const COLD_CALL_MS = 250;

type Opts = { token?: string; allowedHosts?: string[]; mcp?: boolean };

function setup(opts: Opts = {}) {
  const store = new Store(":memory:");
  const settings = new Settings(store, { ANTHROPIC_API_KEY: "sk-ant-test" });
  const bus = new EventBus();
  const prompts: string[] = [];
  const researcher: Researcher = {
    async research(req) {
      prompts.push(req.prompt);
      return { text: `About ${req.prompt.split(" ").pop()}`, sources: ["https://news.example/a"] };
    },
  };
  const runner = new Runner({ store, settings, bus, makeResearcher: () => researcher });
  const app = createApp({ store, settings, runner, bus, token: opts.token, allowedHosts: opts.allowedHosts, mcp: opts.mcp });
  const clients: Client[] = [];

  const connect = async (o: { host?: string; token?: string } = {}) => {
    const client = new Client({ name: "dust-test", version: "1.0.0" });
    const headers: Record<string, string> = {};
    if (o.token) headers.authorization = `Bearer ${o.token}`;
    const transport = new StreamableHTTPClientTransport(new URL(`http://${o.host ?? "localhost:8787"}/mcp`), {
      requestInit: { headers },
      fetch: async (url, init) => app.request(String(url), init as RequestInit),
    });
    await client.connect(transport);
    clients.push(client);
    return client;
  };

  /** Calls a tool and returns its structured result; fails the test on a tool error. */
  const call = async <T = any>(client: Client, name: string, args: Record<string, unknown> = {}) => {
    const res = await client.callTool({ name, arguments: args });
    if (res.isError) throw new Error(`${name} failed: ${JSON.stringify(res.content)}`);
    return res.structuredContent as T;
  };
  /** Calls a tool that should fail; returns its error text. */
  const fail = async (client: Client, name: string, args: Record<string, unknown> = {}) => {
    const res = await client.callTool({ name, arguments: args });
    expect(res.isError, `${name} should fail`).toBe(true);
    return (res.content as { type: string; text: string }[]).map((c) => c.text).join("\n");
  };

  const close = async () => {
    for (const c of clients) await c.close().catch(() => {});
    store.close();
  };
  return { app, store, runner, prompts, connect, call, fail, close };
}

let t: ReturnType<typeof setup>;
afterEach(async () => {
  await t?.close();
});

const TOOLS = [
  "list_tables",
  "describe_table",
  "read_rows",
  "get_cell",
  "create_table",
  "write_rows",
  "update_cell",
  "list_enrichments",
  "add_column",
  "run_column",
  "run_status",
];

describe("MCP server", () => {
  it("lists every tool, marks the read-only ones, and answers fast", async () => {
    t = setup();
    const started = performance.now();
    const client = await t.connect();
    const { tools } = await client.listTools();
    expect(performance.now() - started, "connect + list tools").toBeLessThan(COLD_CALL_MS * 2);
    expect(tools.map((x) => x.name).sort()).toEqual([...TOOLS].sort());
    const ro = (n: string) => tools.find((x) => x.name === n)!.annotations?.readOnlyHint;
    for (const n of ["list_tables", "describe_table", "read_rows", "get_cell", "list_enrichments", "run_status"]) expect(ro(n), n).toBe(true);
    for (const n of ["create_table", "write_rows", "update_cell", "add_column", "run_column"]) expect(ro(n), n).toBe(false);
    // Running enrichments can spend provider credits: clients should ask before calling it.
    expect(tools.find((x) => x.name === "run_column")!.annotations?.openWorldHint).toBe(true);
    for (const tool of tools) expect(tool.description!.length, tool.name).toBeGreaterThan(40);
  });

  it("an agent builds a table, fills it, adds a formula column and updates rows by key", async () => {
    t = setup();
    const c = await t.connect();

    const made = await t.call(c, "create_table", { name: "Leads", columns: ["First name", "Website"] });
    expect(made).toMatchObject({ name: "Leads", columns: ["First name", "Website"] });

    let started = performance.now();
    const w1 = await t.call(c, "write_rows", {
      table: "Leads",
      rows: [
        { "First name": "Ada", Website: "https://www.acme.example/about" },
        { "first name": "Grace", website: "globex.example" },
        { "First name": "Alan", Website: "initech.example" },
      ],
    });
    expect(performance.now() - started, "write 3 rows").toBeLessThan(COLD_CALL_MS);
    expect(w1).toMatchObject({ added: 3, updated: 0, columnsAdded: [] });
    expect(w1.rowIds).toHaveLength(3);

    const tables = await t.call(c, "list_tables");
    expect(tables.tables).toEqual([expect.objectContaining({ id: made.id, name: "Leads", rows: 3, columns: ["First name", "Website"] })]);

    // Columns are referenced by name, as the agent sees them.
    await t.call(c, "add_column", { table: "Leads", name: "Domain", type: "formula", formula: { op: "domain", source: "Website" } });
    const read = await t.call(c, "read_rows", { table: made.id });
    expect(read.total).toBe(3);
    expect(read.rows.map((r: any) => r.values)).toEqual([
      { "First name": "Ada", Website: "https://www.acme.example/about", Domain: "acme.example" },
      { "First name": "Grace", Website: "globex.example", Domain: "globex.example" },
      { "First name": "Alan", Website: "initech.example", Domain: "initech.example" },
    ]);

    // Upsert on a key column: one update, one new row, one new column, blanks never clear.
    started = performance.now();
    const w2 = await t.call(c, "write_rows", {
      table: "Leads",
      match_on: "Website",
      rows: [
        { Website: "globex.example", Title: "Rear Admiral", "First name": "" },
        { Website: "hooli.example", "First name": "Gavin" },
      ],
    });
    expect(performance.now() - started, "upsert").toBeLessThan(COLD_CALL_MS);
    expect(w2).toMatchObject({ added: 1, updated: 1, columnsAdded: ["Title"] });
    const after = await t.call(c, "read_rows", { table: "Leads", columns: ["First name", "Title", "Domain"] });
    expect(after.rows.map((r: any) => r.values)).toEqual([
      { "First name": "Ada", Title: null, Domain: "acme.example" },
      { "First name": "Grace", Title: "Rear Admiral", Domain: "globex.example" },
      { "First name": "Alan", Title: null, Domain: "initech.example" },
      { "First name": "Gavin", Title: null, Domain: "hooli.example" },
    ]);

    // One cell by hand, then its details.
    const alan = after.rows[2].id;
    await t.call(c, "update_cell", { table: "Leads", row: alan, column: "Title", value: "Mathematician" });
    const cell = await t.call(c, "get_cell", { table: "Leads", row: alan, column: "title" });
    expect(cell).toMatchObject({ column: "Title", value: "Mathematician", status: "done" });

    // The browser sees the same table.
    const snap = (await (await t.app.request(`/api/tables/${made.id}`)).json()) as { rows: unknown[]; columns: { name: string }[] };
    expect(snap.rows).toHaveLength(4);
    expect(snap.columns.map((x) => x.name)).toEqual(["First name", "Website", "Domain", "Title"]);
  });

  it("reads big tables a page at a time, with filters, quickly", async () => {
    t = setup();
    const c = await t.connect();
    await t.call(c, "create_table", { name: "Big", columns: ["Name", "Email"] });
    const rows = Array.from({ length: 2000 }, (_, i) => ({ Name: `Person ${i}`, Email: i % 4 === 0 ? "" : `p${i}@acme.example` }));
    await t.call(c, "write_rows", { table: "Big", rows: rows.slice(0, 1000) });
    await t.call(c, "write_rows", { table: "Big", rows: rows.slice(1000) });

    await t.call(c, "read_rows", { table: "Big", limit: 5 }); // warm
    const started = performance.now();
    const page = await t.call(c, "read_rows", { table: "Big", offset: 100, limit: 200 });
    expect(performance.now() - started, "read a 200-row page of 2,000").toBeLessThan(100);
    expect(page).toMatchObject({ total: 2000, matched: 2000, offset: 100 });
    expect(page.rows).toHaveLength(200);
    expect(page.rows[0].values.Name).toBe("Person 100");
    expect(page.next_offset).toBe(300);

    const capped = await t.call(c, "read_rows", { table: "Big", limit: 100000 }).catch((e) => e);
    expect(String(capped)).toMatch(/limit/i);

    const empty = await t.call(c, "read_rows", { table: "Big", where: { column: "Email", op: "empty" }, limit: 3 });
    expect(empty.matched).toBe(500);
    expect(empty.rows.map((r: any) => r.values.Name)).toEqual(["Person 0", "Person 4", "Person 8"]);
    const hit = await t.call(c, "read_rows", { table: "Big", where: { column: "Name", op: "contains", value: "son 199" }, limit: 50 });
    expect(hit.rows.map((r: any) => r.values.Name)).toEqual(["Person 199", "Person 1990", "Person 1991", "Person 1992", "Person 1993", "Person 1994", "Person 1995", "Person 1996", "Person 1997", "Person 1998", "Person 1999"]);
    expect(hit.next_offset).toBeNull();
  });

  it("adds an AI column, runs it, waits for the result and reports what happened", async () => {
    t = setup();
    const c = await t.connect();
    await t.call(c, "create_table", { name: "Accounts", columns: ["Company"] });
    await t.call(c, "write_rows", { table: "Accounts", rows: [{ Company: "Acme" }, { Company: "Globex" }, {}] });
    await t.call(c, "write_rows", { table: "Accounts", rows: [{ Company: "" }] });
    const col = await t.call(c, "add_column", { table: "Accounts", name: "Summary", type: "ai", ai: { prompt: "One line on {{Company}}", web_search: false } });
    expect(col).toMatchObject({ name: "Summary", type: "ai" });

    const started = performance.now();
    const run = await t.call(c, "run_column", { table: "Accounts", column: "Summary", wait_seconds: 10 });
    expect(performance.now() - started, "run 2 rows with a stub model and report").toBeLessThan(1000);
    expect(run).toMatchObject({ finished: true, filled: 2, errors: 0 });
    expect(t.prompts.sort()).toEqual(["One line on Acme", "One line on Globex"]);

    const rows = await t.call(c, "read_rows", { table: "Accounts", columns: ["Company", "Summary"] });
    expect(rows.rows.map((r: any) => r.values.Summary)).toEqual(["About Acme", "About Globex"]);
    const cell = await t.call(c, "get_cell", { table: "Accounts", row: rows.rows[0].id, column: "Summary" });
    expect(cell).toMatchObject({ value: "About Acme", status: "done", sources: ["https://news.example/a"] });

    const status = await t.call(c, "run_status", { table: "Accounts" });
    expect(status.columns).toEqual([expect.objectContaining({ column: "Summary", running: false, filled: 2, empty: 0, errors: 0 })]);
  });

  it("adds an AI column from a preset and shows a cell's run history", async () => {
    t = setup();
    const c = await t.connect();
    await t.call(c, "create_table", { name: "Accounts", columns: ["Company name", "Website"] });
    await t.call(c, "write_rows", { table: "Accounts", rows: [{ "Company name": "Acme", Website: "acme.example" }] });
    const presets = (await t.call(c, "list_enrichments")).ai_presets;
    expect(presets.map((p: any) => p.id)).toContain("summarise");
    expect(presets.find((p: any) => p.id === "summarise").prompt).toContain("{{<company column>}}");
    expect(presets[0]).toEqual(expect.objectContaining({ id: expect.any(String), label: expect.any(String), description: expect.any(String), web_search: expect.any(Boolean) }));

    const col = await t.call(c, "add_column", { table: "Accounts", name: "Summary", type: "ai", ai: { preset: "summarise", web_search: false } });
    expect(col.prompt).toContain("{{Company name}}");
    expect(await t.fail(c, "add_column", { table: "Accounts", name: "X", type: "ai", ai: { preset: "nope" } })).toMatch(/no preset "nope".*summarise/s);
    expect(await t.fail(c, "add_column", { table: "Accounts", name: "Y", type: "ai", ai: {} })).toMatch(/prompt or a preset/);

    await t.call(c, "run_column", { table: "Accounts", column: "Summary" });
    const row = (await t.call(c, "read_rows", { table: "Accounts" })).rows[0].id;
    await t.call(c, "update_cell", { table: "Accounts", row, column: "Summary", value: "Makes anvils" });
    const started = performance.now();
    const cell = await t.call(c, "get_cell", { table: "Accounts", row, column: "Summary" });
    expect(performance.now() - started, "get_cell with history").toBeLessThan(COLD_CALL_MS);
    expect(cell.history.map((h: any) => [h.kind, h.value, h.source])).toEqual([
      ["edit", "Makes anvils", "mcp"],
      ["run", expect.any(String), "claude"],
    ]);
  });

  it("describes tables and enrichments so an agent can plan", async () => {
    t = setup();
    const c = await t.connect();
    await t.call(c, "create_table", { name: "People", columns: ["First name", "Last name", "Domain"] });
    await t.call(c, "write_rows", { table: "People", rows: [{ "First name": "Ada", "Last name": "Lovelace", Domain: "acme.example" }] });

    const enrich = await t.call(c, "list_enrichments");
    const email = enrich.enrichments.find((e: any) => e.id === "work_email");
    expect(email.inputs.map((i: any) => i.name)).toEqual(["first_name", "last_name", "domain"]);
    expect(email.outputs.map((o: any) => o.name)).toContain("email");
    expect(email.providers.find((p: any) => p.id === "pattern")).toMatchObject({ ready: true });
    expect(email.providers.find((p: any) => p.id === "hunter")).toMatchObject({ ready: false });
    expect(enrich.ai).toMatchObject({ ready: true });

    await t.call(c, "add_column", {
      table: "People",
      name: "Email",
      type: "enrichment",
      enrichment: { recipe: "work_email", output: "email", inputs: { first_name: "First name", last_name: "Last name", domain: "Domain" } },
    });
    const d = await t.call(c, "describe_table", { table: "People" });
    expect(d).toMatchObject({ name: "People", rows: 1 });
    const emailCol = d.columns.find((x: any) => x.name === "Email");
    expect(emailCol).toMatchObject({ type: "enrichment", recipe: "work_email", output: "email", inputs: { first_name: "First name", last_name: "Last name", domain: "Domain" }, filled: 0, empty: 1 });
    // Only providers that have keys (or are free) are used when none are named.
    expect(emailCol.providers).toEqual(["pattern"]);
    expect(d.columns.find((x: any) => x.name === "Domain")).toMatchObject({ type: "text", filled: 1 });
  });

  it("explains mistakes instead of guessing", async () => {
    t = setup();
    const c = await t.connect();
    await t.call(c, "create_table", { name: "Leads", columns: ["Name"] });
    expect(await t.fail(c, "read_rows", { table: "Nope" })).toMatch(/no table "Nope".*Leads/s);
    expect(await t.fail(c, "read_rows", { table: "Leads", columns: ["Nmae"] })).toMatch(/no column "Nmae".*Name/s);
    expect(await t.fail(c, "add_column", { table: "Leads", name: "X", type: "formula" })).toMatch(/formula/);
    expect(await t.fail(c, "add_column", { table: "Leads", name: "Name", type: "text" })).toMatch(/already exists/);
    expect(await t.fail(c, "update_cell", { table: "Leads", row: "row_missing", column: "Name", value: "x" })).toMatch(/row not found/);
    expect(await t.fail(c, "write_rows", { table: "Leads", match_on: "Email", rows: [{ Name: "x" }] })).toMatch(/no column "Email"/);
    await t.call(c, "create_table", { name: "leads", columns: ["Name"] });
    expect(await t.fail(c, "read_rows", { table: "LEADS" })).toMatch(/2 tables are called/);
  });

  it("refuses a blank table name and matching on a computed column", async () => {
    t = setup();
    const c = await t.connect();
    expect(await t.fail(c, "create_table", { name: "   " })).toMatch(/name is empty/);
    expect(t.store.listTables()).toHaveLength(0);
    await t.call(c, "create_table", { name: "Leads", columns: ["Website"] });
    await t.call(c, "add_column", { table: "Leads", name: "Domain", type: "formula", formula: { op: "domain", source: "Website" } });
    await t.call(c, "write_rows", { table: "Leads", rows: [{ Website: "acme.example" }] });
    // Formula values can't be written, so nothing would ever match: every write would add a duplicate.
    expect(await t.fail(c, "write_rows", { table: "Leads", match_on: "Domain", rows: [{ Website: "acme.example" }] })).toMatch(/Domain is a formula column/);
    expect((await t.call(c, "read_rows", { table: "Leads" })).total).toBe(1);
  });
});

describe("MCP access", () => {
  const ping = (app: ReturnType<typeof setup>["app"], headers: Record<string, string>) =>
    app.request("http://localhost/mcp", {
      method: "POST",
      headers: { "content-type": "application/json", accept: "application/json, text/event-stream", ...headers },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "ping" }),
    });

  it("needs the token when the server has one", async () => {
    t = setup({ token: "s3cret" });
    expect((await ping(t.app, { host: "localhost:8787" })).status).toBe(401);
    expect((await ping(t.app, { host: "localhost:8787", authorization: "Bearer wrong" })).status).toBe(401);
    const c = await t.connect({ token: "s3cret", host: "dust.acme.example" });
    expect((await c.listTools()).tools.length).toBe(TOOLS.length);
  });

  it("without a token, only answers requests addressed to this machine (no DNS rebinding)", async () => {
    t = setup();
    expect((await ping(t.app, { host: "evil.example:8787" })).status).toBe(403);
    expect((await ping(t.app, { host: "localhost:8787", origin: "http://evil.example" })).status).toBe(403);
    for (const host of ["localhost:8787", "127.0.0.1:8787", "[::1]:8787"]) expect((await ping(t.app, { host })).status, host).toBe(200);
  });

  it("allows extra host names when configured", async () => {
    t = setup({ allowedHosts: ["dust.internal.example"] });
    expect((await ping(t.app, { host: "dust.internal.example" })).status).toBe(200);
    expect((await ping(t.app, { host: "other.example" })).status).toBe(403);
  });

  it("refuses bodies over 4 MB, quickly", async () => {
    t = setup();
    const big = JSON.stringify({ jsonrpc: "2.0", id: 1, method: "ping", params: { pad: "x".repeat(5 * 1024 * 1024) } });
    const started = performance.now();
    const res = await t.app.request("http://localhost/mcp", {
      method: "POST",
      headers: { host: "localhost:8787", "content-type": "application/json", accept: "application/json, text/event-stream", "content-length": String(big.length) },
      body: big,
    });
    expect(res.status).toBe(413);
    expect(performance.now() - started).toBeLessThan(250);
  });

  it("can be turned off", async () => {
    t = setup({ mcp: false });
    expect((await ping(t.app, { host: "localhost:8787" })).status).toBe(404);
  });
});
