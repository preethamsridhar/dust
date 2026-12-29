// Boots the *built* Go server (apps/server/bin/dust) on a temp database and checks
// the API and the web app respond. Catches bundling mistakes unit tests can't.
// Usage: node scripts/smoke.mjs   (after `pnpm build`)

import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { dustBin } from "./dust-bin.mjs";

const port = 8900 + Math.floor(Math.random() * 90);
const dir = mkdtempSync(join(tmpdir(), "dust-smoke-"));
const base = `http://127.0.0.1:${port}`;
const started = Date.now();

const child = spawn(dustBin, [], {
  env: { ...process.env, PORT: String(port), HOST: "127.0.0.1", DUST_DB: join(dir, "smoke.db"), DUST_TOKEN: "" },
  stdio: ["ignore", "pipe", "pipe"],
});
let output = "";
child.stdout.on("data", (d) => (output += d));
child.stderr.on("data", (d) => (output += d));

const fail = (msg) => {
  console.error(`smoke: FAIL ${msg}\n--- server output ---\n${output}`);
  child.kill();
  process.exit(1);
};

async function waitForHealth() {
  for (let i = 0; i < 100; i++) {
    if (child.exitCode !== null) fail(`server exited with code ${child.exitCode}`);
    try {
      const r = await fetch(`${base}/api/health`);
      if (r.ok) return;
    } catch {
      /* not up yet */
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  fail("server did not become healthy within 10s");
}

try {
  await waitForHealth();
  const bootMs = Date.now() - started;
  if (bootMs > 5000) fail(`boot took ${bootMs}ms (budget 5000ms)`);

  const csv = "First name,Last name,Website\nAda,Lovelace,acme.io\n";
  const imp = await fetch(`${base}/api/tables/import?name=Smoke`, { method: "POST", body: csv, headers: { "content-type": "text/csv" } });
  if (imp.status !== 201) fail(`import returned ${imp.status}`);
  const table = await imp.json();

  const exp = await (await fetch(`${base}/api/tables/${table.id}/export.csv`)).text();
  if (!exp.includes("Ada,Lovelace,acme.io")) fail(`export mismatch: ${exp}`);

  const html = await fetch(`${base}/`);
  const body = await html.text();
  if (!html.ok || !body.includes('<div id="root">')) fail("web app not served at /");

  const deep = await fetch(`${base}/t/anything`);
  if (!(await deep.text()).includes('<div id="root">')) fail("SPA fallback not served");

  // MCP: a real tool call over Streamable HTTP, within budget.
  const mcp = (id, method, params) =>
    fetch(`${base}/mcp`, {
      method: "POST",
      headers: { "content-type": "application/json", accept: "application/json, text/event-stream", "mcp-protocol-version": "2025-06-18" },
      body: JSON.stringify({ jsonrpc: "2.0", id, method, params }),
    });
  const init = await mcp(1, "initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "smoke", version: "1" } });
  if (init.status !== 200) fail(`MCP initialize returned ${init.status}: ${await init.text()}`);
  const mcpStarted = Date.now();
  const listed = await mcp(2, "tools/call", { name: "list_tables", arguments: {} });
  const listedText = await listed.text();
  if (listed.status !== 200 || !listedText.includes("Smoke")) fail(`MCP list_tables: ${listed.status} ${listedText}`);
  if (Date.now() - mcpStarted > 500) fail(`MCP list_tables took ${Date.now() - mcpStarted}ms (budget 500ms)`);

  const missing = await fetch(`${base}/api/nope`);
  if (missing.status !== 404) fail(`unknown API route returned ${missing.status}`);

  console.log(`smoke: OK (boot ${bootMs}ms)`);
} finally {
  child.kill();
  await new Promise((r) => setTimeout(r, 200));
  rmSync(dir, { recursive: true, force: true });
}
