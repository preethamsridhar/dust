import { createHash, timingSafeEqual } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { serveStatic } from "@hono/node-server/serve-static";
import { parseCsv, recipeList, sniffDelimiter, toCsv, type Cell, type Column, type TableEvent } from "@dust/core";
import { Hono, type Context } from "hono";
import { bodyLimit } from "hono/body-limit";
import { streamSSE } from "hono/streaming";
import { PushRequestError, type CrmPusher, type PushRequest } from "./crm.ts";
import type { Store } from "./db.ts";
import { HOOK_MAX_BYTES, HookError, type InboundHooks } from "./hooks.ts";
import type { EventBus, Runner, RunMode } from "./runner.ts";
import type { Scheduler } from "./scheduler.ts";
import type { Settings } from "./settings.ts";
import { validateColumnConfig } from "./validate.ts";

export interface AppDeps {
  store: Store;
  settings: Settings;
  runner: Runner;
  bus: EventBus;
  /** Scheduled re-runs; without it, refresh schedules are saved but never fire. */
  scheduler?: Scheduler;
  /** Pushes rows to HubSpot. */
  crm?: CrmPusher;
  /** Signed inbound webhook per table (POST /hooks/<id>). */
  hooks?: InboundHooks;
  /** When set, every /api call needs `Authorization: Bearer <token>`. */
  token?: string;
  /** Built web app to serve at /, if present. */
  webDir?: string;
}

const MAX_ROWS = 50_000;

const sha = (s: string) => createHash("sha256").update(s).digest();
/** Constant-time comparison so the token can't be guessed byte by byte. */
const safeEqual = (a: string, b: string) => timingSafeEqual(sha(a), sha(b));

class HttpError extends Error {
  constructor(
    readonly status: 400 | 404 | 409 | 502,
    message: string,
  ) {
    super(message);
  }
}

export function createApp(d: AppDeps) {
  const app = new Hono();
  const api = new Hono();

  app.onError((err, c) => {
    if (err instanceof HttpError || err instanceof HookError) return c.json({ error: err.message }, err.status);
    console.error(err);
    return c.json({ error: "internal error" }, 500);
  });

  api.use("*", async (c, next) => {
    if (d.token && !safeEqual(c.req.header("authorization") ?? "", `Bearer ${d.token}`)) {
      return c.json({ error: "unauthorized" }, 401);
    }
    await next();
  });

  const body = async <T>(c: Context): Promise<T> => {
    try {
      return (await c.req.json()) as T;
    } catch {
      throw new HttpError(400, "body must be JSON");
    }
  };
  const table = (id: string) => {
    const t = d.store.getTable(id);
    if (!t) throw new HttpError(404, "table not found");
    return t;
  };
  const reload = (tableId: string, reason: string) => d.bus.emit(tableId, { type: "reload", reason });
  const bad = (fn: () => unknown) => {
    try {
      return fn();
    } catch (err) {
      if (err instanceof HttpError) throw err;
      throw new HttpError(400, err instanceof Error ? err.message : String(err));
    }
  };

  api.get("/health", (c) => c.json({ ok: true }));

  api.get("/meta", (c) => c.json({ recipes: recipeList(), ...d.settings.describe(), auth: Boolean(d.token) }));

  // ------------------------------------------------------------ settings

  api.get("/settings", (c) => c.json(d.settings.describe()));
  api.put("/settings", async (c) => {
    const patch = await body<Parameters<Settings["update"]>[0]>(c);
    bad(() => d.settings.update(patch));
    return c.json(d.settings.describe());
  });

  // ------------------------------------------------------------ signals

  api.get("/signals", (c) => {
    const limit = Number(c.req.query("limit") ?? 100);
    return c.json(d.store.listSignals({ tableId: c.req.query("tableId") || undefined, limit: Number.isFinite(limit) ? limit : 100 }));
  });

  // ------------------------------------------------------------ tables

  api.get("/tables", (c) => c.json(d.store.listTables()));

  api.post("/tables", async (c) => {
    const { name } = await body<{ name?: string }>(c);
    const t = d.store.createTable(name?.trim() || "Untitled table");
    for (const n of ["First name", "Last name", "Company domain"]) d.store.addColumn(t.id, n, { type: "text" });
    d.store.addRows(t.id, [{}]);
    return c.json(t, 201);
  });

  api.post("/tables/import", bodyLimit({ maxSize: 25 * 1024 * 1024 }), async (c) => {
    const text = await c.req.text();
    const rows = parseCsv(text, sniffDelimiter(text));
    if (rows.length < 1) throw new HttpError(400, "the file is empty");
    const [header, ...data] = rows as [string[], ...string[][]];
    if (data.length > MAX_ROWS) throw new HttpError(400, `too many rows (max ${MAX_ROWS})`);
    const name = c.req.query("name")?.trim() || "Imported table";
    const t = d.store.createTable(name);
    const seen = new Map<string, number>();
    const cols = header.map((h, i) => {
      let n = h.trim() || `Column ${i + 1}`;
      const k = n.toLowerCase();
      const count = seen.get(k) ?? 0;
      seen.set(k, count + 1);
      if (count) n = `${n} (${count + 1})`;
      return d.store.addColumn(t.id, n, { type: "text" });
    });
    d.store.addRows(
      t.id,
      data.map((r) => {
        const cells: Record<string, Cell> = {};
        cols.forEach((col, i) => {
          const v = r[i]?.trim();
          if (v) cells[col.id] = { value: v, status: "done" };
        });
        return cells;
      }),
    );
    return c.json({ ...t, rowCount: data.length }, 201);
  });

  api.get("/tables/:id", (c) => {
    const t = table(c.req.param("id"));
    const columns = d.store.listColumns(t.id);
    const runs = Object.fromEntries(columns.map((col) => [col.id, d.runner.status(col.id)]));
    return c.json({ table: t, columns, rows: d.store.listRows(t.id), runs, refresh: d.scheduler?.info(t.id) ?? {} });
  });

  api.patch("/tables/:id", async (c) => {
    const t = table(c.req.param("id"));
    const { name } = await body<{ name?: string }>(c);
    if (!name?.trim()) throw new HttpError(400, "name is empty");
    d.store.renameTable(t.id, name.trim());
    reload(t.id, "table renamed");
    return c.json({ ...t, name: name.trim() });
  });

  api.delete("/tables/:id", (c) => {
    const t = table(c.req.param("id"));
    for (const col of d.store.listColumns(t.id)) d.runner.stop(col.id);
    d.store.deleteTable(t.id);
    return c.body(null, 204);
  });

  api.get("/tables/:id/export.csv", (c) => {
    const t = table(c.req.param("id"));
    const columns = d.store.listColumns(t.id);
    const rows = d.store.listRows(t.id);
    const csv = toCsv([columns.map((col) => col.name), ...rows.map((r) => columns.map((col) => r.cells[col.id]?.value ?? ""))]);
    const file = t.name.replace(/[^\w.-]+/g, "_").slice(0, 80) || "table";
    return c.body(csv, 200, {
      "Content-Type": "text/csv; charset=utf-8",
      "Content-Disposition": `attachment; filename="${file}.csv"`,
    });
  });

  api.get("/tables/:id/events", (c) => {
    const t = table(c.req.param("id"));
    return streamSSE(c, async (stream) => {
      const pending: TableEvent[] = [];
      let wake: (() => void) | undefined;
      const unsubscribe = d.bus.subscribe(t.id, (e) => {
        pending.push(e);
        wake?.();
      });
      stream.onAbort(() => {
        unsubscribe();
        wake?.();
      });
      await stream.writeSSE({ event: "ready", data: "{}" });
      while (!stream.aborted) {
        if (!pending.length) {
          // Wait for an event or send a keep-alive every 20s.
          await Promise.race([new Promise<void>((r) => (wake = r)), stream.sleep(20_000)]);
          wake = undefined;
          if (!pending.length) {
            await stream.writeSSE({ event: "ping", data: "{}" });
            continue;
          }
        }
        // Batch everything that piled up into one message.
        const batch = pending.splice(0, pending.length);
        await stream.writeSSE({ event: "events", data: JSON.stringify(batch) });
      }
      unsubscribe();
    });
  });

  // ------------------------------------------------------------ rows

  api.post("/tables/:id/rows", async (c) => {
    const t = table(c.req.param("id"));
    const { count = 1, values } = await body<{ count?: number; values?: Record<string, unknown> }>(c);
    const n = Math.max(1, Math.min(1000, Math.floor(count)));
    // Keys may be column ids or names (any case), so scripts and webhooks can post readable JSON.
    const columns = d.store.listColumns(t.id);
    const byKey = new Map<string, Column>();
    for (const col of columns) byKey.set(col.name.toLowerCase(), col);
    for (const col of columns) byKey.set(col.id, col);
    const cells: Record<string, Cell> = {};
    for (const [key, raw] of Object.entries(values ?? {})) {
      const col = byKey.get(key) ?? byKey.get(key.toLowerCase());
      if (!col) throw new HttpError(400, `unknown column: ${key}`);
      if (col.config.type === "formula") throw new HttpError(400, `${col.name} is a formula and is computed`);
      const v = raw === null || raw === undefined ? "" : String(raw);
      if (v.trim()) cells[col.id] = { value: v, status: "done" };
    }
    const rows = d.store.addRows(t.id, Array.from({ length: n }, () => structuredClone(cells)));
    d.runner.recomputeFormulas(t.id, rows.map((r) => r.id));
    d.runner.autoRun(t.id, rows.map((r) => r.id));
    reload(t.id, "rows added");
    return c.json(rows.map((r) => d.store.getRow(r.id)), 201);
  });

  api.delete("/tables/:id/rows", async (c) => {
    const t = table(c.req.param("id"));
    const { ids } = await body<{ ids?: string[] }>(c);
    if (!Array.isArray(ids) || !ids.length) throw new HttpError(400, "ids is required");
    d.store.deleteRows(t.id, ids);
    reload(t.id, "rows deleted");
    return c.body(null, 204);
  });

  api.patch("/tables/:id/rows/:rowId", async (c) => {
    const t = table(c.req.param("id"));
    const row = d.store.getRow(c.req.param("rowId"));
    if (!row || row.tableId !== t.id) throw new HttpError(404, "row not found");
    const { columnId, value } = await body<{ columnId?: string; value?: string | null }>(c);
    const col = columnId ? d.store.getColumn(columnId) : undefined;
    if (!col || col.tableId !== t.id) throw new HttpError(404, "column not found");
    if (col.config.type === "formula") throw new HttpError(400, "formula cells are computed");
    const v = value?.trim() ? value : null;
    // Hand-editing an enriched cell overrides it; keep a note of where it came from.
    const cell: Cell = { value: v, status: v ? "done" : col.config.type === "text" ? "empty" : "idle", meta: col.config.type === "text" ? undefined : { provider: "manual", updatedAt: new Date().toISOString() } };
    d.store.setCell(row.id, col.id, cell);
    d.bus.emit(t.id, { type: "cell", rowId: row.id, columnId: col.id, cell });
    const changed = d.runner.recomputeFormulas(t.id, [row.id]);
    changed.add(col.id);
    d.runner.autoRun(t.id, [row.id], changed);
    return c.json(d.store.getRow(row.id));
  });

  // ------------------------------------------------------------ columns

  api.post("/tables/:id/columns", async (c) => {
    const t = table(c.req.param("id"));
    const { name, config } = await body<{ name?: string; config?: unknown }>(c);
    if (!name?.trim()) throw new HttpError(400, "name is empty");
    const columns = d.store.listColumns(t.id);
    if (columns.some((col) => col.name.toLowerCase() === name.trim().toLowerCase())) {
      throw new HttpError(409, "a column with that name already exists");
    }
    const cfg = bad(() => validateColumnConfig(config ?? { type: "text" }, columns)) as ReturnType<typeof validateColumnConfig>;
    const col = d.store.addColumn(t.id, name.trim(), cfg);
    if ("refresh" in cfg && cfg.refresh) d.scheduler?.reset(col.id);
    if (cfg.type === "formula") d.runner.recomputeFormulas(t.id);
    reload(t.id, "column added");
    return c.json(col, 201);
  });

  api.patch("/tables/:id/columns/:colId", async (c) => {
    const t = table(c.req.param("id"));
    const col = d.store.getColumn(c.req.param("colId"));
    if (!col || col.tableId !== t.id) throw new HttpError(404, "column not found");
    const { name, config } = await body<{ name?: string; config?: unknown }>(c);
    const others = d.store.listColumns(t.id).filter((x) => x.id !== col.id);
    if (name !== undefined) {
      if (!name.trim()) throw new HttpError(400, "name is empty");
      if (others.some((x) => x.name.toLowerCase() === name.trim().toLowerCase())) {
        throw new HttpError(409, "a column with that name already exists");
      }
    }
    const cfg = config === undefined ? undefined : (bad(() => validateColumnConfig(config, others)) as ReturnType<typeof validateColumnConfig>);
    d.store.updateColumn(col.id, { name: name?.trim(), config: cfg });
    const refreshOf = (x: unknown) => (x && typeof x === "object" && "refresh" in x ? (x as { refresh?: string }).refresh : undefined);
    // A schedule turned on or changed counts from now, so it doesn't fire straight away.
    if (cfg && refreshOf(cfg) && refreshOf(cfg) !== refreshOf(col.config)) d.scheduler?.reset(col.id);
    reload(t.id, "column changed");
    if (cfg?.type === "formula" || name !== undefined) d.runner.recomputeFormulas(t.id);
    return c.json(d.store.getColumn(col.id));
  });

  api.delete("/tables/:id/columns/:colId", (c) => {
    const t = table(c.req.param("id"));
    const col = d.store.getColumn(c.req.param("colId"));
    if (!col || col.tableId !== t.id) throw new HttpError(404, "column not found");
    const users = d.store
      .listColumns(t.id)
      .filter((x) => x.id !== col.id && JSON.stringify(x.config).includes(`"${col.id}"`))
      .map((x) => x.name);
    if (users.length) throw new HttpError(409, `used by: ${users.join(", ")}`);
    d.runner.stop(col.id);
    d.store.deleteColumn(t.id, col.id);
    reload(t.id, "column deleted");
    return c.body(null, 204);
  });

  // Try an HTTP column's request on one row before saving it. Never stores anything.
  api.post("/tables/:id/http-preview", async (c) => {
    const t = table(c.req.param("id"));
    const { config } = await body<{ config?: unknown }>(c);
    const cfg = bad(() => validateColumnConfig(config, d.store.listColumns(t.id))) as ReturnType<typeof validateColumnConfig>;
    if (cfg.type !== "http") throw new HttpError(400, "not an HTTP request config");
    return c.json(await d.runner.previewHttp(t.id, cfg));
  });

  api.post("/tables/:id/columns/:colId/run", async (c) => {
    const t = table(c.req.param("id"));
    const raw = await c.req.text();
    let opts: { mode?: RunMode; rowIds?: string[] } = {};
    try {
      if (raw) opts = JSON.parse(raw) as typeof opts;
    } catch {
      throw new HttpError(400, "body must be JSON");
    }
    const mode = (["empty", "all", "errors"] as const).find((m) => m === opts.mode) ?? "empty";
    let result: { queued: number };
    try {
      result = d.runner.run(t.id, c.req.param("colId"), { mode, rowIds: opts.rowIds });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      throw new HttpError(msg.includes("already running") ? 409 : msg.includes("not found") ? 404 : 400, msg);
    }
    return c.json(result, 202);
  });

  api.post("/tables/:id/columns/:colId/refresh", (c) => {
    const t = table(c.req.param("id"));
    const col = d.store.getColumn(c.req.param("colId"));
    if (!col || col.tableId !== t.id) throw new HttpError(404, "column not found");
    if (!d.scheduler) throw new HttpError(400, "scheduled re-runs are off on this server");
    if (d.runner.status(col.id).running) throw new HttpError(409, "this column is already running");
    const result = bad(() => d.scheduler!.runNow(col.id)) as { queued: number };
    return c.json(result, 202);
  });

  api.post("/tables/:id/columns/:colId/stop", (c) => {
    table(c.req.param("id"));
    d.runner.stop(c.req.param("colId"));
    return c.json({ stopped: true });
  });

  api.post("/tables/:id/run-all", (c) => {
    const t = table(c.req.param("id"));
    void d.runner.runAll(t.id);
    return c.json({ started: true }, 202);
  });

  // ------------------------------------------------------------ CRM push (HubSpot)

  const crm = () => {
    if (!d.crm) throw new HttpError(400, "CRM push is off on this server");
    return d.crm;
  };
  const crmCall = async <T>(fn: () => Promise<T>): Promise<T> => {
    try {
      return await fn();
    } catch (err) {
      if (err instanceof PushRequestError) throw new HttpError(err.status, err.message);
      // The CRM said no (bad key, missing permission, outage): not the browser's fault.
      throw new HttpError(502, err instanceof Error ? err.message : String(err));
    }
  };
  const target = (c: Context) => {
    try {
      return crm().resolve(c.req.param("crm") ?? "", c.req.param("object") ?? "");
    } catch (err) {
      throw new HttpError(400, err instanceof Error ? err.message : String(err));
    }
  };

  api.get("/crm/:crm/properties/:object", async (c) => {
    const { crm: id, object } = target(c);
    return c.json({ properties: await crmCall(() => crm().listProperties(id, object)) });
  });

  api.get("/tables/:id/crm/:crm/:object", (c) => {
    const t = table(c.req.param("id"));
    const { crm: id, object } = target(c);
    return c.json(crm().config(t.id, id, object));
  });

  api.post("/tables/:id/crm/:crm/:object/push", async (c) => {
    const t = table(c.req.param("id"));
    const { crm: id, object } = target(c);
    const req = await body<PushRequest>(c);
    if (req.rowIds !== undefined && (!Array.isArray(req.rowIds) || req.rowIds.some((r) => typeof r !== "string"))) {
      throw new HttpError(400, "rowIds must be a list of row ids");
    }
    const { push } = await crmCall(() => crm().start(t.id, id, object, req));
    return c.json(push, 202);
  });

  api.get("/crm/pushes/:pushId", (c) => {
    const push = crm().getPush(c.req.param("pushId"));
    if (!push) throw new HttpError(404, "push not found");
    return c.json(push);
  });

  // ------------------------------------------------------------ inbound webhook

  const hooks = () => {
    if (!d.hooks) throw new HttpError(400, "inbound webhooks are off on this server");
    return d.hooks;
  };
  const hookOpts = async (c: Context) => {
    const raw = await c.req.text();
    let o: { matchColumnId?: unknown; addColumns?: unknown };
    try {
      o = raw.trim() ? (JSON.parse(raw) as typeof o) : {};
    } catch {
      throw new HttpError(400, "body must be JSON");
    }
    if (o.matchColumnId !== undefined && o.matchColumnId !== null && typeof o.matchColumnId !== "string") throw new HttpError(400, "matchColumnId must be a column id or null");
    if (o.addColumns !== undefined && typeof o.addColumns !== "boolean") throw new HttpError(400, "addColumns must be true or false");
    return o as { matchColumnId?: string | null; addColumns?: boolean };
  };

  api.get("/tables/:id/hook", (c) => c.json(hooks().describe(table(c.req.param("id")).id)));
  api.post("/tables/:id/hook", async (c) => {
    const t = table(c.req.param("id"));
    const opts = await hookOpts(c);
    const { created, ...info } = hooks().enable(t.id, opts);
    return c.json(info, created ? 201 : 200);
  });
  api.patch("/tables/:id/hook", async (c) => {
    const t = table(c.req.param("id"));
    return c.json(hooks().update(t.id, await hookOpts(c)));
  });
  api.post("/tables/:id/hook/rotate", (c) => c.json(hooks().rotate(table(c.req.param("id")).id)));
  api.delete("/tables/:id/hook", (c) => {
    hooks().disable(table(c.req.param("id")).id);
    return c.body(null, 204);
  });

  app.route("/api", api);

  // Outside /api: the hook's own secret is the auth, so senders never hold DUST_TOKEN.
  app.post(
    "/hooks/:hookId",
    // Stops reading at 1 MB, chunked bodies included.
    bodyLimit({
      maxSize: HOOK_MAX_BYTES,
      onError: (c) => {
        hooks().refuse(hooks().find(c.req.param("hookId") ?? ""), 413, "body over 1 MB", c.req.header("x-dust-delivery"));
        return c.json({ error: "body over 1 MB; send fewer rows per request" }, 413);
      },
    }),
    async (c) => {
    const h = hooks().find(c.req.param("hookId"));
    const deliveryId = c.req.header("x-dust-delivery");
    const buf = await c.req.arrayBuffer();
    const raw = new TextDecoder().decode(buf);
    const result = hooks().deliver(h, raw, {
      signature: c.req.header("x-dust-signature"),
      secret: c.req.header("x-dust-secret"),
      deliveryId,
    });
    return c.json(result, "duplicate" in result ? 200 : 202);
  },
  );

  // ------------------------------------------------------------ web app

  if (d.webDir && existsSync(join(d.webDir, "index.html"))) {
    const indexHtml = readFileSync(join(d.webDir, "index.html"), "utf8");
    app.use("/*", serveStatic({ root: d.webDir }));
    app.get("*", (c) => (c.req.path.startsWith("/api/") ? c.json({ error: "not found" }, 404) : c.html(indexHtml)));
  }

  return app;
}
