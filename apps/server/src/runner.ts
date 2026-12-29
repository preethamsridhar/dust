// Runs enrichment and AI columns over rows in the background and streams
// every cell change to connected browsers through the event bus.

import { lookup as dnsLookup, resolveMx as dnsResolveMx } from "node:dns/promises";
import {
  createLimiter,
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
}

const DAY = 24 * 60 * 60 * 1000;

export class Runner {
  private jobs = new Map<string, Job>();
  private limiter: Limiter;

  constructor(private o: RunnerOptions) {
    // Paid APIs rate-limit per key; keep a few calls in flight per provider.
    this.limiter = o.limiter ?? createLimiter({ hunter: 3, apollo: 3, pdl: 5, website: 8, ai: 4 }, 4);
  }

  status(columnId: string) {
    const j = this.jobs.get(columnId);
    return j ? { running: true, done: j.done, total: j.total } : { running: false, done: 0, total: 0 };
  }

  /** Waits for a column's current run, if any (used by tests and run-all). */
  async wait(columnId: string) {
    await this.jobs.get(columnId)?.promise;
  }

  stop(columnId: string) {
    this.jobs.get(columnId)?.abort.abort();
  }

  private setCell(tableId: string, rowId: string, columnId: string, cell: Cell) {
    this.o.store.setCell(rowId, columnId, cell);
    this.o.bus.emit(tableId, { type: "cell", rowId, columnId, cell });
  }

  /** Recomputes formula columns for the given rows (all rows by default). */
  recomputeFormulas(tableId: string, rowIds?: string[]) {
    const columns = this.o.store.listColumns(tableId);
    const formulas = columns.filter((c) => c.config.type === "formula");
    if (!formulas.length) return;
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
      }
    }
  }

  /** Starts a run in the background; returns how many rows were queued. */
  run(tableId: string, columnId: string, opts: { mode?: RunMode; rowIds?: string[] } = {}): { queued: number } {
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

    for (const r of rows) this.setCell(tableId, r.id, columnId, { value: r.cells[columnId]?.value ?? null, status: "queued" });

    const abort = new AbortController();
    const job: Job = { abort, total: rows.length, done: 0, promise: Promise.resolve() };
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
    });
    return { queued: rows.length };
  }

  /** Runs every enrichment and AI column left to right, each on its empty cells. */
  async runAll(tableId: string) {
    for (const col of this.o.store.listColumns(tableId)) {
      if (col.config.type === "formula") this.recomputeFormulas(tableId);
      if (col.config.type !== "enrich" && col.config.type !== "ai") continue;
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
          this.setCell(tableId, id, column.id, { value: null, status: "error", meta: { error, updatedAt } });
          job.done++;
        }
        return;
      }
    }
    const worker = async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        if (job.abort.signal.aborted) {
          const row = this.o.store.getRow(id);
          this.setCell(tableId, id, column.id, { value: row?.cells[column.id]?.value ?? null, status: "idle" });
          continue;
        }
        await this.processRow(tableId, column, id, job.abort.signal, researcher);
        job.done++;
        this.o.bus.emit(tableId, { type: "run", columnId: column.id, done: job.done, total: job.total, running: true });
      }
    };
    const n = Math.min(this.o.concurrency ?? 8, rowIds.length);
    await Promise.all(Array.from({ length: n }, worker));
  }

  private async processRow(tableId: string, column: Column, rowId: string, signal: AbortSignal, researcher?: Researcher) {
    // Re-read the row and columns: earlier columns may have filled inputs meanwhile.
    const row = this.o.store.getRow(rowId);
    if (!row) return;
    const columns = this.o.store.listColumns(tableId);
    this.setCell(tableId, rowId, column.id, { value: row.cells[column.id]?.value ?? null, status: "running" });
    const updatedAt = new Date().toISOString();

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
            get: (k) => this.o.store.getCached(k, this.o.cacheTtlMs ?? 30 * DAY),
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
        this.setCell(tableId, rowId, column.id, { value: res.value, status, meta });
        return;
      }

      if (column.config.type === "ai" && researcher) {
        const cfg = column.config;
        const values = rowValuesByName(columns, row);
        const refs = templateRefs(cfg.prompt);
        const lower = new Map(Object.entries(values).map(([k, v]) => [k.toLowerCase(), v]));
        if (refs.length && refs.every((r) => !lower.get(r.toLowerCase()))) {
          this.setCell(tableId, rowId, column.id, { value: null, status: "empty", meta: { error: "missing input", updatedAt } });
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
        this.setCell(tableId, rowId, column.id, {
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
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      this.setCell(tableId, rowId, column.id, {
        value: null,
        status: signal.aborted ? "idle" : "error",
        meta: { error: signal.aborted ? "stopped" : message, updatedAt },
      });
    }
  }
}
