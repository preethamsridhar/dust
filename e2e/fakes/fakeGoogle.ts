// A stand-in Google: the OAuth token endpoint, the Sheets API calls Dust makes and the public CSV
// export, for one spreadsheet, "sheet123", so Google Sheets import and export are tested without a
// Google account. GET /debug/tab?title=… shows what a tab holds.
import { createServer } from "node:http";

const tabs = new Map<string, string[][]>([
  ["Leads", [["Name", "Company"], ["Ada Lovelace", "Analytical Engines"], ["Grace Hopper", "Compilers Inc"]]],
]);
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
