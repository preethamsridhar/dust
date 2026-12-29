// SQLite storage via Node's built-in node:sqlite (no native addon to build).
// Each row's cells are one JSON object keyed by column id; single cells are
// updated in place with json_set so concurrent enrichments don't clobber each other.

import { randomUUID } from "node:crypto";
import { mkdirSync } from "node:fs";
import { dirname } from "node:path";
import { DatabaseSync } from "node:sqlite";
import type { CellRun, Cell, Column, ColumnConfig, CrmPushSummary, ProviderResult, Row, Table, SignalItem } from "@dust/core";

export const newId = (prefix: string) => `${prefix}_${randomUUID().replace(/-/g, "").slice(0, 16)}`;

/** Runs kept per cell for its history. */
export const CELL_RUNS_KEPT = 20;

const SCHEMA = `
CREATE TABLE IF NOT EXISTS tables (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS columns (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  type TEXT NOT NULL,
  config TEXT NOT NULL,
  position INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS rows (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  cells TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS rows_by_table ON rows(table_id, position);
CREATE INDEX IF NOT EXISTS columns_by_table ON columns(table_id, position);
CREATE TABLE IF NOT EXISTS provider_cache (
  key TEXT PRIMARY KEY,
  result TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS column_refresh (
  column_id TEXT PRIMARY KEY REFERENCES columns(id) ON DELETE CASCADE,
  last_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS signals (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  previous TEXT NOT NULL,
  value TEXT NOT NULL,
  at TEXT NOT NULL,
  delivery TEXT
);
CREATE INDEX IF NOT EXISTS signals_by_time ON signals(at DESC);
CREATE INDEX IF NOT EXISTS signals_by_table ON signals(table_id, at DESC);
CREATE TABLE IF NOT EXISTS crm_links (
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  crm TEXT NOT NULL,
  object TEXT NOT NULL,
  remote_id TEXT NOT NULL,
  pushed_at TEXT NOT NULL,
  PRIMARY KEY (row_id, crm, object)
);
CREATE TABLE IF NOT EXISTS crm_pushes (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  started_at TEXT NOT NULL,
  summary TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS crm_pushes_by_table ON crm_pushes(table_id, started_at DESC);
CREATE TABLE IF NOT EXISTS table_hooks (
  table_id TEXT PRIMARY KEY REFERENCES tables(id) ON DELETE CASCADE,
  hook_id TEXT NOT NULL UNIQUE,
  secret TEXT NOT NULL,
  old_secret TEXT,
  old_secret_until INTEGER,
  match_column_id TEXT,
  add_columns INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS hook_deliveries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  at INTEGER NOT NULL,
  status INTEGER NOT NULL,
  added INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL DEFAULT 0,
  error TEXT,
  delivery_id TEXT
);
CREATE INDEX IF NOT EXISTS hook_deliveries_by_table ON hook_deliveries(table_id, id DESC);
CREATE TABLE IF NOT EXISTS hook_seen (
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  delivery_id TEXT NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (table_id, delivery_id)
);
CREATE TABLE IF NOT EXISTS cell_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  at TEXT NOT NULL,
  kind TEXT NOT NULL,
  status TEXT NOT NULL,
  value TEXT,
  provider TEXT,
  credits REAL,
  error TEXT,
  ms INTEGER
);
CREATE INDEX IF NOT EXISTS cell_runs_by_cell ON cell_runs(row_id, column_id, id DESC);
CREATE INDEX IF NOT EXISTS cell_runs_by_column ON cell_runs(column_id);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`;

interface ColumnRow {
  id: string;
  table_id: string;
  name: string;
  type: string;
  config: string;
  position: number;
}
interface RowRow {
  id: string;
  table_id: string;
  position: number;
  cells: string;
}

const toColumn = (r: ColumnRow): Column => ({
  id: r.id,
  tableId: r.table_id,
  name: r.name,
  type: r.type as Column["type"],
  config: JSON.parse(r.config) as ColumnConfig,
  position: r.position,
});
const toRow = (r: RowRow): Row => ({
  id: r.id,
  tableId: r.table_id,
  position: r.position,
  cells: JSON.parse(r.cells) as Record<string, Cell>,
});

export interface TableHook {
  tableId: string;
  hookId: string;
  secret: string;
  /** Still accepted until oldSecretUntil (ms), after a rotation. */
  oldSecret: string | null;
  oldSecretUntil: number | null;
  matchColumnId: string | null;
  addColumns: boolean;
  createdAt: string;
}
export interface HookDelivery {
  id: number;
  at: number;
  status: number;
  added: number;
  updated: number;
  error: string | null;
  deliveryId: string | null;
}
interface HookRow {
  table_id: string;
  hook_id: string;
  secret: string;
  old_secret: string | null;
  old_secret_until: number | null;
  match_column_id: string | null;
  add_columns: number;
  created_at: string;
}
const toHook = (r: HookRow): TableHook => ({
  tableId: r.table_id,
  hookId: r.hook_id,
  secret: r.secret,
  oldSecret: r.old_secret,
  oldSecretUntil: r.old_secret_until === null ? null : Number(r.old_secret_until),
  matchColumnId: r.match_column_id,
  addColumns: Boolean(r.add_columns),
  createdAt: r.created_at,
});

export class Store {
  readonly db: DatabaseSync;

  constructor(path: string) {
    if (path !== ":memory:") mkdirSync(dirname(path), { recursive: true });
    this.db = new DatabaseSync(path);
    this.db.exec("PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;");
    this.db.exec(SCHEMA);
  }

  close() {
    this.db.close();
  }

  private depth = 0;

  /** Nests: an inner call joins the outer transaction. */
  transaction<T>(fn: () => T): T {
    if (this.depth > 0) {
      this.depth++;
      try {
        return fn();
      } finally {
        this.depth--;
      }
    }
    this.depth = 1;
    try {
      return this.run(fn);
    } finally {
      this.depth = 0;
    }
  }

  private run<T>(fn: () => T): T {
    this.db.exec("BEGIN");
    try {
      const out = fn();
      this.db.exec("COMMIT");
      return out;
    } catch (err) {
      this.db.exec("ROLLBACK");
      throw err;
    }
  }

  // ------------------------------------------------------------ tables

  listTables(): Table[] {
    const rows = this.db
      .prepare(
        `SELECT t.id, t.name, t.created_at, (SELECT COUNT(*) FROM rows r WHERE r.table_id = t.id) AS row_count
         FROM tables t ORDER BY t.created_at DESC`,
      )
      .all() as { id: string; name: string; created_at: string; row_count: number }[];
    return rows.map((r) => ({ id: r.id, name: r.name, createdAt: r.created_at, rowCount: Number(r.row_count) }));
  }

  getTable(id: string): Table | undefined {
    const r = this.db.prepare("SELECT id, name, created_at FROM tables WHERE id = ?").get(id) as
      | { id: string; name: string; created_at: string }
      | undefined;
    return r && { id: r.id, name: r.name, createdAt: r.created_at };
  }

  createTable(name: string): Table {
    const t: Table = { id: newId("tbl"), name, createdAt: new Date().toISOString() };
    this.db.prepare("INSERT INTO tables (id, name, created_at) VALUES (?, ?, ?)").run(t.id, t.name, t.createdAt);
    return t;
  }

  renameTable(id: string, name: string) {
    this.db.prepare("UPDATE tables SET name = ? WHERE id = ?").run(name, id);
  }

  deleteTable(id: string) {
    this.transaction(() => {
      this.db.prepare("DELETE FROM tables WHERE id = ?").run(id);
      // Per-table settings (saved CRM mappings) go with the table.
      this.db.prepare("DELETE FROM settings WHERE key LIKE ? OR key LIKE ?").run(`crm_mapping:${id}:%`, `crm_writeback:${id}:%`);
    });
  }

  // ------------------------------------------------------------ columns

  listColumns(tableId: string): Column[] {
    return (
      this.db.prepare("SELECT * FROM columns WHERE table_id = ? ORDER BY position").all(tableId) as unknown as ColumnRow[]
    ).map(toColumn);
  }

  getColumn(id: string): Column | undefined {
    const r = this.db.prepare("SELECT * FROM columns WHERE id = ?").get(id) as ColumnRow | undefined;
    return r && toColumn(r);
  }

  addColumn(tableId: string, name: string, config: ColumnConfig): Column {
    const max = this.db.prepare("SELECT COALESCE(MAX(position), -1) AS m FROM columns WHERE table_id = ?").get(tableId) as {
      m: number;
    };
    const col: Column = { id: newId("col"), tableId, name, type: config.type, config, position: Number(max.m) + 1 };
    this.db
      .prepare("INSERT INTO columns (id, table_id, name, type, config, position) VALUES (?, ?, ?, ?, ?, ?)")
      .run(col.id, tableId, name, col.type, JSON.stringify(config), col.position);
    return col;
  }

  updateColumn(id: string, patch: { name?: string; config?: ColumnConfig }) {
    if (patch.name !== undefined) this.db.prepare("UPDATE columns SET name = ? WHERE id = ?").run(patch.name, id);
    if (patch.config !== undefined) {
      this.db
        .prepare("UPDATE columns SET config = ?, type = ? WHERE id = ?")
        .run(JSON.stringify(patch.config), patch.config.type, id);
    }
  }

  deleteColumn(tableId: string, id: string) {
    this.transaction(() => {
      this.db.prepare("DELETE FROM columns WHERE id = ?").run(id);
      this.db.prepare("UPDATE rows SET cells = json_remove(cells, ?) WHERE table_id = ?").run(`$."${id}"`, tableId);
    });
  }

  // ------------------------------------------------------------ rows

  listRows(tableId: string): Row[] {
    return (
      this.db.prepare("SELECT * FROM rows WHERE table_id = ? ORDER BY position").all(tableId) as unknown as RowRow[]
    ).map(toRow);
  }

  getRow(id: string): Row | undefined {
    const r = this.db.prepare("SELECT * FROM rows WHERE id = ?").get(id) as RowRow | undefined;
    return r && toRow(r);
  }

  addRows(tableId: string, cellsList: Record<string, Cell>[]): Row[] {
    const max = this.db.prepare("SELECT COALESCE(MAX(position), -1) AS m FROM rows WHERE table_id = ?").get(tableId) as {
      m: number;
    };
    let pos = Number(max.m);
    const insert = this.db.prepare("INSERT INTO rows (id, table_id, position, cells) VALUES (?, ?, ?, ?)");
    return this.transaction(() =>
      cellsList.map((cells) => {
        const row: Row = { id: newId("row"), tableId, position: ++pos, cells };
        insert.run(row.id, tableId, row.position, JSON.stringify(cells));
        return row;
      }),
    );
  }

  deleteRows(tableId: string, ids: string[]) {
    const del = this.db.prepare("DELETE FROM rows WHERE id = ? AND table_id = ?");
    this.transaction(() => ids.forEach((id) => del.run(id, tableId)));
  }

  setCell(rowId: string, columnId: string, cell: Cell) {
    this.db
      .prepare("UPDATE rows SET cells = json_set(cells, ?, json(?)) WHERE id = ?")
      .run(`$."${columnId}"`, JSON.stringify(cell), rowId);
  }

  /** After a restart nothing is running: put queued/running cells back to idle. */
  resetStuckCells(): number {
    const rows = this.db
      .prepare(`SELECT id, cells FROM rows WHERE cells LIKE '%"status":"queued"%' OR cells LIKE '%"status":"running"%'`)
      .all() as { id: string; cells: string }[];
    const update = this.db.prepare("UPDATE rows SET cells = ? WHERE id = ?");
    this.transaction(() => {
      for (const r of rows) {
        const cells = JSON.parse(r.cells) as Record<string, Cell>;
        for (const cell of Object.values(cells)) if (cell.status === "queued" || cell.status === "running") cell.status = "idle";
        update.run(JSON.stringify(cells), r.id);
      }
    });
    return rows.length;
  }

  // ------------------------------------------------------------ scheduled re-runs

  /** Every column with a refresh schedule, with when it last ran (null if never seen). */
  listScheduled(): (Column & { lastAt: number | null })[] {
    const rows = this.db
      .prepare(
        `SELECT c.*, r.last_at FROM columns c LEFT JOIN column_refresh r ON r.column_id = c.id
         WHERE json_extract(c.config, '$.refresh') IS NOT NULL`,
      )
      .all() as unknown as (ColumnRow & { last_at: number | null })[];
    return rows.map((r) => ({ ...toColumn(r), lastAt: r.last_at === null ? null : Number(r.last_at) }));
  }

  setRefreshedAt(columnId: string, at: number) {
    this.db.prepare("INSERT OR REPLACE INTO column_refresh (column_id, last_at) VALUES (?, ?)").run(columnId, at);
  }

  // ------------------------------------------------------------ signals

  addSignal(s: { tableId: string; columnId: string; rowId: string; previous: string; value: string; at: string }): string {
    const id = newId("sig");
    this.db
      .prepare("INSERT INTO signals (id, table_id, column_id, row_id, previous, value, at) VALUES (?, ?, ?, ?, ?, ?, ?)")
      .run(id, s.tableId, s.columnId, s.rowId, s.previous, s.value, s.at);
    return id;
  }

  setSignalDelivery(id: string, delivery: string) {
    this.db.prepare("UPDATE signals SET delivery = ? WHERE id = ?").run(delivery, id);
  }

  /** Newest first, with the names the feed shows. */
  listSignals(opts: { tableId?: string; id?: string; limit?: number } = {}): SignalItem[] {
    const where = opts.id ? "WHERE s.id = ?" : opts.tableId ? "WHERE s.table_id = ?" : "";
    const args = opts.id ? [opts.id] : opts.tableId ? [opts.tableId] : [];
    const rows = this.db
      .prepare(
        `SELECT s.*, t.name AS table_name, c.name AS column_name, r.cells AS cells
         FROM signals s JOIN tables t ON t.id = s.table_id JOIN columns c ON c.id = s.column_id JOIN rows r ON r.id = s.row_id
         ${where} ORDER BY s.at DESC, s.rowid DESC LIMIT ?`,
      )
      .all(...args, Math.min(Math.max(opts.limit ?? 100, 1), 5000)) as {
      id: string; table_id: string; column_id: string; row_id: string; previous: string; value: string; at: string; delivery: string | null;
      table_name: string; column_name: string; cells: string;
    }[];
    // Labels come from each table's first text columns, read once per table.
    const textCols = new Map<string, string[]>();
    const labelCols = (tableId: string) => {
      let ids = textCols.get(tableId);
      if (!ids) {
        ids = this.listColumns(tableId).filter((c) => c.type === "text").slice(0, 2).map((c) => c.id);
        textCols.set(tableId, ids);
      }
      return ids;
    };
    return rows.map((r) => {
      const cells = JSON.parse(r.cells) as Record<string, Cell>;
      const label = labelCols(r.table_id).map((id) => cells[id]?.value?.trim()).filter(Boolean).join(" ").slice(0, 80);
      return {
        id: r.id, tableId: r.table_id, tableName: r.table_name, columnId: r.column_id, columnName: r.column_name, rowId: r.row_id,
        rowLabel: label || "Untitled row", previous: r.previous, value: r.value, at: r.at, delivery: r.delivery,
      };
    });
  }

  /** "Ada Lovelace": a row's first two text values, for messages about the row. */
  rowLabel(columns: Column[], row: Row): string {
    const label = columns
      .filter((c) => c.type === "text")
      .slice(0, 2)
      .map((c) => row.cells[c.id]?.value?.trim())
      .filter(Boolean)
      .join(" ")
      .slice(0, 80);
    return label || "Untitled row";
  }

  // ------------------------------------------------------------ CRM pushes

  /** Row id -> the CRM record it was last pushed to. */
  crmLinks(tableId: string, crm: string, object: string): Map<string, string> {
    const rows = this.db
      .prepare(
        "SELECT l.row_id, l.remote_id FROM crm_links l JOIN rows r ON r.id = l.row_id WHERE r.table_id = ? AND l.crm = ? AND l.object = ?",
      )
      .all(tableId, crm, object) as { row_id: string; remote_id: string }[];
    return new Map(rows.map((r) => [r.row_id, r.remote_id]));
  }

  setCrmLinks(crm: string, object: string, links: { rowId: string; remoteId: string }[]) {
    const at = new Date().toISOString();
    // Rows deleted mid-push are skipped rather than breaking the foreign key.
    const up = this.db.prepare(
      "INSERT OR REPLACE INTO crm_links (row_id, crm, object, remote_id, pushed_at) SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM rows WHERE id = ?)",
    );
    this.transaction(() => links.forEach((l) => up.run(l.rowId, crm, object, l.remoteId, at, l.rowId)));
  }

  savePush(p: CrmPushSummary) {
    this.db
      .prepare(
        "INSERT INTO crm_pushes (id, table_id, started_at, summary) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET summary = excluded.summary",
      )
      .run(p.id, p.tableId, p.startedAt, JSON.stringify(p));
  }

  getPush(id: string): CrmPushSummary | undefined {
    const r = this.db.prepare("SELECT summary FROM crm_pushes WHERE id = ?").get(id) as { summary: string } | undefined;
    return r && (JSON.parse(r.summary) as CrmPushSummary);
  }

  lastPush(tableId: string, crm: string, object: string): CrmPushSummary | undefined {
    const rows = this.db
      .prepare("SELECT summary FROM crm_pushes WHERE table_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 50")
      .all(tableId) as { summary: string }[];
    return rows.map((r) => JSON.parse(r.summary) as CrmPushSummary).find((p) => p.crm === crm && p.object === object);
  }

  /** After a restart nothing is pushing: mark pushes that were cut off as failed. */
  failRunningPushes(): number {
    const rows = this.db.prepare("SELECT summary FROM crm_pushes").all() as { summary: string }[];
    let n = 0;
    for (const r of rows) {
      const p = JSON.parse(r.summary) as CrmPushSummary;
      if (p.status !== "running") continue;
      this.savePush({ ...p, status: "failed", error: "Dust restarted during the push; run it again", finishedAt: new Date().toISOString() });
      n++;
    }
    return n;
  }

  // ------------------------------------------------------------ cache + settings

  getCached(key: string, maxAgeMs: number): ProviderResult | undefined {
    const r = this.db.prepare("SELECT result, created_at FROM provider_cache WHERE key = ?").get(key) as
      | { result: string; created_at: number }
      | undefined;
    if (!r || Date.now() - Number(r.created_at) > maxAgeMs) return undefined;
    return JSON.parse(r.result) as ProviderResult;
  }

  setCached(key: string, result: ProviderResult) {
    this.db
      .prepare("INSERT OR REPLACE INTO provider_cache (key, result, created_at) VALUES (?, ?, ?)")
      .run(key, JSON.stringify(result), Date.now());
  }

  // ------------------------------------------------------------ inbound webhooks

  getHook(tableId: string): TableHook | undefined {
    const r = this.db.prepare("SELECT * FROM table_hooks WHERE table_id = ?").get(tableId) as HookRow | undefined;
    return r && toHook(r);
  }

  findHook(hookId: string): TableHook | undefined {
    const r = this.db.prepare("SELECT * FROM table_hooks WHERE hook_id = ?").get(hookId) as HookRow | undefined;
    return r && toHook(r);
  }

  saveHook(h: TableHook) {
    this.db
      .prepare(
        "INSERT OR REPLACE INTO table_hooks (table_id, hook_id, secret, old_secret, old_secret_until, match_column_id, add_columns, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
      )
      .run(h.tableId, h.hookId, h.secret, h.oldSecret, h.oldSecretUntil, h.matchColumnId, h.addColumns ? 1 : 0, h.createdAt);
  }

  deleteHook(tableId: string) {
    this.transaction(() => {
      for (const t of ["table_hooks", "hook_deliveries", "hook_seen"]) this.db.prepare(`DELETE FROM ${t} WHERE table_id = ?`).run(tableId);
    });
  }

  /** Keeps the newest 50 per table. */
  /** Keeps one run of a cell; only the last CELL_RUNS_KEPT per cell stay. */
  logCellRun(rowId: string, columnId: string, r: CellRun) {
    this.db
      .prepare("INSERT INTO cell_runs (row_id, column_id, at, kind, status, value, provider, credits, error, ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
      .run(rowId, columnId, r.at, r.kind, r.status, r.value, r.provider ?? null, r.credits ?? null, r.error ?? null, r.ms ?? null);
    this.db
      .prepare(
        "DELETE FROM cell_runs WHERE row_id = ? AND column_id = ? AND id <= (SELECT id FROM cell_runs WHERE row_id = ? AND column_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)",
      )
      .run(rowId, columnId, rowId, columnId, CELL_RUNS_KEPT);
  }

  /** A cell's kept runs, newest first. */
  listCellRuns(rowId: string, columnId: string): CellRun[] {
    const rows = this.db.prepare("SELECT * FROM cell_runs WHERE row_id = ? AND column_id = ? ORDER BY id DESC LIMIT ?").all(rowId, columnId, CELL_RUNS_KEPT) as unknown as {
      at: string; kind: CellRun["kind"]; status: CellRun["status"]; value: string | null; provider: string | null; credits: number | null; error: string | null; ms: number | null;
    }[];
    return rows.map((r) => {
      const out: CellRun = { at: r.at, kind: r.kind, status: r.status, value: r.value };
      if (r.provider !== null) out.provider = r.provider;
      if (r.credits !== null) out.credits = Number(r.credits);
      if (r.error !== null) out.error = r.error;
      if (r.ms !== null) out.ms = Number(r.ms);
      return out;
    });
  }

  logDelivery(tableId: string, d: Omit<HookDelivery, "id">) {
    this.db
      .prepare("INSERT INTO hook_deliveries (table_id, at, status, added, updated, error, delivery_id) VALUES (?, ?, ?, ?, ?, ?, ?)")
      .run(tableId, d.at, d.status, d.added, d.updated, d.error, d.deliveryId);
    this.db
      .prepare("DELETE FROM hook_deliveries WHERE table_id = ? AND id NOT IN (SELECT id FROM hook_deliveries WHERE table_id = ? ORDER BY id DESC LIMIT 50)")
      .run(tableId, tableId);
  }

  listDeliveries(tableId: string): HookDelivery[] {
    const rows = this.db.prepare("SELECT * FROM hook_deliveries WHERE table_id = ? ORDER BY id DESC").all(tableId) as unknown as {
      id: number; at: number; status: number; added: number; updated: number; error: string | null; delivery_id: string | null;
    }[];
    return rows.map((r) => ({ id: Number(r.id), at: Number(r.at), status: Number(r.status), added: Number(r.added), updated: Number(r.updated), error: r.error, deliveryId: r.delivery_id }));
  }

  /** True the first time a delivery id is seen in 24 hours. */
  markDelivery(tableId: string, deliveryId: string, now: number): boolean {
    this.db.prepare("DELETE FROM hook_seen WHERE at < ?").run(now - 24 * 3600_000);
    const r = this.db.prepare("INSERT OR IGNORE INTO hook_seen (table_id, delivery_id, at) VALUES (?, ?, ?)").run(tableId, deliveryId, now);
    return Number(r.changes) > 0;
  }

  getSetting(key: string): string | undefined {
    const r = this.db.prepare("SELECT value FROM settings WHERE key = ?").get(key) as { value: string } | undefined;
    return r?.value;
  }

  setSetting(key: string, value: string | null) {
    if (value === null || value === "") this.db.prepare("DELETE FROM settings WHERE key = ?").run(key);
    else this.db.prepare("INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)").run(key, value);
  }
}
