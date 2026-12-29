// Scheduled re-runs: every minute, starts the columns whose refresh is due.
// When each column last ran is kept in the database, so a restart picks up
// where it left off (and runs an overdue column once, not once per missed slot).

import { isDue, nextRefreshAt, type Column, type RefreshEvery, type Row } from "@dust/core";
import type { Store } from "./db.ts";
import { ready, type Runner } from "./runner.ts";

export interface SchedulerOptions {
  store: Store;
  runner: Runner;
  now?: () => number;
  /** How often to look for due columns. */
  intervalMs?: number;
}

export interface RefreshInfo {
  every: RefreshEvery;
  lastAt: string;
  nextAt: string;
}

export class Scheduler {
  private timer: ReturnType<typeof setInterval> | undefined;
  private now: () => number;

  constructor(private o: SchedulerOptions) {
    this.now = o.now ?? Date.now;
  }

  start() {
    const tick = () => {
      try {
        this.tick();
      } catch (err) {
        console.error("scheduled re-run check failed:", err);
      }
    };
    this.timer = setInterval(tick, this.o.intervalMs ?? 60_000);
    this.timer.unref?.();
    setTimeout(tick, 5_000).unref?.();
  }

  stop() {
    clearInterval(this.timer);
  }

  /** The schedule was just turned on or changed: count from now, don't run straight away. */
  reset(columnId: string) {
    this.o.store.setRefreshedAt(columnId, this.now());
  }

  /** Re-runs a column now, like a scheduled run (change tracking, signals), and restarts its clock. */
  runNow(columnId: string): { queued: number } {
    const col = this.o.store.getColumn(columnId);
    if (!col) throw new Error("column not found");
    if ("refresh" in col.config && col.config.refresh) this.o.store.setRefreshedAt(col.id, this.now());
    return this.o.runner.run(col.tableId, col.id, { mode: "all", rowIds: this.rowsFor(col), refresh: true });
  }

  /** Rows a re-run should touch: they have the inputs, and the value wasn't typed in by hand. */
  private rowsFor(col: Column): string[] {
    const columns = this.o.store.listColumns(col.tableId);
    return this.o.store
      .listRows(col.tableId)
      .filter((r: Row) => !(r.cells[col.id]?.meta?.provider === "manual" && r.cells[col.id]?.value) && ready(col, columns, r))
      .map((r) => r.id);
  }

  /** Starts every due column; returns the ids of the columns that started. */
  tick(): string[] {
    const now = this.now();
    const started: string[] = [];
    for (const col of this.o.store.listScheduled()) {
      const every = refreshOf(col);
      if (!every) continue;
      if (col.lastAt === null) {
        this.o.store.setRefreshedAt(col.id, now); // first sight: start its clock
        continue;
      }
      if (!isDue(col.lastAt, every, now)) continue;
      if (this.o.runner.status(col.id).running) continue; // try again next tick
      const rowIds = this.rowsFor(col);
      this.o.store.setRefreshedAt(col.id, now);
      try {
        if (this.o.runner.run(col.tableId, col.id, { mode: "all", rowIds, refresh: true }).queued) started.push(col.id);
      } catch (err) {
        console.error(`scheduled re-run of column ${col.id} failed:`, err);
      }
    }
    return started;
  }

  /** When each scheduled column in a table last ran and runs next. */
  info(tableId: string): Record<string, RefreshInfo> {
    const out: Record<string, RefreshInfo> = {};
    for (const col of this.o.store.listScheduled()) {
      const every = refreshOf(col);
      if (col.tableId !== tableId || !every) continue;
      const last = col.lastAt ?? this.now();
      out[col.id] = { every, lastAt: new Date(last).toISOString(), nextAt: new Date(nextRefreshAt(last, every)).toISOString() };
    }
    return out;
  }
}

function refreshOf(col: Column): RefreshEvery | undefined {
  return "refresh" in col.config ? col.config.refresh : undefined;
}
