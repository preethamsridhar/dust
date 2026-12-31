// A stand-in Snowflake SQL API (POST /api/v2/statements), so Export to Snowflake is tested without a
// Snowflake account. Like Snowflake, it accepts a key-pair JWT only for a user given that key's
// public half: POST /debug/alter-user {"user", "publicKey"} does what ALTER USER ... SET
// RSA_PUBLIC_KEY does. It runs only the statements Dust's export sends. GET /debug/table?name=DB.S.T
// shows a table's rows, and /view?table=… shows them as a page (plainly labelled a stand-in) for
// recorded demos. FAKE_DELAY_MS slows every answer down.
import { createHash, createPublicKey, verify } from "node:crypto";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

type Table = { columns: string[]; rows: Map<string, Record<string, string | null>> };
const users = new Map<string, Buffer>(); // USER -> public key (DER)
const schemas = new Set<string>();
const tables = new Map<string, Table>();
const results = new Map<string, { status: number; body: Record<string, unknown>; pending?: boolean }>();
let handles = 0;

const json = (res: ServerResponse, status: number, body: unknown) => {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
};
const esc = (s: string) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]!);
const read = (req: IncomingMessage) =>
  new Promise<string>((ok) => {
    let d = "";
    req.on("data", (c) => (d += c)).on("end", () => ok(d));
  });

function authorized(req: IncomingMessage): boolean {
  if (req.headers["x-snowflake-authorization-token-type"] !== "KEYPAIR_JWT") return false;
  const raw = (req.headers.authorization ?? "").replace(/^Bearer /, "");
  const [h, p, s] = raw.split(".");
  if (!h || !p || !s) return false;
  try {
    const head = JSON.parse(Buffer.from(h, "base64url").toString());
    const claims = JSON.parse(Buffer.from(p, "base64url").toString()) as { iss: string; sub: string; iat: number; exp: number };
    if (head.alg !== "RS256") return false;
    const user = claims.sub.split(".").pop()!;
    const der = users.get(user);
    if (!der) return false;
    const key = createPublicKey({ key: der, format: "der", type: "spki" });
    if (!verify("sha256", Buffer.from(`${h}.${p}`), key, Buffer.from(s, "base64url"))) return false;
    const fp = "SHA256:" + createHash("sha256").update(der).digest("base64");
    const now = Date.now() / 1000;
    return claims.iss === `${claims.sub}.${fp}` && claims.exp > now && claims.exp - claims.iat <= 3600;
  } catch {
    return false;
  }
}

const id = `"(?:[^"]|"")+"`;
const fq = `${id}\\.${id}\\.${id}`;
const unquote = (s: string) => [...s.matchAll(new RegExp(id, "g"))].map((m) => m[0].slice(1, -1).replaceAll('""', '"')).join(".");
const names = (s: string) => [...s.matchAll(new RegExp(id, "g"))].map((m) => unquote(m[0]));
const ok = (extra: Record<string, unknown> = {}) => ({ status: 200, body: { code: "090001", sqlState: "00000", message: "Statement executed successfully.", ...extra } });
const fail = (message: string) => ({ status: 422, body: { code: "002003", sqlState: "02000", message } });
const stats = (i: number, u: number, d: number) => ({ stats: { numRowsInserted: i, numRowsUpdated: u, numRowsDeleted: d } });

// Imports: EXPLAIN SELECT * FROM (q) compiles only a query, and SELECT * FROM DB.SCHEMA.TABLE reads a table an
// export made.
const selectAll = /^SELECT \* FROM ([A-Za-z0-9_]+\.[A-Za-z0-9_]+\.[A-Za-z0-9_]+)$/i;
function explain(q: string) {
  if (split(q).length > 1) return fail("SQL compilation error: syntax error line 1 at position 30 unexpected ';'.");
  const word = (q.split(/\s+/)[0] ?? "").toUpperCase();
  if (word !== "SELECT" && word !== "WITH") return fail(`SQL compilation error: syntax error line 1 at position 22 unexpected '${word}'.`);
  const m = q.match(selectAll);
  if (!m || !tables.has(m[1]!.toUpperCase())) return fail(`SQL compilation error: Object '${m?.[1] ?? q}' does not exist or not authorized.`);
  return ok({ data: [] });
}

function exec(sql: string, binds: string[]) {
  let m: RegExpMatchArray | null;
  if ((m = sql.match(/^EXPLAIN SELECT \* FROM \(([\s\S]*)\)$/))) return explain(m[1]!.trim());
  if ((m = sql.match(selectAll))) {
    const t = tables.get(m[1]!.toUpperCase());
    if (!t) return fail(`SQL compilation error: Object '${m[1]}' does not exist or not authorized.`);
    const data = [...t.rows.values()].map((r) => t.columns.map((c) => r[c] ?? null));
    return ok({ resultSetMetaData: { numRows: data.length, format: "jsonv2", rowType: t.columns.map((name) => ({ name, type: "text" })), partitionInfo: [{ rowCount: data.length }] }, data });
  }
  if ((m = sql.match(new RegExp(`^CREATE SCHEMA IF NOT EXISTS (${id})\\.(${id})$`)))) {
    schemas.add(`${unquote(m[1]!)}.${unquote(m[2]!)}`);
    return ok();
  }
  if ((m = sql.match(new RegExp(`^SELECT "COLUMN_NAME" FROM (${id})\\."INFORMATION_SCHEMA"\\."COLUMNS" WHERE "TABLE_SCHEMA" = \\? AND "TABLE_NAME" = \\? ORDER BY "ORDINAL_POSITION"$`)))) {
    const t = tables.get(`${unquote(m[1]!)}.${binds[0]}.${binds[1]}`);
    return ok({ data: (t?.columns ?? []).map((c) => [c]) });
  }
  if ((m = sql.match(new RegExp(`^CREATE (TRANSIENT )?TABLE (${fq}) \\((.*)\\)( DATA_RETENTION_TIME_IN_DAYS = 0)?$`)))) {
    const key = unquote(m[2]!);
    if (tables.has(key)) return fail(`SQL compilation error: Object '${key}' already exists.`);
    if (!schemas.has(key.slice(0, key.lastIndexOf(".")))) return fail("SQL compilation error: Schema does not exist or not authorized.");
    tables.set(key, { columns: names(m[3]!), rows: new Map() });
    return ok();
  }
  if ((m = sql.match(new RegExp(`^ALTER TABLE (${fq}) ADD COLUMN (${id}) VARCHAR$`)))) {
    tables.get(unquote(m[1]!))?.columns.push(unquote(m[2]!));
    return ok();
  }
  if ((m = sql.match(new RegExp(`^INSERT INTO (${fq}) \\((.*)\\) SELECT (.*) FROM TABLE\\(FLATTEN\\(INPUT => PARSE_JSON\\(\\?\\)\\)\\) f$`)))) {
    const t = tables.get(unquote(m[1]!));
    if (!t) return fail("Table does not exist");
    const cols = names(m[2]!);
    const rows = JSON.parse(binds[0] ?? "[]") as (string | null)[][];
    for (const r of rows) t.rows.set(r[0]!, Object.fromEntries(cols.map((c, i) => [c, r[i] ?? null])));
    return ok(stats(rows.length, 0, 0));
  }
  if ((m = sql.match(new RegExp(`^DROP TABLE IF EXISTS (${fq})$`)))) {
    tables.delete(unquote(m[1]!));
    return ok();
  }
  return fail(`the stand-in doesn't know this statement: ${sql}`);
}

// BEGIN; MERGE ...; DELETE ...; COMMIT, as one transaction.
function transaction(stmts: string[]) {
  const mm = stmts[1]?.match(
    new RegExp(`^MERGE INTO (${fq}) t USING (${fq}) s ON t\\."DUST_ROW_ID" = s\\."DUST_ROW_ID"(?: WHEN MATCHED AND \\((.*)\\) THEN UPDATE SET (.*))? WHEN NOT MATCHED THEN INSERT \\((.*)\\) VALUES \\((.*)\\)$`),
  );
  if (stmts.length !== 4 || stmts[0] !== "BEGIN" || stmts[3] !== "COMMIT" || !mm) return fail("the stand-in runs only BEGIN; MERGE; DELETE; COMMIT");
  const target = tables.get(unquote(mm[1]!));
  const stage = tables.get(unquote(mm[2]!));
  if (!target || !stage) return fail("Table does not exist");
  const now = new Date().toISOString();
  let ins = 0;
  let upd = 0;
  let del = 0;
  const updates = mm[4] ? names(mm[4]).filter((_, i) => i % 2 === 0) : [];
  for (const [rid, s] of stage.rows) {
    const t = target.rows.get(rid);
    if (!t) {
      target.rows.set(rid, { ...s, DUST_EXPORTED_AT: now });
      ins++;
    } else if (updates.some((c) => c !== "DUST_EXPORTED_AT" && (t[c] ?? null) !== (s[c] ?? null))) {
      for (const c of updates) t[c] = c === "DUST_EXPORTED_AT" ? now : (s[c] ?? null);
      upd++;
    }
  }
  for (const rid of [...target.rows.keys()]) {
    if (!stage.rows.has(rid)) {
      target.rows.delete(rid);
      del++;
    }
  }
  const list = [ok(), ok(stats(ins, upd, 0)), ok(stats(0, 0, del)), ok()].map((r) => {
    const h = handle();
    results.set(h, { ...r, body: { ...r.body, statementHandle: h } });
    return h;
  });
  return ok({ statementHandles: list });
}

const handle = () => `01b2c3d4-0000-0000-0000-${String(++handles).padStart(12, "0")}`;
const split = (sql: string) => sql.split(/;\s*/).map((s) => s.trim()).filter(Boolean);

const view = (key: string) => {
  const t = tables.get(key);
  const cols = (t?.columns ?? []).filter((c) => c !== "DUST_EXPORTED_AT");
  const head = cols.map((c) => `<th>${esc(c)}</th>`).join("");
  const body = [...(t?.rows.values() ?? [])].map((r) => `<tr>${cols.map((c) => `<td>${esc(r[c] ?? "")}</td>`).join("")}</tr>`).join("");
  return `<!doctype html><meta charset=utf-8><title>Stand-in warehouse</title><style>body{margin:0;font:13px system-ui,sans-serif;color:#1c1917;background:#fafaf9}header{padding:14px 20px;border-bottom:1px solid #e7e5e4;background:#fff;display:flex;gap:12px;align-items:center}header b{font-size:15px}header span{font-size:12px;color:#78716c;background:#f5f5f4;border:1px solid #e7e5e4;border-radius:4px;padding:2px 6px}pre{margin:16px 20px 0;color:#57534e}table{border-collapse:collapse;margin:12px 20px;background:#fff}td,th{border:1px solid #e7e5e4;padding:6px 12px;text-align:left;white-space:nowrap}th{background:#f5f5f4;font-weight:600}</style><header><b>Warehouse worksheet</b><span>stand-in warehouse for this demo, not Snowflake</span></header><pre>SELECT * FROM ${esc(key)};</pre><table><tr>${head}</tr>${body}</table>`;
};

const delay = Number(process.env.FAKE_DELAY_MS ?? 0);
createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://x");
  if (url.pathname === "/health") return json(res, 200, { ok: true });
  if (url.pathname === "/debug/alter-user" && req.method === "POST") {
    const { user, publicKey } = JSON.parse(await read(req)) as { user: string; publicKey: string };
    users.set(user.toUpperCase(), Buffer.from(publicKey, "base64"));
    return json(res, 200, { ok: true });
  }
  if (url.pathname === "/debug/table") {
    const t = tables.get(url.searchParams.get("name") ?? "");
    return json(res, t ? 200 : 404, t ? [...t.rows.values()] : { error: "no such table" });
  }
  if (url.pathname === "/view") {
    res.writeHead(200, { "content-type": "text/html" });
    return res.end(view(url.searchParams.get("table") ?? ""));
  }
  if (delay) await new Promise((r) => setTimeout(r, delay));
  if (!authorized(req)) return json(res, 401, { code: "390144", message: "JWT token is invalid." });
  if (req.method === "GET" && url.pathname.startsWith("/api/v2/statements/")) {
    const r = results.get(url.pathname.split("/").pop()!);
    if (!r) return json(res, 404, { message: "Statement not found" });
    r.pending = false;
    return json(res, r.status, r.body);
  }
  if (req.method === "POST" && url.pathname === "/api/v2/statements") {
    const body = JSON.parse(await read(req)) as { statement: string; bindings?: Record<string, { type: string; value: string }>; parameters?: Record<string, string> };
    const binds = Object.keys(body.bindings ?? {})
      .sort((a, b) => Number(a) - Number(b))
      .map((k) => body.bindings![k]!.value);
    const stmts = split(body.statement);
    const r =
      stmts.length > 1
        ? body.parameters?.MULTI_STATEMENT_COUNT === String(stmts.length)
          ? transaction(stmts)
          : fail(`Actual statement count ${stmts.length} did not match the desired statement count 1.`)
        : exec(body.statement, binds);
    const h = handle();
    results.set(h, { ...r, body: { ...r.body, statementHandle: h } });
    // The transaction runs asynchronously, as long ones do: Dust has to follow its handle.
    if (stmts.length > 1 && r.status === 200) return json(res, 202, { code: "333334", message: "Asynchronous execution in progress.", statementHandle: h, statementStatusUrl: `/api/v2/statements/${h}` });
    return json(res, r.status, results.get(h)!.body);
  }
  json(res, 404, { message: "not found" });
}).listen(Number(process.argv[2] ?? 8803), "127.0.0.1");
