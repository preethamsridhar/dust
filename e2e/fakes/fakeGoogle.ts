// A stand-in Google: the OAuth token endpoint, the Sheets API calls Dust makes and the public CSV
// export, for one spreadsheet, "sheet123", so Google Sheets import and export are tested without a
// Google account. GET /debug/tab?title=… shows what a tab holds, and GET /view?tab=… shows it as a
// page (plainly labelled a stand-in) for recorded demos. It also stands in for the BigQuery calls an
// export makes: GET /debug/bq?table=dataset.table shows a table's rows, and /view?bq=… shows them. A JSON file of {"Tab": [[...rows]]} given as
// the second argument replaces the default tabs, and FAKE_DELAY_MS slows every answer down.
import { readFileSync } from "node:fs";
import { createServer } from "node:http";

const seed = process.argv[3] ? (JSON.parse(readFileSync(process.argv[3], "utf8")) as Record<string, string[][]>) : null;
const tabs = new Map<string, string[][]>(
  Object.entries(seed ?? { Leads: [["Name", "Company"], ["Ada Lovelace", "Analytical Engines"], ["Grace Hopper", "Compilers Inc"]] }),
);
const esc = (s: string) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]!);
const view = (active: string) => {
  const rows = tabs.get(active) ?? [];
  const width = Math.max(1, ...rows.map((r) => r.length));
  const letters = Array.from({ length: width }, (_, i) => String.fromCharCode(65 + i));
  const tabsBar = [...tabs.keys()].map((t) => `<a class="tab${t === active ? " on" : ""}" href="/view?tab=${encodeURIComponent(t)}">${esc(t)}</a>`).join("");
  const body = rows.map((r, i) => `<tr><th>${i + 1}</th>${letters.map((_, j) => `<td${i === 0 ? ' class="h"' : ""}>${esc(r[j] ?? "")}</td>`).join("")}</tr>`).join("");
  return `<!doctype html><meta charset=utf-8><title>Stand-in spreadsheet</title><style>body{margin:0;font:13px system-ui,sans-serif;color:#1c1917;background:#fafaf9}header{padding:14px 20px;border-bottom:1px solid #e7e5e4;background:#fff;display:flex;gap:12px;align-items:center}header b{font-size:15px}header span{font-size:12px;color:#78716c;background:#f5f5f4;border:1px solid #e7e5e4;border-radius:4px;padding:2px 6px}table{border-collapse:collapse;margin:16px 20px;background:#fff}td,th{border:1px solid #e7e5e4;padding:6px 12px;min-width:110px;text-align:left;white-space:nowrap}th{background:#f5f5f4;color:#78716c;font-weight:500;min-width:30px}td.h{font-weight:600}nav{padding:0 20px;display:flex;gap:4px}.tab{padding:6px 12px;border:1px solid #e7e5e4;border-bottom:0;border-radius:6px 6px 0 0;color:#57534e;text-decoration:none;background:#f5f5f4}.tab.on{background:#fff;color:#1c1917;font-weight:600}</style><header><b>Lead lists</b><span>stand-in spreadsheet for this demo, not Google</span></header><table><tr><th></th>${letters.map((l) => `<th>${l}</th>`).join("")}</tr>${body}</table><nav>${tabsBar}</nav>`;
};
const json = (res: import("node:http").ServerResponse, status: number, body: unknown) => {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
};
const tabOf = (a1: string) => a1.split("!")[0]!.replace(/^'|'$/g, "").replaceAll("''", "'");

// BigQuery: datasets, tables ("dataset.table") with rows by dust_row_id, and jobs. A query job is
// still running when started and done when next asked about, so Dust's polling is exercised.
type BQTable = { fields: { name: string }[]; rows: Map<string, Record<string, string | null>> };
const datasets = new Map<string, string>();
const bqTables = new Map<string, BQTable>();
const uploads = new Map<string, string>();
const jobs = new Map<string, { done: boolean; dml?: Record<string, string>; error?: string }>();
const viewBQ = (key: string) => {
  const t = bqTables.get(key);
  const cols = (t?.fields ?? []).map((f) => f.name).filter((n) => n !== "dust_exported_at");
  const head = cols.map((c) => `<th>${esc(c)}</th>`).join("");
  const body = [...(t?.rows.values() ?? [])].map((r) => `<tr>${cols.map((c) => `<td>${esc(r[c] ?? "")}</td>`).join("")}</tr>`).join("");
  return `<!doctype html><meta charset=utf-8><title>Stand-in BigQuery</title><style>body{margin:0;font:13px system-ui,sans-serif;color:#1c1917;background:#fafaf9}header{padding:14px 20px;border-bottom:1px solid #e7e5e4;background:#fff;display:flex;gap:12px;align-items:center}header b{font-size:15px;font-family:ui-monospace,monospace}header span{font-size:12px;color:#78716c;background:#f5f5f4;border:1px solid #e7e5e4;border-radius:4px;padding:2px 6px}table{border-collapse:collapse;margin:16px 20px;background:#fff}td,th{border:1px solid #e7e5e4;padding:6px 12px;text-align:left;white-space:nowrap}th{background:#f5f5f4;font-family:ui-monospace,monospace;font-weight:500}p{margin:0 20px;color:#78716c}</style><header><b>${esc(key)}</b><span>stand-in BigQuery for this demo, not Google</span></header><table><tr>${head}</tr>${body}</table><p>${t?.rows.size ?? 0} rows</p>`;
};
const bqKey = (ref: string) => ref.split(".").slice(-2).join(".");
const job = (res: import("node:http").ServerResponse, id: string) => {
  const j = jobs.get(id)!;
  const status: Record<string, unknown> = { state: j.done ? "DONE" : "RUNNING" };
  if (j.done && j.error) status.errorResult = { reason: "invalidQuery", message: j.error };
  json(res, 200, { jobReference: { jobId: id, location: "US" }, status, statistics: j.done && j.dml ? { query: { dmlStats: j.dml } } : {} });
};
// Imports: a dry run says what a statement is, and SELECT * FROM `dataset.table` reads a table an export made.
const bqSelect = (q: string) => /^SELECT \* FROM `([^`]+)`$/i.exec(q.trim().replace(/;\s*$/, ""));
function bqDryRun(res: import("node:http").ServerResponse, q: string) {
  const text = q.trim().replace(/;\s*$/, "");
  const kind = text.includes(";") ? "SCRIPT" : (text.split(/\s+/)[0] ?? "").toUpperCase();
  if (kind === "SELECT") {
    const m = bqSelect(text);
    if (!m || !bqTables.has(bqKey(m[1]!))) return json(res, 400, { error: { code: 400, message: `Not found: Table ${m?.[1] ?? text}`, errors: [{ reason: "invalidQuery" }] } });
  }
  return json(res, 200, { status: { state: "DONE" }, statistics: { query: { statementType: kind } } });
}
function bqRunQuery(res: import("node:http").ServerResponse, q: string) {
  const t = bqTables.get(bqKey(bqSelect(q)?.[1] ?? ""));
  if (!t) return json(res, 400, { error: { code: 400, message: "Not found: Table" } });
  const rows = [...t.rows.values()].map((r) => ({ f: t.fields.map((f) => ({ v: r[f.name] ?? null })) }));
  return json(res, 200, { jobReference: { jobId: `query_${jobs.size + 1}`, location: "US" }, jobComplete: true, schema: { fields: t.fields }, totalRows: String(rows.length), rows });
}

function bigquery(req: import("node:http").IncomingMessage, res: import("node:http").ServerResponse, path: string, body: string) {
  if (req.headers.authorization !== "Bearer ya29.fake") return json(res, 401, { error: { code: 401, message: "Request had invalid authentication credentials." } });
  const m = /^\/bigquery(\/upload)?\/bigquery\/v2\/projects\/[^/]+(\/.*)$/.exec(path);
  if (!m) return json(res, 404, { error: { code: 404, message: "not found" } });
  const [, upload, rest] = m as unknown as [string, string | undefined, string];
  const parts = rest.split("/").filter(Boolean);
  if (upload && rest === "/jobs" && req.method === "POST") {
    // A resumable upload: the job now, its rows in a PUT to the session named in Location.
    const session = String(uploads.size + 1);
    uploads.set(session, body);
    res.writeHead(200, { location: `http://${req.headers.host}/bigquery/upload/bigquery/v2/projects/p/sessions/${session}` });
    return res.end();
  }
  if (upload && parts[0] === "sessions" && req.method === "PUT") {
    const meta = uploads.get(parts[1]!);
    if (meta === undefined) return json(res, 404, { error: { code: 404, message: "no such upload session" } });
    uploads.delete(parts[1]!);
    const data = body;
    const dest = (JSON.parse(meta) as { configuration: { load: { destinationTable: { datasetId: string; tableId: string } } } }).configuration.load.destinationTable;
    const t = bqTables.get(`${dest.datasetId}.${dest.tableId}`)!;
    t.rows = new Map(data.split("\n").filter(Boolean).map((l) => JSON.parse(l) as Record<string, string>).map((r) => [r.dust_row_id!, r]));
    const id = `job_${jobs.size + 1}`;
    jobs.set(id, { done: true });
    return job(res, id);
  }
  if (rest === "/jobs" && req.method === "POST") {
    const cfg = (JSON.parse(body) as { configuration: { dryRun?: boolean; query: { query: string } } }).configuration;
    if (cfg.dryRun) return bqDryRun(res, cfg.query.query);
    const q = (JSON.parse(body) as { configuration: { query: { query: string } } }).configuration.query.query;
    const mm = /^MERGE `([^`]+)` T USING `([^`]+)` S/.exec(q);
    const target = mm && bqTables.get(bqKey(mm[1]!));
    const stage = mm && bqTables.get(bqKey(mm[2]!));
    const id = `job_${jobs.size + 1}`;
    if (!target || !stage) {
      jobs.set(id, { done: false, error: "Not found: Table" });
    } else {
      let ins = 0, upd = 0, del = 0;
      for (const [rid, r] of stage.rows) (target.rows.has(rid) ? upd++ : ins++, target.rows.set(rid, { ...r, dust_exported_at: new Date().toISOString() }));
      for (const rid of [...target.rows.keys()]) if (!stage.rows.has(rid)) (target.rows.delete(rid), del++);
      jobs.set(id, { done: false, dml: { insertedRowCount: String(ins), updatedRowCount: String(upd), deletedRowCount: String(del) } });
    }
    return job(res, id);
  }
  if (rest === "/queries" && req.method === "POST") return bqRunQuery(res, (JSON.parse(body) as { query: string }).query);
  if (parts[0] === "jobs" && parts.length === 2) {
    const j = jobs.get(parts[1]!);
    if (!j) return json(res, 404, { error: { code: 404, message: "Not found: Job" } });
    j.done = true;
    return job(res, parts[1]!);
  }
  if (rest === "/datasets" && req.method === "POST") {
    const ds = JSON.parse(body) as { datasetReference: { datasetId: string } };
    datasets.set(ds.datasetReference.datasetId, "US");
    return json(res, 200, { location: "US" });
  }
  if (parts[0] === "datasets" && parts.length === 2) {
    return datasets.has(parts[1]!) ? json(res, 200, { location: datasets.get(parts[1]!) }) : json(res, 404, { error: { code: 404, message: `Not found: Dataset ${parts[1]}` } });
  }
  if (parts[0] === "datasets" && parts[2] === "tables" && parts.length === 3 && req.method === "POST") {
    const t = JSON.parse(body) as { tableReference: { tableId: string }; schema: { fields: { name: string }[] } };
    bqTables.set(`${parts[1]}.${t.tableReference.tableId}`, { fields: t.schema.fields, rows: new Map() });
    return json(res, 200, {});
  }
  if (parts[0] === "datasets" && parts[2] === "tables" && parts.length === 4) {
    const k = `${parts[1]}.${parts[3]}`;
    const t = bqTables.get(k);
    if (!t) return json(res, 404, { error: { code: 404, message: `Not found: Table ${k}` } });
    if (req.method === "DELETE") return bqTables.delete(k), res.writeHead(204).end();
    if (req.method === "PATCH") t.fields = (JSON.parse(body) as { schema: { fields: { name: string }[] } }).schema.fields;
    return json(res, 200, { schema: { fields: t.fields } });
  }
  json(res, 404, { error: { code: 404, message: "not found" } });
}

const port = Number(process.argv[2] ?? 8792);
createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://x");
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  const body = Buffer.concat(chunks).toString();
  const path = url.pathname;
  if (path === "/health") return res.end("ok");
  if (path === "/view" && url.searchParams.has("bq")) {
    res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    return res.end(viewBQ(url.searchParams.get("bq")!));
  }
  if (path === "/view") {
    res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    return res.end(view(url.searchParams.get("tab") ?? [...tabs.keys()][0]!));
  }
  await new Promise((r) => setTimeout(r, Number(process.env.FAKE_DELAY_MS ?? 0)));
  if (path === "/debug/bq") return json(res, 200, [...(bqTables.get(url.searchParams.get("table") ?? "")?.rows.values() ?? [])]);
  if (path.startsWith("/bigquery/")) return bigquery(req, res, path, body);
  if (path === "/debug/tab") return json(res, 200, tabs.get(url.searchParams.get("title") ?? "") ?? null);
  if (path === "/token") {
    const form = new URLSearchParams(body);
    if (form.get("grant_type") !== "urn:ietf:params:oauth:grant-type:jwt-bearer" || (form.get("assertion") ?? "").split(".").length !== 3) return json(res, 400, { error: "invalid_grant" });
    return json(res, 200, { access_token: "ya29.fake", expires_in: 3600, token_type: "Bearer" });
  }
  if (path === "/docs/spreadsheets/d/sheet123/export") {
    res.writeHead(200, { "content-type": "text/csv" });
    return res.end([...tabs.values()][0]!.map((r) => r.join(",")).join("\n"));
  }
  const prefix = "/sheets/v4/spreadsheets/sheet123";
  if (!path.startsWith(prefix) || req.headers.authorization !== "Bearer ya29.fake") return json(res, 404, { error: { code: 404, message: "Requested entity was not found." } });
  const rest = decodeURIComponent(path.slice(prefix.length));
  if (rest === "" && req.method === "GET") return json(res, 200, { sheets: [...tabs.keys()].map((title, i) => ({ properties: { title, sheetId: i + 1 } })) });
  if (rest === ":batchUpdate") {
    tabs.set((JSON.parse(body) as { requests: { addSheet: { properties: { title: string } } }[] }).requests[0]!.addSheet.properties.title, []);
    return json(res, 200, {});
  }
  if (rest === "/values:batchClear") {
    // 'Tab'!A<n>:ZZZ clears rows from n down; 'Tab'!<col>1:ZZZ clears columns from col on.
    for (const range of (JSON.parse(body) as { ranges: string[] }).ranges) {
      const [name, cells] = range.split("!") as [string, string];
      const grid = tabs.get(tabOf(name)) ?? [];
      const rows = /^A(\d+):ZZZ$/.exec(cells);
      const cols = /^([A-Z]+)1:ZZZ$/.exec(cells);
      if (rows) grid.length = Math.min(grid.length, Number(rows[1]) - 1);
      if (cols) {
        const col = [...cols[1]!].reduce((n, c) => n * 26 + c.charCodeAt(0) - 64, 0);
        for (const row of grid) row.length = Math.min(row.length, col - 1);
      }
    }
    return json(res, 200, {});
  }
  if (rest.startsWith("/values/")) {
    const a1 = rest.slice("/values/".length);
    const tab = tabOf(a1.replace(/:clear$/, ""));
    if (!tabs.has(tab)) return json(res, 400, { error: { code: 400, message: `Unable to parse range: ${a1}` } });
    if (a1.endsWith(":clear")) return tabs.set(tab, []), json(res, 200, {});
    if (req.method === "GET") return json(res, 200, { values: tabs.get(tab) });
    if (req.method === "PUT" && url.searchParams.get("valueInputOption") === "RAW") {
      // Written over the tab from A1, keeping what lies outside, as Google does.
      const grid = tabs.get(tab)!;
      (JSON.parse(body) as { values: string[][] }).values.forEach((row, i) => row.forEach((v, j) => ((grid[i] ??= [])[j] = v)));
      return json(res, 200, {});
    }
  }
  json(res, 404, { error: { code: 404, message: "not found" } });
}).listen(port, "127.0.0.1");
