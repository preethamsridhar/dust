// Runs enrichment and AI columns over rows in the background and streams
// every cell change to connected browsers through the event bus.

import { lookup as dnsLookup, resolveMx as dnsResolveMx } from "node:dns/promises";
import {
  RECIPES,
  createLimiter,
  httpRefs,
  isRunnable,
  mergeRefresh,
  signalFires,
  runHttpRequest,
  evaluateFormula,
  renderTemplate,
  rowValuesByName,
  runWaterfall,
  templateRefs,
  type Cell,
  type Column,
  type Limiter,
  type ProviderContext,
  type Row,
  type TableEvent,
} from "@dust/core";
import type { Researcher } from "./ai.ts";
import type { Store } from "./db.ts";
import type { Settings } from "./settings.ts";

type Listener = (event: TableEvent) => void;

export class EventBus {
  private listeners = new Map<string, Set<Listener>>();

  subscribe(tableId: string, fn: Listener): () => void {
    const set = this.listeners.get(tableId) ?? new Set();
    set.add(fn);
    this.listeners.set(tableId, set);
    return () => set.delete(fn);
  }

  emit(tableId: string, event: TableEvent) {
    for (const fn of this.listeners.get(tableId) ?? []) fn(event);
  }
}

export type RunMode = "empty" | "all" | "errors";

interface Job {
  /** How many auto-run hops led to this run; stops runaway chains between columns. */
  depth: number;
  rowIds: string[];
  /** A scheduled re-run: skip the cache, record changes, keep old values on failure. */
  refresh: boolean;
  abort: AbortController;
  total: number;
  done: number;
  promise: Promise<void>;
}

export interface RunnerOptions {
  store: Store;
  settings: Settings;
  bus: EventBus;
  makeResearcher: (apiKey: string | undefined) => Researcher;
  fetch?: typeof fetch;
  resolveMx?: ProviderContext["resolveMx"];
  resolveHost?: ProviderContext["resolveHost"];
  /** How long a provider answer is reused before it's fetched again. */
  cacheTtlMs?: number;
  /** Rows processed at once per column. */
  concurrency?: number;
  limiter?: Limiter;
  /** A scheduled re-run produced a change that matched the column's signal rule. */
  onSignal?: (s: { tableId: string; columnId: string; rowId: string; previous: string; value: string; at: string }) => void;
}

const DAY = 24 * 60 * 60 * 1000;

const MAX_CHAIN_DEPTH = 5;

/** Column ids an enrichment or AI column reads from. */
export function dependencies(column: Column, columns: Column[]): string[] {
  const cfg = column.config;
  if (cfg.type === "enrich") return Object.values(cfg.inputs);
  if (cfg.type === "ai" || cfg.type === "http") {
    const byName = new Map(columns.map((c) => [c.name.toLowerCase(), c.id]));
    return (cfg.type === "ai" ? templateRefs(cfg.prompt) : httpRefs(cfg).columns)
      .map((n) => byName.get(n.toLowerCase()))
      .filter((id): id is string => Boolean(id));
  }
  return [];
}

/** True when a row has what the column needs, so running it won't just say "missing input". */
export function ready(column: Column, columns: Column[], row: Row): boolean {
  const has = (id: string | undefined) => Boolean(id && row.cells[id]?.value?.trim());
  const cfg = column.config;
  if (cfg.type === "enrich") return RECIPES[cfg.recipe].inputs.every((i) => !i.required || has(cfg.inputs[i.name]));
  if (cfg.type === "http") return dependencies(column, columns).every(has);
  if (cfg.type === "ai") {
    const deps = dependencies(column, columns);
    return deps.length ? deps.every(has) : Object.values(row.cells).some((c) => c.value?.trim());
  }
  return false;
}

export class Runner {
  private jobs = new Map<string, Job>();
  /** Rows waiting for a column that was busy when they asked to run. */
  private pending = new Map<string, { tableId: string; rowIds: Set<string>; depth: number }>();
  private limiter: Limiter;

  constructor(private o: RunnerOptions) {
    // Paid APIs rate-limit per key; keep a few calls in flight per provider.
    this.limiter = o.limiter ?? createLimiter(
        // Dropcontact holds a slot while it polls, and allows 60 requests a second; Lusha plans allow ~40 a minute.
        { hunter: 3, apollo: 3, pdl: 5, website: 8, ai: 4, http: 4, dropcontact: 10, lusha: 2, builtwith: 4 },
        4,
      );
  }

  status(columnId: string) {
    const j = this.jobs.get(columnId);
    return j ? { running: true, done: j.done, total: j.total } : { running: false, done: 0, total: 0 };
  }

  /** Waits for a column's current run, if any (used by tests and run-all). */
  async wait(columnId: string) {
    // A finishing run can start a follow-up run of queued rows; wait for those too.
    for (let job = this.jobs.get(columnId); job; job = this.jobs.get(columnId)) await job.promise;
  }

  /**
   * Starts auto-run columns for rows that were just added (`changed` omitted) or
   * whose cells in `changed` columns just changed. Only columns with autoRun on,
   * only rows that have the inputs, and never over a value typed in by hand.
   */
  autoRun(tableId: string, rowIds: string[], changed?: Set<string>, depth = 0) {
    if (!rowIds.length || depth > MAX_CHAIN_DEPTH) return;
    const columns = this.o.store.listColumns(tableId);
    const auto = columns.filter((c) => isRunnable(c.config.type) && "autoRun" in c.config && c.config.autoRun);
    if (!auto.length) return;
    const rows = rowIds.map((id) => this.o.store.getRow(id)).filter((r): r is Row => Boolean(r));
    for (const col of auto) {
      const deps = dependencies(col, columns);
      if (changed && !deps.some((d) => changed.has(d))) continue;
      const ids = rows
        .filter((r) => {
          const cell = r.cells[col.id];
          if (cell?.meta?.provider === "manual" && cell.value) return false;
          if (!ready(col, columns, r)) return false;
          // New rows: only fill what's empty. Changed inputs: the old answer is stale.
          return changed ? true : !cell?.value && cell?.status !== "queued" && cell?.status !== "running";
        })
        .map((r) => r.id);
      if (ids.length) this.schedule(tableId, col.id, ids, depth);
    }
  }

  /** Runs an HTTP config on the first row that has its inputs, without saving anything. */
  async previewHttp(tableId: string, cfg: Extract<Column["config"], { type: "http" }>) {
    const columns = this.o.store.listColumns(tableId);
    const fake = { id: "preview", tableId, name: "preview", position: 0, type: "http", config: cfg } as Column;
    const rows = this.o.store.listRows(tableId);
    const index = rows.findIndex((r) => ready(fake, columns, r));
    const row = rows[index];
    if (!row) return { error: "No row has all the columns this request uses yet." };
    try {
      const res = await runHttpRequest(cfg, rowValuesByName(columns, row), {
        fetch: this.o.fetch ?? fetch,
        resolveHost: this.o.resolveHost ?? (async (h) => (await dnsLookup(h, { all: true })).map((a) => a.address)),
        secret: (name) => this.o.settings.secret(name),
        retries: 0,
        timeoutMs: 10_000,
      });
      return { ...res, rowLabel: `Row ${index + 1}` };
    } catch (err) {
      return { error: err instanceof Error ? err.message : String(err), rowLabel: `Row ${index + 1}` };
    }
  }

  private schedule(tableId: string, columnId: string, rowIds: string[], depth: number) {
    if (this.jobs.has(columnId)) {
      const p = this.pending.get(columnId) ?? { tableId, rowIds: new Set<string>(), depth };
      for (const id of rowIds) p.rowIds.add(id);
      p.depth = Math.max(p.depth, depth);
      this.pending.set(columnId, p);
      return;
    }
    this.run(tableId, columnId, { mode: "all", rowIds, depth });
  }

  stop(columnId: string) {
    this.jobs.get(columnId)?.abort.abort();
  }

  private setCell(tableId: string, rowId: string, columnId: string, cell: Cell) {
    this.o.store.setCell(rowId, columnId, cell);
    this.o.bus.emit(tableId, { type: "cell", rowId, columnId, cell });
  }

  /** Recomputes formula columns for the given rows (all rows by default). */
  recomputeFormulas(tableId: string, rowIds?: string[]): Set<string> {
    const changed = new Set<string>();
    const columns = this.o.store.listColumns(tableId);
    const formulas = columns.filter((c) => c.config.type === "formula");
    if (!formulas.length) return changed;
    const rows = rowIds
      ? rowIds.map((id) => this.o.store.getRow(id)).filter((r): r is Row => Boolean(r))
      : this.o.store.listRows(tableId);
    for (const row of rows) {
      for (const col of formulas) {
        if (col.config.type !== "formula") continue;
        const value = evaluateFormula(col.config, columns, row) || null;
        const prev = row.cells[col.id];
        if (prev?.value === value) continue;
        const cell: Cell = { value, status: value ? "done" : "empty" };
        row.cells[col.id] = cell; // later formulas in this row can read it
        this.setCell(tableId, row.id, col.id, cell);
        changed.add(col.id);
      }
    }
    return changed;
  }

  /** Starts a run in the background; returns how many rows were queued. */
  run(
    tableId: string,
    columnId: string,
    opts: { mode?: RunMode; rowIds?: string[]; depth?: number; refresh?: boolean } = {},
  ): { queued: number } {
    const column = this.o.store.getColumn(columnId);
    if (!column || column.tableId !== tableId) throw new Error("column not found");
    if (column.config.type === "text") throw new Error("text columns have nothing to run");
    if (column.config.type === "formula") {
      this.recomputeFormulas(tableId, opts.rowIds);
      return { queued: 0 };
    }
    if (this.jobs.has(columnId)) throw new Error("this column is already running");

    const mode = opts.mode ?? "empty";
    const wanted = opts.rowIds ? new Set(opts.rowIds) : null;
    const rows = this.o.store.listRows(tableId).filter((r) => {
      if (wanted && !wanted.has(r.id)) return false;
      const cell = r.cells[columnId];
      if (mode === "all") return true;
      if (mode === "errors") return cell?.status === "error";
      return !cell || cell.status === "idle" || cell.status === "error" || cell.status === "queued";
    });
    if (!rows.length) return { queued: 0 };

    for (const r of rows) this.setCell(tableId, r.id, columnId, { ...r.cells[columnId], value: r.cells[columnId]?.value ?? null, status: "queued" });

    const abort = new AbortController();
    const job: Job = { abort, refresh: opts.refresh === true, depth: opts.depth ?? 0, rowIds: rows.map((r) => r.id), total: rows.length, done: 0, promise: Promise.resolve() };
    const before = new Map(rows.map((r) => [r.id, r.cells[columnId]?.value ?? null]));
    this.jobs.set(columnId, job);
    this.o.bus.emit(tableId, { type: "run", columnId, done: 0, total: job.total, running: true });

    job.promise = this.process(tableId, column, rows.map((r) => r.id), job)
      .catch((err: unknown) => {
        // Never let a run take the server down; put any cell left mid-flight back to idle.
        console.error(`run of column ${columnId} failed:`, err);
        for (const r of this.o.store.listRows(tableId)) {
          const c = r.cells[columnId];
          if (c?.status === "queued" || c?.status === "running") this.setCell(tableId, r.id, columnId, { ...c, status: "idle" });
        }
      })
      .finally(() => {
        this.jobs.delete(columnId);
        this.o.bus.emit(tableId, { type: "run", columnId, done: job.done, total: job.total, running: false });
        if (abort.signal.aborted) {
          this.pending.delete(columnId); // a stop cancels what was waiting too
          return;
        }
        // Rows that asked while this run was busy go next.
        const waiting = this.pending.get(columnId);
        if (waiting) {
          this.pending.delete(columnId);
          try {
            this.run(waiting.tableId, columnId, { mode: "all", rowIds: [...waiting.rowIds], depth: waiting.depth });
          } catch (err) {
            console.error(`queued auto-run of column ${columnId} failed:`, err);
          }
        }
        // Columns that read this one can now run for the rows whose value changed.
        const changedRows = job.rowIds.filter((id) => (this.o.store.getRow(id)?.cells[columnId]?.value ?? null) !== before.get(id));
        if (changedRows.length) {
          const formulas = this.recomputeFormulas(tableId, changedRows);
          this.autoRun(tableId, changedRows, new Set([columnId, ...formulas]), job.depth + 1);
        }
      });
    return { queued: rows.length };
  }

  /** Runs every enrichment, AI and HTTP column left to right, each on its empty cells. */
  async runAll(tableId: string) {
    for (const col of this.o.store.listColumns(tableId)) {
      if (col.config.type === "formula") this.recomputeFormulas(tableId);
      if (!isRunnable(col.config.type)) continue;
      try {
        this.run(tableId, col.id, { mode: "empty" });
      } catch {
        // already running: just wait for it below
      }
      await this.wait(col.id);
    }
  }

  private async process(tableId: string, column: Column, rowIds: string[], job: Job) {
    const queue = [...rowIds];
    let researcher: Researcher | undefined;
    if (column.config.type === "ai") {
      try {
        researcher = this.o.makeResearcher(this.o.settings.anthropicKey());
      } catch (err) {
        // No usable credentials: fail every queued cell with a fix-it message.
        const detail = err instanceof Error ? err.message : String(err);
        const error = `No Anthropic API key: add one in Settings or set ANTHROPIC_API_KEY (${detail})`;
        const updatedAt = new Date().toISOString();
        for (const id of rowIds) {
          const cell: Cell = { value: null, status: "error", meta: { error, updatedAt } };
          this.logRun(id, column.id, cell, job.refresh ? "refresh" : "run", 0);
          const old = this.o.store.getRow(id)?.cells[column.id];
          this.setCell(tableId, id, column.id, job.refresh ? mergeRefresh(old, cell, updatedAt) : cell);
          job.done++;
        }
        return;
      }
    }
    const worker = async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        if (job.abort.signal.aborted) {
          this.restore(tableId, id, column.id, this.o.store.getRow(id)?.cells[column.id]);
          continue;
        }
        await this.processRow(tableId, column, id, job, researcher);
        job.done++;
        this.o.bus.emit(tableId, { type: "run", columnId: column.id, done: job.done, total: job.total, running: true });
      }
    };
    const n = Math.min(this.o.concurrency ?? 8, rowIds.length);
    await Promise.all(Array.from({ length: n }, worker));
  }

  /** Keeps a finished run in the cell's history (see Store.logCellRun). */
  private logRun(rowId: string, columnId: string, cell: Cell, kind: "run" | "refresh", ms: number) {
    const m = cell.meta ?? {};
    this.o.store.logCellRun(rowId, columnId, {
      at: m.updatedAt ?? new Date().toISOString(),
      kind,
      status: cell.status,
      value: cell.value,
      provider: m.provider,
      credits: m.credits || undefined,
      error: m.error,
      ms,
    });
  }

  /** A stopped cell goes back to what it held before the run. */
  private restore(tableId: string, rowId: string, columnId: string, cell: Cell | undefined) {
    this.setCell(tableId, rowId, columnId, cell?.value ? { ...cell, status: "done" } : { value: null, status: "idle" });
  }

  private async processRow(tableId: string, column: Column, rowId: string, job: Job, researcher?: Researcher) {
    // Re-read the row and columns: earlier columns may have filled inputs meanwhile.
    const row = this.o.store.getRow(rowId);
    if (!row) return;
    const signal = job.abort.signal;
    const old = row.cells[column.id];
    const columns = this.o.store.listColumns(tableId);
    this.setCell(tableId, rowId, column.id, { ...old, value: old?.value ?? null, status: "running" });
    const updatedAt = new Date().toISOString();
    const started = performance.now();
    // A scheduled re-run merges with the value already there (see mergeRefresh).
    const put = (cell: Cell) => {
      this.logRun(rowId, column.id, cell, job.refresh ? "refresh" : "run", Math.round(performance.now() - started));
      if (!job.refresh) return this.setCell(tableId, rowId, column.id, cell);
      const merged = mergeRefresh(old, cell, updatedAt);
      const rule = "signal" in column.config ? column.config.signal : undefined;
      const changedNow = merged.meta?.changedAt === updatedAt && merged.value;
      if (rule && changedNow && signalFires(rule, merged.meta?.previous ?? "", merged.value!)) {
        merged.meta = { ...merged.meta, signalAt: updatedAt };
        this.setCell(tableId, rowId, column.id, merged);
        this.o.onSignal?.({ tableId, columnId: column.id, rowId, previous: merged.meta.previous ?? "", value: merged.value!, at: updatedAt });
        return;
      }
      this.setCell(tableId, rowId, column.id, merged);
    };

    try {
      if (column.config.type === "enrich") {
        const cfg = column.config;
        const input: Record<string, string> = {};
        for (const [name, colId] of Object.entries(cfg.inputs)) input[name] = row.cells[colId]?.value ?? "";
        const res = await runWaterfall({
          recipe: cfg.recipe,
          output: cfg.output,
          input,
          providers: cfg.providers,
          minConfidence: cfg.minConfidence,
          ctx: {
            fetch: this.o.fetch ?? fetch,
            keys: this.o.settings.providerKeys(),
            resolveMx: this.o.resolveMx ?? dnsResolveMx,
            resolveHost: this.o.resolveHost ?? (async (h) => (await dnsLookup(h, { all: true })).map((a) => a.address)),
            signal,
          },
          cache: {
            get: (k) => (job.refresh ? undefined : this.o.store.getCached(k, this.o.cacheTtlMs ?? 30 * DAY)),
            set: (k, v) => this.o.store.setCached(k, v),
          },
          limiter: this.limiter,
        });
        const meta = {
          provider: res.provider,
          attempts: res.attempts,
          credits: res.credits,
          confidence: res.confidence,
          lowConfidence: res.lowConfidence,
          error: res.error,
          updatedAt,
        };
        const status = res.value ? "done" : res.error && !res.error.startsWith("missing input") ? "error" : "empty";
        put({ value: res.value, status, meta });
        return;
      }

      if (column.config.type === "ai" && researcher) {
        const cfg = column.config;
        const values = rowValuesByName(columns, row);
        const refs = templateRefs(cfg.prompt);
        const lower = new Map(Object.entries(values).map(([k, v]) => [k.toLowerCase(), v]));
        if (refs.length && refs.every((r) => !lower.get(r.toLowerCase()))) {
          put({ value: null, status: "empty", meta: { error: "missing input", updatedAt } });
          return;
        }
        const started = performance.now();
        const out = await this.limiter("ai", () =>
          researcher.research({
            prompt: renderTemplate(cfg.prompt, values),
            webSearch: cfg.webSearch,
            model: cfg.model || this.o.settings.aiModel(),
            effort: cfg.effort,
            signal,
          }),
        );
        const notFound = !out.text || /^not found\.?$/i.test(out.text);
        put({
          value: notFound ? null : out.text,
          status: notFound ? "empty" : "done",
          meta: {
            provider: "claude",
            sources: out.sources,
            attempts: [{ provider: "claude", outcome: notFound ? "miss" : "hit", ms: Math.round(performance.now() - started), credits: 0 }],
            updatedAt,
          },
        });
      }
      if (column.config.type === "http") {
        const cfg = column.config;
        const started = performance.now();
        const res = await this.limiter("http", () =>
          runHttpRequest(cfg, rowValuesByName(columns, row), {
            fetch: this.o.fetch ?? fetch,
            resolveHost: this.o.resolveHost ?? (async (h) => (await dnsLookup(h, { all: true })).map((a) => a.address)),
            secret: (name) => this.o.settings.secret(name),
            signal,
          }),
        );
        const ms = Math.round(performance.now() - started);
        if (res.missing) {
          put({ value: null, status: "empty", meta: { error: `missing input: ${res.missing.join(", ")}`, updatedAt } });
          return;
        }
        put({
          value: res.value,
          status: res.value ? "done" : "empty",
          meta: {
            provider: "http",
            sources: [res.url],
            attempts: [{ provider: "http", outcome: res.value ? "hit" : "miss", ms, credits: 0 }],
            raw: res.raw,
            updatedAt,
          },
        });
        return;
      }
    } catch (err) {
      if (signal.aborted) return this.restore(tableId, rowId, column.id, old);
      const message = err instanceof Error ? err.message : String(err);
      put({ value: null, status: "error", meta: { error: message, updatedAt } });
    }
  }
}
