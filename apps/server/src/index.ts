import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { serve } from "@hono/node-server";
import { ClaudeResearcher } from "./ai.ts";
import { createApp } from "./app.ts";
import { CrmPusher } from "./crm.ts";
import { Store } from "./db.ts";
import { InboundHooks } from "./hooks.ts";
import { EventBus, Runner } from "./runner.ts";
import { Scheduler } from "./scheduler.ts";
import { Settings } from "./settings.ts";
import { SignalHub } from "./signals.ts";

const here = fileURLToPath(new URL(".", import.meta.url));
const port = Number(process.env.PORT ?? 8787);
const host = process.env.HOST ?? "127.0.0.1";
const dbPath = resolve(process.env.DUST_DB ?? "data/dust.db");
const webDir = resolve(process.env.DUST_WEB_DIR ?? resolve(here, "../../web/dist"));
const token = process.env.DUST_TOKEN || undefined;

if (host !== "127.0.0.1" && host !== "localhost" && !token) {
  console.warn("warning: listening on a public interface without DUST_TOKEN; anyone who can reach it can use your API keys");
}

const store = new Store(dbPath);
const reset = store.resetStuckCells();
if (reset) console.log(`reset ${reset} row(s) left mid-run by the last shutdown`);

const settings = new Settings(store);
const bus = new EventBus();
const signals = new SignalHub({ store, bus, settings });
const runner = new Runner({ store, settings, bus, makeResearcher: (key) => new ClaudeResearcher(key), onSignal: (s) => signals.record(s) });
const scheduler = new Scheduler({ store, runner });
scheduler.start();
const cutOff = store.failRunningPushes();
if (cutOff) console.log(`marked ${cutOff} CRM push(es) cut off by the last shutdown as failed`);
// DUST_HUBSPOT_API_URL points pushes at a stand-in HubSpot (the browser tests use one). Server-side only.
// DUST_SALESFORCE_API_URL does the same for Salesforce (it replaces the My Domain URL).
const crm = new CrmPusher({
  store,
  settings,
  bus,
  baseUrl: process.env.DUST_HUBSPOT_API_URL || undefined,
  salesforceUrl: process.env.DUST_SALESFORCE_API_URL || undefined,
});
const hooks = new InboundHooks({ store, runner, bus });
const mcp = !/^(0|off|false|no)$/i.test(process.env.DUST_MCP ?? "");
const allowedHosts = (process.env.DUST_ALLOWED_HOSTS ?? "").split(",").map((h) => h.trim()).filter(Boolean);
const app = createApp({ store, settings, runner, bus, scheduler, crm, hooks, token, webDir, mcp, allowedHosts });

const server = serve({ fetch: app.fetch, port, hostname: host }, (info) => {
  console.log(`dust listening on http://${host === "0.0.0.0" ? "localhost" : host}:${info.port}`);
  console.log(`database: ${dbPath}`);
  if (mcp) console.log(`MCP server: http://${host === "0.0.0.0" ? "localhost" : host}:${info.port}/mcp${token ? " (needs DUST_TOKEN)" : ""}`);
});

const shutdown = () => {
  scheduler.stop();
  server.close();
  store.close();
  process.exit(0);
};
process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);
