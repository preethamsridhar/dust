// A stand-in Google: the OAuth token endpoint, the Sheets API calls Dust makes and the public CSV
// export, for one spreadsheet, "sheet123", so Google Sheets import and export are tested without a
// Google account. GET /debug/tab?title=… shows what a tab holds, and GET /view?tab=… shows it as a
// page (plainly labelled a stand-in) for recorded demos. A JSON file of {"Tab": [[...rows]]} given as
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

const port = Number(process.argv[2] ?? 8792);
createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://x");
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  const body = Buffer.concat(chunks).toString();
  const path = url.pathname;
  if (path === "/health") return res.end("ok");
  if (path === "/view") {
    res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    return res.end(view(url.searchParams.get("tab") ?? [...tabs.keys()][0]!));
  }
  await new Promise((r) => setTimeout(r, Number(process.env.FAKE_DELAY_MS ?? 0)));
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
