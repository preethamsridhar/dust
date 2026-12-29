// Table operations shared by the REST API, the inbound webhook and the MCP server,
// so each way in behaves the same: same validation, same formulas recomputed,
// same auto-run columns started, same live updates for open tabs.

import type { Cell, Column, Row } from "@dust/core";
import type { Store } from "./db.ts";
import type { EventBus, Runner } from "./runner.ts";
import type { Scheduler } from "./scheduler.ts";
import { validateColumnConfig } from "./validate.ts";

export const MAX_ROWS = 50_000;
export const MAX_NEW_COLUMNS = 50;

export class OpsError extends Error {
  constructor(
    readonly status: 400 | 404 | 409,
    message: string,
  ) {
    super(message);
  }
}

export interface OpsDeps {
  store: Store;
  runner: Runner;
  bus: EventBus;
  scheduler?: Scheduler;
  now?: () => number;
}

export const norm = (v: string) => v.trim().toLowerCase();

export interface UpsertResult {
  added: number;
  updated: number;
  /** Names of columns created for fields the table didn't have. */
  columnsAdded: string[];
  /** Fields left out: formula columns, or unknown ones when adding columns is off. */
  ignored: string[];
  /** Rows touched: updated first, then added. */
  rowIds: string[];
}

/**
 * Adds rows, or updates the row whose `matchColumnId` value matches (case and spaces ignored).
 * Fields are column names (any case) or ids. A blank value never clears a cell.
 * `provider` is recorded on non-text cells, so the cell panel can say where a value came from.
 */
export function upsertRows(
  d: OpsDeps,
  tableId: string,
  rows: Record<string, string>[],
  o: { matchColumnId?: string | null; addColumns: boolean; provider: string; reason: string },
): UpsertResult {
  const { store, runner, bus } = d;
  const now = d.now ?? Date.now;
  const columns = store.listColumns(tableId);
  const byKey = new Map<string, Column>();
  for (const c of columns) byKey.set(norm(c.name), c);
  for (const c of columns) byKey.set(c.id, c);

  // Which column each field goes to; new ones are only planned until the input is known good.
  const plan = new Map<string, Column | string | null>();
  const columnsAdded: string[] = [];
  const ignored: string[] = [];
  for (const row of rows) {
    for (const field of Object.keys(row)) {
      if (plan.has(field)) continue;
      const col = byKey.get(field) ?? byKey.get(norm(field));
      if (col && col.config.type !== "formula") {
        plan.set(field, col);
      } else if (col || !o.addColumns || !field.trim()) {
        plan.set(field, null);
        ignored.push(field);
      } else {
        // "Plan" and "plan" in one batch share one new column.
        const name = columnsAdded.find((n) => norm(n) === norm(field)) ?? field.trim();
        if (!columnsAdded.includes(name)) columnsAdded.push(name);
        plan.set(field, name);
      }
    }
  }
  if (columnsAdded.length > MAX_NEW_COLUMNS) {
    throw new OpsError(400, `this delivery would add ${columnsAdded.length} new columns (max ${MAX_NEW_COLUMNS}); turn off "add columns" or send fewer fields`);
  }

  const match = o.matchColumnId ? columns.find((c) => c.id === o.matchColumnId) : undefined;
  const existing = new Map<string, string>();
  if (match) {
    for (const r of store.listRows(tableId)) {
      const v = r.cells[match.id]?.value;
      if (v?.trim() && !existing.has(norm(v))) existing.set(norm(v), r.id);
    }
  }

  return store.transaction(() => {
    const made = new Map<string, Column>();
    for (const name of columnsAdded) made.set(name, store.addColumn(tableId, name, { type: "text" }));
    const target = (field: string) => {
      const p = plan.get(field);
      return typeof p === "string" ? made.get(p)! : (p ?? undefined);
    };

    const fresh: Record<string, Cell>[] = [];
    const pending = new Map<string, Record<string, Cell>>();
    const updates = new Map<string, Map<string, Cell>>();
    let updated = 0;
    for (const row of rows) {
      const cells: Record<string, Cell> = {};
      let key: string | undefined;
      for (const [field, raw] of Object.entries(row)) {
        const col = target(field);
        const v = raw.trim();
        if (!col) continue;
        if (match && col.id === match.id) key = v ? norm(v) : undefined;
        if (!v) continue; // never clear with a blank
        cells[col.id] =
          col.config.type === "text"
            ? { value: v, status: "done" }
            : { value: v, status: "done", meta: { provider: o.provider, updatedAt: new Date(now()).toISOString() } };
      }
      const rowId = key ? existing.get(key) : undefined;
      if (rowId) {
        updated++;
        const into = updates.get(rowId) ?? new Map<string, Cell>();
        for (const [colId, cell] of Object.entries(cells)) if (colId !== match!.id) into.set(colId, cell);
        updates.set(rowId, into);
      } else if (key && pending.has(key)) {
        updated++;
        Object.assign(pending.get(key)!, cells);
      } else {
        if (!Object.keys(cells).length) continue;
        fresh.push(cells);
        if (key) pending.set(key, cells);
      }
    }

    const have = store.listRows(tableId).length;
    if (have + fresh.length > MAX_ROWS) throw new OpsError(400, `the table would pass ${MAX_ROWS.toLocaleString("en")} rows`);
    const edit = (rowId: string, colId: string, cell: Cell) => {
      if (cell.meta) store.logCellRun(rowId, colId, { at: cell.meta.updatedAt!, kind: "edit", status: cell.status, value: cell.value, provider: o.provider });
    };
    for (const [rowId, cells] of updates) {
      for (const [colId, cell] of cells) {
        store.setCell(rowId, colId, cell);
        edit(rowId, colId, cell);
      }
    }
    const addedRows = store.addRows(tableId, fresh);
    for (const r of addedRows) for (const [colId, cell] of Object.entries(r.cells)) edit(r.id, colId, cell);
    const added = addedRows.map((r) => r.id);

    queueMicrotask(() => {
      if (updates.size) {
        const ids = [...updates.keys()];
        const changed = runner.recomputeFormulas(tableId, ids);
        for (const cells of updates.values()) for (const id of cells.keys()) changed.add(id);
        runner.autoRun(tableId, ids, changed);
      }
      if (added.length) {
        runner.recomputeFormulas(tableId, added);
        runner.autoRun(tableId, added);
      }
      bus.emit(tableId, { type: "reload", reason: o.reason });
    });
    return { added: added.length, updated, columnsAdded, ignored, rowIds: [...updates.keys(), ...added] };
  });
}

/**
 * Sets one cell by hand. An empty value clears it. Editing an enriched cell overrides it,
 * with a note that it was set by hand (`provider`).
 */
export function setCellValue(d: OpsDeps, tableId: string, rowId: string, columnId: string, value: string | null | undefined, provider = "manual"): Row {
  const row = d.store.getRow(rowId);
  if (!row || row.tableId !== tableId) throw new OpsError(404, "row not found");
  const col = d.store.getColumn(columnId);
  if (!col || col.tableId !== tableId) throw new OpsError(404, "column not found");
  if (col.config.type === "formula") throw new OpsError(400, "formula cells are computed");
  const v = value?.trim() ? value : null;
  const cell: Cell = {
    value: v,
    status: v ? "done" : col.config.type === "text" ? "empty" : "idle",
    meta: col.config.type === "text" ? undefined : { provider, updatedAt: new Date((d.now ?? Date.now)()).toISOString() },
  };
  d.store.setCell(row.id, col.id, cell);
  if (col.config.type !== "text") d.store.logCellRun(row.id, col.id, { at: cell.meta!.updatedAt!, kind: "edit", status: cell.status, value: cell.value, provider });
  d.bus.emit(tableId, { type: "cell", rowId: row.id, columnId: col.id, cell });
  const changed = d.runner.recomputeFormulas(tableId, [row.id]);
  changed.add(col.id);
  d.runner.autoRun(tableId, [row.id], changed);
  return d.store.getRow(row.id)!;
}

/** Adds a column after validating its config against the table's other columns. */
export function createColumn(d: OpsDeps, tableId: string, name: string | undefined, config: unknown): Column {
  if (!name?.trim()) throw new OpsError(400, "name is empty");
  const columns = d.store.listColumns(tableId);
  if (columns.some((col) => norm(col.name) === norm(name))) throw new OpsError(409, "a column with that name already exists");
  let cfg: ReturnType<typeof validateColumnConfig>;
  try {
    cfg = validateColumnConfig(config ?? { type: "text" }, columns);
  } catch (err) {
    throw new OpsError(400, err instanceof Error ? err.message : String(err));
  }
  const col = d.store.addColumn(tableId, name.trim(), cfg);
  if ("refresh" in cfg && cfg.refresh) d.scheduler?.reset(col.id);
  if (cfg.type === "formula") d.runner.recomputeFormulas(tableId);
  d.bus.emit(tableId, { type: "reload", reason: "column added" });
  return col;
}
