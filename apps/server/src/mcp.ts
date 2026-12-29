// MCP server: lets Claude, coding agents and other MCP clients read and fill Dust tables.
//
// Served over Streamable HTTP at /mcp by the same process as the app and API, stateless
// (a fresh McpServer per request, so there are no sessions to keep or leak).
// Access: when the server has DUST_TOKEN, every call needs `Authorization: Bearer <token>`,
// exactly like /api. Without a token, only requests addressed to this machine are answered
// (Host and Origin must be localhost, 127.0.0.1 or [::1], or a name in DUST_ALLOWED_HOSTS),
// which keeps a web page from reaching the server through DNS rebinding.
//
// Tools take tables and columns by name (or id), the way an agent sees them, and every
// change goes through ./ops.ts, so it behaves exactly like the same change in the app.

import { createHash, timingSafeEqual } from "node:crypto";
import { AI_PRESETS, fillAiPreset, providerList, recipeList, RECIPES, type Cell, type Column, type ColumnConfig, type RecipeId, type Row, type Table } from "@dust/core";
import { McpServer, WebStandardStreamableHTTPServerTransport } from "@modelcontextprotocol/server";
import type { Context } from "hono";
import * as z from "zod/v4";
import { createColumn, norm, OpsError, setCellValue, upsertRows, type OpsDeps } from "./ops.ts";
import type { Settings } from "./settings.ts";

export interface McpDeps extends OpsDeps {
  settings: Settings;
}

const VERSION = "0.1.0";
const LOCAL_HOSTS = ["localhost", "127.0.0.1", "[::1]"];
const READ_LIMIT = 200;
const WRITE_LIMIT = 1000;

const INSTRUCTIONS = `Dust is a self-hosted lead-enrichment spreadsheet. Tables have rows and named columns.
Column kinds: text (typed or imported values), formula (computed from other columns), enrichment
(a waterfall across data providers, e.g. find a work email), ai (a Claude prompt per row, optionally
with web search) and http (calls an API per row).

Typical flow: list_tables -> describe_table -> read_rows. To fill a table, use write_rows (upsert with
match_on). To enrich, list_enrichments shows what can run and which providers have keys, add_column
creates the column, run_column runs it and waits for the result.

Running enrichment, AI or HTTP columns calls outside services and can spend the user's provider
credits: check with the user before running a column on many rows. Tables and columns are referred
to by name (case-insensitive) or id; rows by id (from read_rows).`;

/** A mistake the agent can fix: returned as a tool error with this text. */
class ToolError extends Error {}

const sha = (s: string) => createHash("sha256").update(s).digest();
const safeEqual = (a: string, b: string) => timingSafeEqual(sha(a), sha(b));

/** Lower-case host name of "host[:port]" (IPv6 kept in brackets), or null if it isn't one. */
function hostname(hostOrUrl: string): string | null {
  try {
    const u = new URL(hostOrUrl.includes("://") ? hostOrUrl : `http://${hostOrUrl}`);
    return u.hostname.toLowerCase();
  } catch {
    return null;
  }
}

/** Hono handler for /mcp. */
export function mcpRoute(d: McpDeps, o: { token?: string; allowedHosts?: string[] }) {
  const allowed = new Set([...LOCAL_HOSTS, ...(o.allowedHosts ?? []).map((h) => h.trim().toLowerCase()).filter(Boolean)]);
  return async (c: Context) => {
    if (o.token) {
      if (!safeEqual(c.req.header("authorization") ?? "", `Bearer ${o.token}`)) return c.json({ error: "unauthorized" }, 401);
    } else {
      const host = hostname(c.req.header("host") ?? new URL(c.req.url).host);
      const origin = c.req.header("origin");
      if (!host || !allowed.has(host) || (origin && !allowed.has(hostname(origin) ?? ""))) {
        return c.json(
          { error: "this MCP server only answers requests addressed to this machine; set DUST_TOKEN to reach it from elsewhere, or add the host name to DUST_ALLOWED_HOSTS" },
          403,
        );
      }
    }
    const server = createMcpServer(d);
    const transport = new WebStandardStreamableHTTPServerTransport({ sessionIdGenerator: undefined, enableJsonResponse: true });
    await server.connect(transport);
    return transport.handleRequest(c.req.raw);
  };
}

/** Builds the MCP server with every tool registered. */
export function createMcpServer(d: McpDeps): McpServer {
  const server = new McpServer({ name: "dust", version: VERSION }, { instructions: INSTRUCTIONS });
  const { store } = d;

  // ------------------------------------------------------------------ lookups

  const findTable = (ref: string): Table => {
    const byId = store.getTable(ref);
    if (byId) return byId;
    const all = store.listTables();
    const hits = all.filter((t) => norm(t.name) === norm(ref));
    if (hits.length === 1) return hits[0]!;
    if (hits.length > 1) throw new ToolError(`${hits.length} tables are called "${ref}": use an id (${hits.map((t) => t.id).join(", ")})`);
    throw new ToolError(`no table "${ref}". Tables: ${all.map((t) => `${t.name} (${t.id})`).join(", ") || "none yet"}`);
  };
  const findColumn = (table: Table, ref: string, columns = store.listColumns(table.id)): Column => {
    const col = columns.find((c) => c.id === ref) ?? columns.find((c) => norm(c.name) === norm(ref));
    if (!col) throw new ToolError(`no column "${ref}" in ${table.name}. Columns: ${columns.map((c) => c.name).join(", ") || "none"}`);
    return col;
  };
  const kind = (col: Column) => (col.config.type === "enrich" ? "enrichment" : col.config.type);
  const ready = () => {
    const info = d.settings.describe();
    return { providers: new Map(info.providers.map((p) => [p.id, p.keySource !== null])), ai: info.ai.keySource !== null, model: info.ai.model };
  };
  const counts = (col: Column, rows: Row[]) => {
    let filled = 0;
    let errors = 0;
    for (const r of rows) {
      const cell = r.cells[col.id];
      if (cell?.status === "error") errors++;
      else if (cell?.value?.trim()) filled++;
    }
    return { filled, empty: rows.length - filled - errors, errors };
  };
  const describeColumn = (col: Column, columns: Column[], rows: Row[]) => {
    const name = (id?: string) => columns.find((c) => c.id === id)?.name ?? id;
    const cfg = col.config;
    const out: Record<string, unknown> = { id: col.id, name: col.name, type: kind(col) };
    if (cfg.type === "formula") Object.assign(out, { op: cfg.op, source: name(cfg.source), template: cfg.template });
    if (cfg.type === "enrich") {
      Object.assign(out, {
        recipe: cfg.recipe,
        output: cfg.output,
        inputs: Object.fromEntries(Object.entries(cfg.inputs).map(([k, v]) => [k, name(v)])),
        providers: cfg.providers,
        min_confidence: cfg.minConfidence,
      });
    }
    if (cfg.type === "ai") Object.assign(out, { prompt: cfg.prompt, web_search: cfg.webSearch, model: cfg.model, effort: cfg.effort });
    if (cfg.type === "http") Object.assign(out, { method: cfg.method, url: cfg.url, extract: cfg.extract });
    if ("autoRun" in cfg && cfg.autoRun) out.auto_run = true;
    if ("refresh" in cfg && cfg.refresh) out.schedule = cfg.refresh;
    if ("signal" in cfg && cfg.signal) out.signal = cfg.signal;
    const run = d.runner.status(col.id);
    if (run.running) out.running = { done: run.done, total: run.total };
    return Object.assign(out, counts(col, rows));
  };
  const cellDetails = (table: Table, row: Row, col: Column) => {
    const cell: Cell = row.cells[col.id] ?? { value: null, status: col.config.type === "text" ? "empty" : "idle" };
    const m = cell.meta ?? {};
    const out = {
      table: table.name,
      row: row.id,
      column: col.name,
      value: cell.value,
      status: cell.status,
      source: m.provider,
      confidence: m.confidence,
      low_confidence: m.lowConfidence,
      sources: m.sources,
      error: m.error,
      updated_at: m.updatedAt,
      previous: m.previous,
      changed_at: m.changedAt,
      attempts: m.attempts?.map((a) => ({ provider: a.provider, outcome: a.outcome, ms: a.ms, cached: a.cached, credits: a.credits, note: a.note })),
      history: col.config.type === "text" ? undefined : store.listCellRuns(row.id, col.id).slice(0, 10).map((r) => ({ at: r.at, kind: r.kind, status: r.status, value: r.value, source: r.provider, credits: r.credits, error: r.error, ms: r.ms })),
    };
    return Object.fromEntries(Object.entries(out).filter(([, v]) => v !== undefined));
  };

  /** Runs a tool body; its result goes out as structured content and JSON text, mistakes as tool errors. */
  const handle =
    <A>(fn: (args: A) => unknown | Promise<unknown>) =>
    async (args: A) => {
      try {
        const out = (await fn(args)) as Record<string, unknown>;
        return { content: [{ type: "text" as const, text: JSON.stringify(out) }], structuredContent: out };
      } catch (err) {
        if (err instanceof ToolError || err instanceof OpsError) return { isError: true, content: [{ type: "text" as const, text: err.message }] };
        const msg = err instanceof Error ? err.message : String(err);
        return { isError: true, content: [{ type: "text" as const, text: msg }] };
      }
    };
  const READ = { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false };
  const WRITE = { readOnlyHint: false, destructiveHint: false, idempotentHint: false, openWorldHint: false };
  const tableArg = z.string().describe("Table name (case-insensitive) or id");

  // ------------------------------------------------------------------ read

  server.registerTool(
    "list_tables",
    {
      title: "List tables",
      description: "Lists every table with its id, number of rows and column names. Start here to find the table to work on.",
      annotations: READ,
    },
    handle(() => ({
      tables: store.listTables().map((t) => ({ id: t.id, name: t.name, rows: t.rowCount ?? store.listRows(t.id).length, columns: store.listColumns(t.id).map((c) => c.name), created_at: t.createdAt })),
    })),
  );

  server.registerTool(
    "describe_table",
    {
      title: "Describe a table",
      description:
        "Shows a table's columns: kind (text, formula, enrichment, ai, http), what each computes or calls, whether it runs automatically or on a schedule, and how many cells are filled, empty or failed. Use it before reading, writing or running columns.",
      inputSchema: z.object({ table: tableArg }),
      annotations: READ,
    },
    handle(({ table }: { table: string }) => {
      const t = findTable(table);
      const columns = store.listColumns(t.id);
      const rows = store.listRows(t.id);
      return { id: t.id, name: t.name, rows: rows.length, columns: columns.map((c) => describeColumn(c, columns, rows)) };
    }),
  );

  server.registerTool(
    "read_rows",
    {
      title: "Read rows",
      description: `Reads rows as {id, values: {column name: value}}, a page at a time (up to ${READ_LIMIT}; follow next_offset). Optionally pick columns and filter on one column. Failed cells are listed under errors. Row ids are what update_cell, get_cell and run_column take.`,
      inputSchema: z.object({
        table: tableArg,
        columns: z.array(z.string()).optional().describe("Column names to include; default: all"),
        where: z
          .object({
            column: z.string(),
            op: z.enum(["equals", "contains", "empty", "not_empty"]),
            value: z.string().optional().describe("For equals and contains; case-insensitive"),
          })
          .optional(),
        offset: z.number().int().min(0).default(0),
        limit: z.number().int().min(1).max(READ_LIMIT).default(50).describe(`Rows per page, at most ${READ_LIMIT}`),
      }),
      annotations: READ,
    },
    handle((a: { table: string; columns?: string[]; where?: { column: string; op: "equals" | "contains" | "empty" | "not_empty"; value?: string }; offset: number; limit: number }) => {
      const t = findTable(a.table);
      const all = store.listColumns(t.id);
      const cols = a.columns?.length ? a.columns.map((ref) => findColumn(t, ref, all)) : all;
      let rows = store.listRows(t.id);
      const total = rows.length;
      if (a.where) {
        const col = findColumn(t, a.where.column, all);
        const want = norm(a.where.value ?? "");
        if ((a.where.op === "equals" || a.where.op === "contains") && a.where.value === undefined) throw new ToolError(`where.op "${a.where.op}" needs a value`);
        rows = rows.filter((r) => {
          const v = norm(r.cells[col.id]?.value ?? "");
          return a.where!.op === "empty" ? !v : a.where!.op === "not_empty" ? Boolean(v) : a.where!.op === "equals" ? v === want : v.includes(want);
        });
      }
      const page = rows.slice(a.offset, a.offset + a.limit);
      const next = a.offset + a.limit < rows.length ? a.offset + a.limit : null;
      return {
        table: t.name,
        total,
        matched: rows.length,
        offset: a.offset,
        next_offset: next,
        rows: page.map((r) => {
          const values: Record<string, string | null> = {};
          const errors: Record<string, string> = {};
          for (const c of cols) {
            const cell = r.cells[c.id];
            values[c.name] = cell?.value ?? null;
            if (cell?.status === "error") errors[c.name] = cell.meta?.error ?? "failed";
          }
          return Object.keys(errors).length ? { id: r.id, values, errors } : { id: r.id, values };
        }),
      };
    }),
  );

  server.registerTool(
    "get_cell",
    {
      title: "Explain a cell",
      description:
        "Shows one cell in full: its value and status, which provider or source it came from, the confidence, the web sources an AI answer used, every provider tried in the waterfall, the error if it failed, and its last 10 runs and edits (newest first), so you can see what it said before.",
      inputSchema: z.object({ table: tableArg, row: z.string().describe("Row id"), column: z.string().describe("Column name or id") }),
      annotations: READ,
    },
    handle((a: { table: string; row: string; column: string }) => {
      const t = findTable(a.table);
      const row = store.getRow(a.row);
      if (!row || row.tableId !== t.id) throw new ToolError(`row not found: ${a.row}`);
      return cellDetails(t, row, findColumn(t, a.column));
    }),
  );

  server.registerTool(
    "list_enrichments",
    {
      title: "List enrichments",
      description:
        "Lists the enrichments add_column can create (find a work email, enrich a person or a company, verify an email, find a phone, detect a tech stack...), with their inputs and outputs, and which providers are ready (free, or with an API key set). Also says whether AI columns can run, and lists ready-made AI prompts (ai_presets: summarise, categorise, personalised opener, fit score...) that add_column takes as ai.preset.",
      annotations: READ,
    },
    handle(() => {
      const r = ready();
      const names = new Map(providerList().map((p) => [p.id, p]));
      return {
        enrichments: recipeList().map((rec) => ({
          id: rec.id,
          label: rec.label,
          description: rec.description,
          inputs: rec.inputs.map((i) => ({ name: i.name, label: i.label, required: Boolean(i.required) })),
          outputs: rec.outputs,
          providers: rec.defaultProviders.map((id) => ({ id, name: names.get(id)?.name ?? id, ready: r.providers.get(id) ?? false, free: !names.get(id)?.keyEnv })),
        })),
        ai: { ready: r.ai, model: r.model },
        ai_presets: AI_PRESETS.map((p) => ({ id: p.id, label: p.label, description: p.description, column_name: p.name, web_search: p.webSearch, prompt: p.template.replace(/\{\{@(\w+)\}\}/g, "{{<$1 column>}}") })),
      };
    }),
  );

  server.registerTool(
    "run_status",
    {
      title: "Run status",
      description: "Shows, for each column that runs (enrichment, ai, http), whether it is running and how far along, and how many cells are filled, empty or failed.",
      inputSchema: z.object({ table: tableArg, column: z.string().optional().describe("Only this column") }),
      annotations: READ,
    },
    handle((a: { table: string; column?: string }) => {
      const t = findTable(a.table);
      const all = store.listColumns(t.id);
      const cols = a.column ? [findColumn(t, a.column, all)] : all.filter((c) => ["enrich", "ai", "http"].includes(c.config.type));
      const rows = store.listRows(t.id);
      return {
        columns: cols.map((c) => {
          const s = d.runner.status(c.id);
          return { column: c.name, type: kind(c), running: s.running, done: s.done, total: s.total, ...counts(c, rows) };
        }),
      };
    }),
  );

  // ------------------------------------------------------------------ write

  server.registerTool(
    "create_table",
    {
      title: "Create a table",
      description: "Creates an empty table with the given text columns (default: First name, Last name, Company domain). Fill it with write_rows.",
      inputSchema: z.object({
        name: z.string().min(1),
        columns: z.array(z.string().min(1)).max(100).optional(),
      }),
      annotations: WRITE,
    },
    handle((a: { name: string; columns?: string[] }) => {
      if (!a.name.trim()) throw new ToolError("name is empty");
      const names = a.columns?.length ? a.columns.map((c) => c.trim()) : ["First name", "Last name", "Company domain"];
      const dup = names.find((n, i) => names.findIndex((m) => norm(m) === norm(n)) !== i);
      if (dup) throw new ToolError(`column "${dup}" is listed twice`);
      const t = store.createTable(a.name.trim());
      for (const n of names) store.addColumn(t.id, n, { type: "text" });
      return { id: t.id, name: t.name, columns: names };
    }),
  );

  server.registerTool(
    "write_rows",
    {
      title: "Write rows",
      description: `Adds rows (up to ${WRITE_LIMIT} per call), each an object of {column name: value}. With match_on, a row whose value in that column matches (case-insensitive) is updated instead of added, so the same rows can be written again safely. Fields the table has no column for become new text columns unless add_columns is false. A blank value never clears a cell. Formula columns are computed and can't be written; auto-run columns start on the new rows.`,
      inputSchema: z.object({
        table: tableArg,
        rows: z.array(z.record(z.string(), z.union([z.string(), z.number(), z.boolean(), z.null()]))).min(1).max(WRITE_LIMIT),
        match_on: z.string().optional().describe("Column whose value identifies a row, e.g. Email or Domain"),
        add_columns: z.boolean().default(true),
      }),
      annotations: WRITE,
    },
    handle((a: { table: string; rows: Record<string, string | number | boolean | null>[]; match_on?: string; add_columns: boolean }) => {
      const t = findTable(a.table);
      const match = a.match_on ? findColumn(t, a.match_on) : undefined;
      if (match?.config.type === "formula") throw new ToolError(`${match.name} is a formula column: its values are computed, so rows can't be matched on it. Match on the column it reads instead`);
      const rows = a.rows.map((r) => Object.fromEntries(Object.entries(r).map(([k, v]) => [k, v === null ? "" : String(v)])));
      return upsertRows(d, t.id, rows, { matchColumnId: match?.id ?? null, addColumns: a.add_columns, provider: "mcp", reason: "rows written over MCP" });
    }),
  );

  server.registerTool(
    "update_cell",
    {
      title: "Update a cell",
      description: "Sets one cell's value (null or an empty string clears it). Overrides an enriched value, noting it was set by an agent. Formula columns can't be set.",
      inputSchema: z.object({ table: tableArg, row: z.string().describe("Row id"), column: z.string(), value: z.string().nullable() }),
      annotations: { ...WRITE, idempotentHint: true },
    },
    handle((a: { table: string; row: string; column: string; value: string | null }) => {
      const t = findTable(a.table);
      const col = findColumn(t, a.column);
      const row = setCellValue(d, t.id, a.row, col.id, a.value, "mcp");
      return { row: row.id, column: col.name, value: row.cells[col.id]?.value ?? null };
    }),
  );

  server.registerTool(
    "add_column",
    {
      title: "Add a column",
      description: `Adds a column. Kinds: text; formula ({op: domain|first_name|last_name|lower|trim, source: column} or {op: template, template: "{{First name}} {{Last name}}"}); enrichment ({recipe, output, inputs: {recipe input: column}}, see list_enrichments; providers default to the recipe's ready ones, free first); ai ({prompt with {{Column}} placeholders, web_search}, or {preset} from list_enrichments' ai_presets, filled with this table's columns. Some presets have <angle bracket> parts only the user can decide, such as their categories: for those, pass the preset's prompt with them filled in as prompt instead); http ({url with {{Column}} placeholders, method, headers, body, extract: path into the JSON answer}). Columns are referred to by name. auto_run fills new and changed rows by itself; schedule re-runs it hourly, daily or weekly. Adding a column doesn't run it: use run_column.`,
      inputSchema: z.object({
        table: tableArg,
        name: z.string().min(1),
        type: z.enum(["text", "formula", "enrichment", "ai", "http"]),
        formula: z.object({ op: z.enum(["template", "domain", "first_name", "last_name", "lower", "trim"]), source: z.string().optional(), template: z.string().optional() }).optional(),
        enrichment: z
          .object({
            recipe: z.string(),
            output: z.string(),
            inputs: z.record(z.string(), z.string()).describe("Recipe input name -> column name"),
            providers: z.array(z.string()).optional().describe("Waterfall order; default: the recipe's ready providers"),
            min_confidence: z.number().int().min(0).max(100).optional(),
          })
          .optional(),
        ai: z
          .object({
            prompt: z.string().optional(),
            preset: z.string().optional().describe("A preset id from list_enrichments' ai_presets; used when there's no prompt"),
            web_search: z.boolean().optional().describe("Default: true, or the preset's choice"),
            model: z.string().optional(),
            effort: z.enum(["low", "medium", "high"]).optional(),
          })
          .optional(),
        http: z
          .object({
            url: z.string(),
            method: z.enum(["GET", "POST", "PUT", "PATCH", "DELETE"]).default("GET"),
            headers: z.record(z.string(), z.string()).optional(),
            body: z.string().optional(),
            extract: z.string().optional(),
          })
          .optional(),
        auto_run: z.boolean().optional(),
        schedule: z.enum(["hourly", "daily", "weekly"]).optional(),
      }),
      annotations: WRITE,
    },
    handle((a: AddColumnArgs) => {
      const t = findTable(a.table);
      const columns = store.listColumns(t.id);
      const ref = (name: string) => findColumn(t, name, columns).id;
      const extra = { ...(a.auto_run ? { autoRun: true } : {}), ...(a.schedule ? { refresh: a.schedule } : {}) };
      const need = (what: string, example: string) => new ToolError(`a ${a.type} column needs "${what}": ${example}`);
      let config: ColumnConfig;
      switch (a.type) {
        case "text":
          config = { type: "text" };
          break;
        case "formula":
          if (!a.formula) throw need("formula", `{"op": "domain", "source": "Website"}`);
          config = { type: "formula", op: a.formula.op, template: a.formula.template, source: a.formula.source ? ref(a.formula.source) : undefined };
          break;
        case "enrichment": {
          const e = a.enrichment;
          if (!e) throw need("enrichment", `{"recipe": "work_email", "output": "email", "inputs": {"first_name": "First name", "last_name": "Last name", "domain": "Domain"}}`);
          const recipe = RECIPES[e.recipe as RecipeId];
          if (!recipe) throw new ToolError(`no enrichment "${e.recipe}". Enrichments: ${recipeList().map((r) => r.id).join(", ")}`);
          const r = ready();
          const providers = e.providers?.length ? e.providers : recipe.defaultProviders.filter((p) => r.providers.get(p));
          if (!providers.length) {
            throw new ToolError(`no provider for ${recipe.label} has an API key yet (${recipe.defaultProviders.join(", ")}); the user can add one in Settings`);
          }
          config = {
            type: "enrich",
            recipe: recipe.id,
            output: e.output,
            inputs: Object.fromEntries(Object.entries(e.inputs).map(([k, v]) => [k, ref(v)])),
            providers,
            ...(e.min_confidence !== undefined ? { minConfidence: e.min_confidence } : {}),
            ...extra,
          };
          break;
        }
        case "ai": {
          if (!a.ai || (!a.ai.prompt?.trim() && !a.ai.preset)) throw new ToolError(`an ai column needs a prompt or a preset: {"prompt": "What does {{Company}} sell?"} or {"preset": "summarise"}`);
          const preset = a.ai.preset && !a.ai.prompt?.trim() ? AI_PRESETS.find((p) => p.id === a.ai!.preset) : undefined;
          if (a.ai.preset && !a.ai.prompt?.trim() && !preset) throw new ToolError(`no preset "${a.ai.preset}". Presets: ${AI_PRESETS.map((p) => p.id).join(", ")}`);
          config = {
            type: "ai",
            prompt: preset ? fillAiPreset(preset, columns) : a.ai.prompt!,
            webSearch: a.ai.web_search ?? preset?.webSearch ?? true,
            model: a.ai.model,
            effort: a.ai.effort ?? preset?.effort,
            ...extra,
          };
          break;
        }
        case "http":
          if (!a.http) throw need("http", `{"url": "https://api.example.com/companies?domain={{Domain}}", "extract": "data.name"}`);
          config = {
            type: "http",
            method: a.http.method,
            url: a.http.url,
            headers: Object.entries(a.http.headers ?? {}).map(([name, value]) => ({ name, value })),
            body: a.http.body,
            extract: a.http.extract,
            ...extra,
          };
          break;
      }
      const col = createColumn(d, t.id, a.name, JSON.parse(JSON.stringify(config)));
      return describeColumn(col, store.listColumns(t.id), store.listRows(t.id));
    }),
  );

  server.registerTool(
    "run_column",
    {
      title: "Run a column",
      description:
        "Runs an enrichment, ai or http column: on empty cells (default), on every row (all), or only on failed cells (errors), optionally just for some row ids. Waits up to wait_seconds for it to finish and reports how many cells are filled, empty or failed, with a few example errors. This calls outside services and can spend the user's provider credits: confirm with the user before running many rows.",
      inputSchema: z.object({
        table: tableArg,
        column: z.string(),
        mode: z.enum(["empty", "all", "errors"]).default("empty"),
        rows: z.array(z.string()).optional().describe("Only these row ids"),
        wait_seconds: z.number().min(0).max(120).default(30),
      }),
      annotations: { readOnlyHint: false, destructiveHint: false, idempotentHint: false, openWorldHint: true },
    },
    handle(async (a: { table: string; column: string; mode: "empty" | "all" | "errors"; rows?: string[]; wait_seconds: number }) => {
      const t = findTable(a.table);
      const col = findColumn(t, a.column);
      if (col.config.type === "text") throw new ToolError(`${col.name} is a text column: there is nothing to run`);
      if (col.config.type === "ai" && !ready().ai) throw new ToolError("AI columns need an Anthropic API key; the user can add one in Settings");
      let queued: number;
      try {
        ({ queued } = d.runner.run(t.id, col.id, { mode: a.mode, rowIds: a.rows }));
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        throw new ToolError(msg.includes("already running") ? `${col.name} is already running; check run_status` : msg);
      }
      if (a.wait_seconds > 0) {
        let timer: ReturnType<typeof setTimeout> | undefined;
        await Promise.race([d.runner.wait(col.id), new Promise<void>((r) => (timer = setTimeout(r, a.wait_seconds * 1000)))]);
        clearTimeout(timer);
      }
      const status = d.runner.status(col.id);
      const rows = store.listRows(t.id);
      const samples = rows
        .filter((r) => r.cells[col.id]?.status === "error")
        .slice(0, 3)
        .map((r) => ({ row: r.id, error: r.cells[col.id]?.meta?.error ?? "failed" }));
      return {
        column: col.name,
        queued,
        finished: !status.running,
        ...(status.running ? { done: status.done, total: status.total, hint: "still running: call run_status to follow it" } : {}),
        ...counts(col, rows),
        ...(samples.length ? { error_samples: samples } : {}),
      };
    }),
  );

  return server;
}

interface AddColumnArgs {
  table: string;
  name: string;
  type: "text" | "formula" | "enrichment" | "ai" | "http";
  formula?: { op: "template" | "domain" | "first_name" | "last_name" | "lower" | "trim"; source?: string; template?: string };
  enrichment?: { recipe: string; output: string; inputs: Record<string, string>; providers?: string[]; min_confidence?: number };
  ai?: { prompt?: string; preset?: string; web_search?: boolean; model?: string; effort?: "low" | "medium" | "high" };
  http?: { url: string; method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE"; headers?: Record<string, string>; body?: string; extract?: string };
  auto_run?: boolean;
  schedule?: "hourly" | "daily" | "weekly";
}
