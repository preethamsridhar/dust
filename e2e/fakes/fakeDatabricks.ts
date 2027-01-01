// A stand-in Databricks SQL warehouse, served by fakeProviders.ts under /databricks: the Statement
// Execution API for the statements Dust sends, with tables in memory. /databricks/debug/table?name=
// shows a table. Fictional data only.
import type { IncomingMessage, ServerResponse } from "node:http";

export const DATABRICKS_TOKEN = "dapi-e2e-token";
export const DATABRICKS_WAREHOUSE = "e2ewarehouse01";

type Cell = string | null;
interface Table {
  cols: string[];
  rows: Map<string, Cell[]>;
}
const tables = new Map<string, Table>();

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
}

const IDENT = "`(?:[^`]|``)+`";
const NAME = `(${IDENT}(?:\\.${IDENT})*)`;
const re = {
  create: new RegExp(`^CREATE TABLE ${NAME} \\((.*)\\)$`),
  alter: new RegExp(`^ALTER TABLE ${NAME} ADD COLUMNS \\((.*)\\)$`),
  insert: new RegExp(`^INSERT INTO ${NAME} \\((.*?)\\) SELECT .* FROM \\(SELECT explode\\(from_json\\(:rows, 'ARRAY<ARRAY<STRING>>'\\)\\) AS r\\)$`),
  merge: new RegExp(`^MERGE INTO ${NAME} t USING ${NAME} s ON `),
  drop: new RegExp(`^DROP TABLE IF EXISTS ${NAME}$`),
  columns: new RegExp(`^SELECT column_name FROM (${IDENT})\\.information_schema\\.columns WHERE table_schema = :schema AND table_name = :table ORDER BY ordinal_position$`),
};
const unquote = (s: string) => (s.match(new RegExp(IDENT, "g")) ?? []).map((p) => p.slice(1, -1).replaceAll("``", "`").toLowerCase()).join(".");
const colsOf = (defs: string) => defs.split(", ").map((d) => unquote(d.match(new RegExp(IDENT))![0]));

function done(cols: string[], rows: Cell[][] = []) {
  return {
    status: { state: "SUCCEEDED" },
    manifest: { format: "JSON_ARRAY", schema: { column_count: cols.length, columns: cols.map((name, position) => ({ name, type_name: "STRING", position })) }, total_row_count: rows.length, total_chunk_count: 1 },
    result: { chunk_index: 0, row_offset: 0, row_count: rows.length, data_array: rows },
  };
}
const failed = (message: string) => ({ status: { state: "FAILED", error: { error_code: "BAD_REQUEST", message } } });

// The one query shape the stand-in answers: SELECT * FROM catalog.schema.table, over the tables it holds.
const SELECT_ALL = /^SELECT \* FROM ([A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*)$/i;

function run(sql: string, params: Record<string, string>) {
  let m: RegExpMatchArray | null;
  if ((m = sql.match(/^EXPLAIN SELECT \* FROM \(\n?([\s\S]*?)\n?\) AS dust_q$/))) {
    const q = m[1]!.match(SELECT_ALL);
    if (!q) return failed(`[PARSE_SYNTAX_ERROR] Syntax error at or near '${m[1]!.split(/\s/)[0]}'.`);
    if (!tables.has(q[1]!.toLowerCase())) return failed(`[TABLE_OR_VIEW_NOT_FOUND] The table or view ${q[1]} cannot be found.`);
    return done(["plan"], [["== Physical Plan =="]]);
  }
  if ((m = sql.match(SELECT_ALL))) {
    const t = tables.get(m[1]!.toLowerCase());
    if (!t) return failed(`[TABLE_OR_VIEW_NOT_FOUND] The table or view ${m[1]} cannot be found.`);
    return done(t.cols, [...t.rows.values()]);
  }
  if (sql.startsWith("CREATE SCHEMA IF NOT EXISTS ")) return done([]);
  if ((m = sql.match(re.columns))) {
    const t = tables.get(`${unquote(m[1]!)}.${(params.schema ?? "").toLowerCase()}.${(params.table ?? "").toLowerCase()}`);
    return done(["column_name"], (t?.cols ?? []).map((c) => [c]));
  }
  if ((m = sql.match(re.create))) {
    const name = unquote(m[1]!);
    if (tables.has(name)) return failed(`[TABLE_OR_VIEW_ALREADY_EXISTS] Cannot create table ${name}`);
    tables.set(name, { cols: colsOf(m[2]!), rows: new Map() });
    return done([]);
  }
  if ((m = sql.match(re.alter))) {
    const t = tables.get(unquote(m[1]!))!;
    const add = colsOf(m[2]!);
    t.cols.push(...add);
    for (const r of t.rows.values()) r.push(...add.map(() => null));
    return done([]);
  }
  if ((m = sql.match(re.insert))) {
    const t = tables.get(unquote(m[1]!))!;
    const rows = JSON.parse(params.rows ?? "[]") as Cell[][];
    for (const r of rows) t.rows.set(r[0]!, r);
    return done(["num_affected_rows", "num_inserted_rows"], [[String(rows.length), String(rows.length)]]);
  }
  if ((m = sql.match(re.merge))) {
    const dst = tables.get(unquote(m[1]!))!;
    const src = tables.get(unquote(m[2]!))!;
    let ins = 0,
      upd = 0,
      del = 0;
    for (const [id, s] of src.rows) {
      const next = dst.cols.map((c) => (src.cols.includes(c) ? (s[src.cols.indexOf(c)] ?? null) : null));
      next[dst.cols.length - 1] = new Date().toISOString();
      const old = dst.rows.get(id);
      if (!old) {
        ins++;
        dst.rows.set(id, next);
      } else if (dst.cols.slice(0, -1).some((_, i) => old[i] !== next[i])) {
        upd++;
        dst.rows.set(id, next);
      }
    }
    for (const id of [...dst.rows.keys()]) {
      if (!src.rows.has(id)) {
        del++;
        dst.rows.delete(id);
      }
    }
    return done(["num_affected_rows", "num_updated_rows", "num_deleted_rows", "num_inserted_rows"], [[String(ins + upd + del), String(upd), String(del), String(ins)]]);
  }
  if ((m = sql.match(re.drop))) {
    tables.delete(unquote(m[1]!));
    return done([]);
  }
  return failed(`[PARSE_SYNTAX_ERROR] the stand-in doesn't know: ${sql}`);
}

let n = 0;
/** Answers a request under /databricks; false when it isn't one. */
export function databricks(req: IncomingMessage, res: ServerResponse, body: string, url: URL): boolean {
  if (!url.pathname.startsWith("/databricks/")) return false;
  const path = url.pathname.slice("/databricks".length);
  if (path === "/view") {
    // A page that shows a table, for the demo.
    const t = tables.get(url.searchParams.get("name") ?? "");
    const esc = (s: string) => s.replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`);
    const head = (t?.cols ?? []).map((c) => `<th>${esc(c)}</th>`).join("");
    const body = [...(t?.rows.values() ?? [])].map((r) => `<tr>${r.map((v) => `<td>${v === null ? "<i>NULL</i>" : esc(v)}</td>`).join("")}</tr>`).join("");
    res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    res.end(`<!doctype html><title>Databricks</title><style>body{font:14px system-ui;margin:24px;color:#1b1b1b}h1{font-size:16px;color:#ff3621}table{border-collapse:collapse}th,td{border:1px solid #ddd;padding:6px 10px;text-align:left}th{background:#f5f5f5}</style><h1>Databricks (stand-in): ${esc(url.searchParams.get("name") ?? "")}</h1><table><tr>${head}</tr>${body}</table>`);
    return true;
  }
  if (path === "/debug/table") {
    const t = tables.get(url.searchParams.get("name") ?? "");
    json(res, 200, t ? { cols: t.cols, rows: [...t.rows.values()] } : null);
    return true;
  }
  if (req.headers.authorization !== `Bearer ${DATABRICKS_TOKEN}`) {
    json(res, 401, { error_code: "UNAUTHENTICATED", message: "Invalid access token." });
    return true;
  }
  if (req.method !== "POST" || path !== "/api/2.0/sql/statements") {
    json(res, 404, { error_code: "ENDPOINT_NOT_FOUND", message: "no such endpoint" });
    return true;
  }
  const r = JSON.parse(body || "{}") as { statement: string; warehouse_id: string; parameters?: { name: string; value?: string }[] };
  if (r.warehouse_id !== DATABRICKS_WAREHOUSE) {
    json(res, 400, { error_code: "INVALID_PARAMETER_VALUE", message: "no such warehouse" });
    return true;
  }
  const params: Record<string, string> = {};
  for (const p of r.parameters ?? []) if (p.value != null) params[p.name] = p.value;
  json(res, 200, { statement_id: `stmt-${++n}`, ...run(r.statement, params) });
  return true;
}
