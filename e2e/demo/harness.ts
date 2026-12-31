// What every demo scene uses: the built Dust server and the stand-ins it talks to (Claude, Google,
// the enrichment providers, HubSpot and Salesforce), a visible cursor and captions, recording a
// scene as a GIF and a WebM video, and a terminal pane that runs real `dust` commands and real MCP
// calls beside the app.
import { spawn, type ChildProcess } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium, type BrowserContext, type FrameLocator, type Locator, type Page } from "@playwright/test";
import gifenc from "gifenc"; // CommonJS: no named exports in Node
const { applyPalette, GIFEncoder, quantize } = gifenc;
import jpeg from "jpeg-js";
import { dustBin } from "../../scripts/dust-bin.mjs";

export const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
export const OUT = join(root, "demos");
const PORT = Number(process.env.DEMO_PORT ?? 8795); // never the 8787 a local Dust may be using
const ANTHROPIC = PORT - 10;
const GOOGLE = PORT - 9;
const PROVIDERS = PORT - 11;
const HUBSPOT = PORT - 12;
const SALESFORCE = PORT - 13;
const SNOWFLAKE = PORT - 14;
export const BASE = `http://127.0.0.1:${PORT}`;
export const STANDIN = `http://127.0.0.1:${PROVIDERS}`;
export const SHEET_VIEW = `http://127.0.0.1:${GOOGLE}/view`;
export const HUBSPOT_URL = `http://127.0.0.1:${HUBSPOT}`;
export const SALESFORCE_URL = `http://127.0.0.1:${SALESFORCE}`;
export const SNOWFLAKE_URL = `http://127.0.0.1:${SNOWFLAKE}`;
export const SHEET = "https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1";
export const SERVICE_ACCOUNT = "dust@lead-lists.iam.gserviceaccount.example";
const VIEWPORT = { width: 1440, height: 900 };
const GIF_WIDTH = 1000;

// Fictional people at .example companies.
export const LEADS = [
  ["First name", "Last name", "Title", "Website", "Email", "Employees"],
  ["Ada", "Lovelace", "VP Sales", "https://www.acme.example/about", "ada@acme.example", "1200"],
  ["Grace", "Hopper", "Engineer", "https://globex.example", "", "40"],
  ["Alan", "Turing", "VP Engineering", "https://initech.example/team", "alan@initech.example", "800"],
  ["Katherine", "Johnson", "Head of Ops", "https://umbrella.example", "katherine@umbrella.example", "300"],
  ["Edsger", "Dijkstra", "CTO", "https://hooli.example", "", "2500"],
];
export const csv = (rows: string[][]) => rows.map((r) => r.map((v) => (/[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v)).join(",")).join("\n") + "\n";

export const work = mkdtempSync(join(tmpdir(), "dust-demo-"));
const children: ChildProcess[] = [];

function start(command: string, args: string[], env: Record<string, string> = {}) {
  const child = spawn(command, args, { cwd: join(root, "e2e"), env: { ...process.env, ...env }, stdio: ["ignore", "ignore", "inherit"] });
  children.push(child);
}

async function healthy(url: string) {
  for (let i = 0; i < 100; i++) {
    if (await fetch(url).then((r) => r.ok, () => false)) return;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`${url} didn't come up`);
}

export async function api(method: string, path: string, body?: unknown, csvText?: string) {
  const res = await fetch(`${BASE}/api${path}`, {
    method,
    headers: { "content-type": csvText ? "text/csv" : "application/json" },
    body: csvText ?? (body === undefined ? undefined : JSON.stringify(body)),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  const text = await res.text();
  return (text ? JSON.parse(text) : {}) as Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any
}

export async function importTable(name: string, rows = LEADS) {
  return api("POST", `/tables/import?name=${encodeURIComponent(name)}`, undefined, csv(rows));
}

/** Column ids of a table by name. */
export async function columnIds(tableId: string): Promise<Record<string, string>> {
  const snap = await api("GET", `/tables/${tableId}`);
  return Object.fromEntries((snap.columns as { id: string; name: string }[]).map((c) => [c.name, c.id]));
}

/** Starts the stand-ins and Dust on a throwaway database, with demo keys for every provider. */
export async function startStack() {
  writeFileSync(join(work, "sheet.json"), JSON.stringify({ "Prospects Q1": LEADS }));
  start("node", ["fakes/fakeAnthropic.ts", String(ANTHROPIC)], { FAKE_DELAY_MS: "900", FAKE_DEMO: "1" });
  start("node", ["fakes/fakeGoogle.ts", String(GOOGLE), join(work, "sheet.json")], { FAKE_DELAY_MS: "250" });
  start("node", ["fakes/fakeProviders.ts", String(PROVIDERS)], { FAKE_DELAY_MS: "350" });
  start("node", ["fakes/fakeHubspot.ts", String(HUBSPOT)]);
  start("node", ["fakes/fakeSalesforce.ts", String(SALESFORCE)]);
  start("node", ["fakes/fakeSnowflake.ts", String(SNOWFLAKE)], { FAKE_DELAY_MS: "250" });
  start(dustBin, [], {
    PORT: String(PORT), HOST: "127.0.0.1", DUST_DB: join(work, "demo.db"), DUST_TOKEN: "",
    ANTHROPIC_BASE_URL: `http://127.0.0.1:${ANTHROPIC}`,
    DUST_GOOGLE_SHEETS_URL: `http://127.0.0.1:${GOOGLE}/sheets`, DUST_GOOGLE_DOCS_URL: `http://127.0.0.1:${GOOGLE}/docs`, DUST_BIGQUERY_URL: `http://127.0.0.1:${GOOGLE}/bigquery`, DUST_SNOWFLAKE_API_URL: SNOWFLAKE_URL,
    // Export to Postgres is recorded only when a throwaway database is given (see demos/README.md).
    ...(process.env.DEMO_POSTGRES_URL ? { DUST_POSTGRES_URL: process.env.DEMO_POSTGRES_URL } : {}),
    DUST_OIDC_ISSUER: `${STANDIN}/idp`, DUST_OIDC_CLIENT_ID: "dust-e2e", DUST_OIDC_CLIENT_SECRET: "e2e-secret", DUST_OIDC_NAME: "Acme SSO",
    DUST_OIDC_ALLOWED_DOMAINS: "acme.example", DUST_OIDC_DEFAULT_ROLE: "editor",
    DUST_SCIM_TOKEN: "demo-scim-token",
    DUST_STANDIN_URL: STANDIN, DUST_DATABRICKS_API_URL: STANDIN + "/databricks", DUST_PIPEDRIVE_API_URL: STANDIN + "/pipedrive/api/v2", PIPEDRIVE_API_TOKEN: "pd-e2e-token", DUST_ATTIO_API_URL: STANDIN + "/attio", ATTIO_API_TOKEN: "attio-e2e-token", HUNTER_API_KEY: "demo", ZEROBOUNCE_API_KEY: "demo", APOLLO_API_KEY: "demo", PDL_API_KEY: "demo", OCEAN_API_KEY: "demo", G2_API_TOKEN: "demo", COMPANIES_HOUSE_API_KEY: "demo", SMARTLEAD_API_KEY: "demo", REPLYIO_API_KEY: "demo", HEYREACH_API_KEY: "demo", SALESLOFT_API_KEY: "demo", META_ACCESS_TOKEN: "demo", LINKEDIN_ADS_TOKEN: "demo", GOOGLE_ADS_ACCOUNT_ID: "123-456-7890", OUTREACH_CLIENT_ID: "demo-outreach-app", OUTREACH_CLIENT_SECRET: "demo", DUST_SECRET_PRICING_KEY: "demo-pricing-key",
    HUBSPOT_ACCESS_TOKEN: "pat-na1-test", DUST_HUBSPOT_API_URL: HUBSPOT_URL,
    SALESFORCE_DOMAIN: "acme.my.salesforce.com", SALESFORCE_CLIENT_ID: "3MVG9test", SALESFORCE_CLIENT_SECRET: "test-secret", DUST_SALESFORCE_API_URL: SALESFORCE_URL,
  });
  await Promise.all([BASE + "/api/health", ...[ANTHROPIC, GOOGLE, PROVIDERS, HUBSPOT, SALESFORCE, SNOWFLAKE].map((p) => `http://127.0.0.1:${p}/health`)].map(healthy));
  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  await api("PUT", "/settings", {
    keys: {
      anthropic: "sk-ant-demo",
      google: JSON.stringify({ type: "service_account", client_email: SERVICE_ACCOUNT, project_id: "acme-analytics", private_key: privateKey.export({ type: "pkcs8", format: "pem" }), token_uri: `http://127.0.0.1:${GOOGLE}/token` }),
    },
  });
}

export async function stopStack() {
  for (const c of children) c.kill();
  await new Promise((r) => setTimeout(r, 300));
  try {
    rmSync(work, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 });
  } catch (err) {
    console.warn(`could not remove ${work}: ${(err as Error).message}`);
  }
}

// ---------------------------------------------------------------- cursor and captions

// A visible cursor (headless Chrome draws none) and a caption line, in the top page only.
const overlay = () => {
  if (window.top !== window) return;
  const install = () => {
    const cursor = document.createElement("div");
    cursor.innerHTML =
      '<svg width="22" height="22" viewBox="0 0 24 24"><path d="M4 2l15 10.5-6.6 1.3L16 21l-3 1.4-3.6-7.2L4 19z" fill="#1c1917" stroke="#fff" stroke-width="1.6" stroke-linejoin="round"/></svg>';
    Object.assign(cursor.style, { position: "fixed", left: "0", top: "0", zIndex: "2147483647", pointerEvents: "none", transform: "translate(-100px,-100px)" });
    const ring = document.createElement("div");
    Object.assign(ring.style, {
      position: "fixed", left: "0", top: "0", width: "34px", height: "34px", margin: "-17px 0 0 -17px", borderRadius: "50%",
      border: "2px solid #d97706", zIndex: "2147483646", pointerEvents: "none", opacity: "0", transition: "opacity .35s, transform .35s",
    });
    const caption = document.createElement("div");
    Object.assign(caption.style, {
      position: "fixed", left: "50%", bottom: "26px", transform: "translateX(-50%)", zIndex: "2147483645", pointerEvents: "none",
      background: "rgba(28,25,23,.92)", color: "#fafaf9", font: "500 17px/1.4 system-ui,sans-serif", padding: "10px 18px",
      borderRadius: "10px", maxWidth: "80%", textAlign: "center", opacity: "0", transition: "opacity .3s",
    });
    document.body.append(ring, cursor, caption);
    addEventListener("mousemove", (e) => (cursor.style.transform = `translate(${e.clientX - 3}px,${e.clientY - 2}px)`), true);
    addEventListener("mousedown", (e) => {
      ring.style.transition = "none";
      Object.assign(ring.style, { left: `${e.clientX}px`, top: `${e.clientY}px`, opacity: "1", transform: "scale(.4)" });
      requestAnimationFrame(() => {
        ring.style.transition = "opacity .45s, transform .45s";
        Object.assign(ring.style, { opacity: "0", transform: "scale(1.2)" });
      });
    }, true);
    (window as unknown as { __caption: (t: string) => void }).__caption = (t) => {
      caption.textContent = t;
      caption.style.opacity = t ? "1" : "0";
    };
  };
  if (document.body) install();
  else addEventListener("DOMContentLoaded", install);
};

export const pause = (page: Page, ms: number) => page.waitForTimeout(ms);
export const caption = (page: Page, text: string) => page.evaluate((t) => (window as unknown as { __caption: (t: string) => void }).__caption(t), text);

export async function moveTo(page: Page, target: Locator) {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  if (!box) throw new Error("not on screen");
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 22 });
  await pause(page, 180);
}
export async function click(page: Page, target: Locator) {
  await moveTo(page, target);
  await target.click();
  await pause(page, 350);
}
export async function type(page: Page, target: Locator, text: string) {
  await click(page, target);
  await target.pressSequentially(text, { delay: 55 });
  await pause(page, 400);
}
/** A grid cell: row 1 is the first data row. */
export const cell = (page: Page | FrameLocator, row: number, col: number) => page.getByRole("row").nth(row).getByRole("gridcell").nth(col);

// ---------------------------------------------------------------- recording

/** Records one scene: its own context (so its own Playwright video) and a screencast for the GIF. */
export async function record(name: string, play: (page: Page) => Promise<void>) {
  const browser = await chromium.launch();
  const videoDir = join(work, `video-${name}`);
  const context: BrowserContext = await browser.newContext({ viewport: VIEWPORT, baseURL: BASE, recordVideo: { dir: videoDir, size: VIEWPORT } });
  await context.addInitScript(overlay);
  const page = await context.newPage();
  const frames: { data: Buffer; at: number }[] = [];
  const cdp = await context.newCDPSession(page);
  cdp.on("Page.screencastFrame", (f) => {
    frames.push({ data: Buffer.from(f.data, "base64"), at: f.metadata.timestamp ?? Date.now() / 1000 });
    void cdp.send("Page.screencastFrameAck", { sessionId: f.sessionId }).catch(() => {});
  });
  await page.goto("about:blank");
  await cdp.send("Page.startScreencast", { format: "jpeg", quality: 90, maxWidth: GIF_WIDTH, maxHeight: Math.round((GIF_WIDTH * VIEWPORT.height) / VIEWPORT.width) });
  try {
    await play(page);
    await pause(page, 1500);
  } catch (err) {
    await page.screenshot({ path: join(root, "e2e", "test-results", `demo-${name}-failed.png`) }).catch(() => {});
    throw err;
  } finally {
    await cdp.send("Page.stopScreencast").catch(() => {});
  }
  const video = page.video();
  await context.close();
  mkdirSync(join(OUT, "videos"), { recursive: true });
  mkdirSync(join(OUT, "gifs"), { recursive: true });
  await video?.saveAs(join(OUT, "videos", `${name}.webm`)); // before the browser closes
  await browser.close();
  const gif = encodeGif(frames.slice(1)); // the first frame is the blank page
  writeFileSync(join(OUT, "gifs", `${name}.gif`), gif);
  console.log(`${name}: ${frames.length} frames, GIF ${(gif.length / 1e6).toFixed(1)} MB`);
}

/**
 * The screencast as a GIF: one 255-color palette for the whole scene, at most ~12 frames a second,
 * and each frame only the pixels that changed (the rest transparent over the frame before), which
 * keeps a mostly still UI small.
 */
function encodeGif(frames: { data: Buffer; at: number }[]): Uint8Array {
  const kept: { rgba: Uint8Array; at: number }[] = [];
  for (const f of frames) {
    if (kept.length && f.at - kept.at(-1)!.at < 0.08) continue;
    kept.push({ rgba: jpeg.decode(f.data, { useTArray: true, formatAsRGBA: true }).data, at: f.at });
  }
  const { width, height } = jpeg.decode(frames[0]!.data, { useTArray: true });
  const sample = kept.filter((_, i) => i % Math.max(1, Math.floor(kept.length / 16)) === 0);
  const pool = new Uint8Array(sample.reduce((n, f) => n + f.rgba.length, 0));
  sample.reduce((off, f) => (pool.set(f.rgba, off), off + f.rgba.length), 0);
  const palette = quantize(pool, 255);
  while (palette.length < 255) palette.push([0, 0, 0]);
  palette.push([255, 0, 255]); // 255: transparent, "same as before"
  const gif = GIFEncoder();
  let shown: Uint8Array | null = null;
  kept.forEach((f, i) => {
    const index = applyPalette(f.rgba, palette);
    const delay = i + 1 < kept.length ? Math.max(20, (kept[i + 1]!.at - f.at) * 1000) : 2500;
    if (!shown) {
      gif.writeFrame(index, width, height, { palette, delay });
      shown = index;
      return;
    }
    const out = new Uint8Array(index.length);
    for (let p = 0; p < index.length; p++) {
      if (index[p] === shown[p]) out[p] = 255;
      else (out[p] = index[p]!), (shown[p] = index[p]!);
    }
    gif.writeFrame(out, width, height, { delay, transparent: true, transparentIndex: 255, dispose: 1 });
  });
  gif.finish();
  return gif.bytes();
}

// ---------------------------------------------------------------- terminal beside the app

const STAGE = (title: string, app: string) => `<!doctype html><html><head><style>
  * { box-sizing: border-box; }
  body { margin: 0; display: flex; height: 100vh; background: #0c0a09; font-family: system-ui, sans-serif; }
  #term { width: 600px; display: flex; flex-direction: column; background: #1c1917; border-right: 1px solid #44403c; }
  #bar { display: flex; align-items: center; gap: 7px; padding: 10px 14px; background: #292524; color: #a8a29e; font-size: 13px; }
  #bar i { width: 11px; height: 11px; border-radius: 50%; background: #57534e; display: inline-block; }
  #bar span { margin-left: 8px; }
  #log { flex: 1; overflow: hidden; padding: 14px 16px 90px; font: 13.5px/1.55 ui-monospace, "Cascadia Mono", Consolas, monospace; color: #e7e5e4; white-space: pre-wrap; word-break: break-word; }
  .cmd { color: #fafaf9; margin-top: 10px; } .cmd b { color: #f59e0b; font-weight: 600; }
  .out { color: #d6d3d1; } .err { color: #a8a29e; } .note { color: #84cc16; margin-top: 10px; }
  .call { color: #fafaf9; margin-top: 10px; } .call b { color: #38bdf8; font-weight: 600; } .res { color: #a8a29e; }
  .fail { color: #f87171; }
  iframe { flex: 1; border: 0; background: #fff; }
</style></head><body><div id="term"><div id="bar"><i></i><i></i><i></i><span>${title}</span></div><div id="log"></div></div>
<iframe src="${app}"></iframe></body></html>`;

/** A terminal on the left that types and runs real commands, and the app on the right. */
export class Terminal {
  readonly page: Page;
  readonly app: FrameLocator;
  constructor(page: Page) {
    this.page = page;
    this.app = page.frameLocator("iframe");
  }
  static async open(page: Page, title: string, appPath = "/") {
    // The stage is served from the app's own origin (Playwright answers it), so the app loads in its frame.
    await page.route(`${BASE}/__demo-stage`, (route) => route.fulfill({ contentType: "text/html", body: STAGE(title, BASE + appPath) }));
    await page.goto(`${BASE}/__demo-stage`);
    const t = new Terminal(page);
    await t.app.getByRole("button", { name: "New table" }).waitFor();
    // The app's pane is narrow: fold its menu to the icon rail (it stays folded).
    await t.app.getByRole("navigation", { name: "Tables" }).getByRole("button", { name: "Collapse sidebar" }).click();
    return t;
  }
  /** Shows the app at a path, e.g. the table a command made. */
  async show(appPath: string) {
    await this.page.evaluate((u) => (document.querySelector("iframe")!.src = u), BASE + appPath);
    await this.app.getByRole("heading", { level: 1 }).first().waitFor();
  }
  /** Scrolls the app's table to its last columns, where new ones appear. */
  async scrollRight() {
    const frame = this.page.frames().find((f) => f !== this.page.mainFrame())!;
    await frame.evaluate(() => {
      for (const el of document.querySelectorAll<HTMLElement>("*")) {
        const style = getComputedStyle(el);
        if (el.scrollWidth > el.clientWidth + 4 && /auto|scroll/.test(style.overflowX)) el.scrollTo({ left: el.scrollWidth, behavior: "smooth" });
      }
    });
    await pause(this.page, 500);
  }
  async line(cls: string, html: string) {
    await this.page.evaluate(
      ([c, h]) => {
        const log = document.getElementById("log")!;
        const div = document.createElement("div");
        div.className = c!;
        div.innerHTML = h!;
        log.append(div);
        while (log.scrollHeight > log.clientHeight && log.children.length > 1) log.firstElementChild!.remove();
      },
      [cls, html],
    );
  }
  /** Types text after a prompt, a character at a time, into a new line of class cls. */
  async typed(cls: string, prompt: string, text: string) {
    await this.page.evaluate(
      async ([c, p, t]) => {
        const log = document.getElementById("log")!;
        const div = document.createElement("div");
        div.className = c!;
        div.innerHTML = p!;
        log.append(div);
        for (const ch of t!) {
          div.append(ch);
          await new Promise((r) => setTimeout(r, 32));
        }
        while (log.scrollHeight > log.clientHeight && log.children.length > 1) log.firstElementChild!.remove();
      },
      [cls, prompt, text],
    );
    await pause(this.page, 350);
  }
  note(text: string) {
    return this.line("note", esc(`# ${text}`));
  }

  /** Runs `dust <args>` for real against the demo server, showing what it prints as it prints it. */
  async dust(args: string[], opts: { expectCode?: number; cwd?: string } = {}) {
    return this.run("dust", args, opts, dustBin);
  }

  /** Runs a command for real, shown exactly as it runs, with what it prints. */
  async run(command: string, args: string[], { expectCode = 0, cwd = work } = {}, bin = command) {
    await this.typed("cmd", "<b>$</b> ", command + " " + args.map(shellQuote).join(" "));
    const child = spawn(bin, args, { cwd, env: { ...process.env, DUST_URL: BASE, DUST_TOKEN: "" } });
    let out = "";
    const show = (cls: string) => (chunk: Buffer) => {
      out += chunk.toString();
      void this.line(cls, esc(chunk.toString().replace(/\n$/, "")));
    };
    child.stdout.on("data", show("out"));
    child.stderr.on("data", show("err"));
    const code = await new Promise<number>((r) => child.on("close", (c) => r(c ?? 1)));
    if (code !== expectCode) throw new Error(`${command} ${args.join(" ")} exited ${code}: ${out}`);
    await this.scrollRight();
    await pause(this.page, 900);
    return out;
  }

  /** Calls an MCP tool for real, showing the call and a short form of the answer. */
  async tool(client: McpClient, name: string, args: Record<string, unknown>, { lines = 8 } = {}) {
    await this.typed("call", "<b>→ " + name + "</b> ", JSON.stringify(args));
    const res = await client.callTool(name, args);
    const text = res.content?.[0]?.text ?? "";
    let shown = text;
    try {
      shown = JSON.stringify(JSON.parse(text), null, 1).replace(/\n\s*/g, (m) => (m.length > 3 ? "\n  " : "\n "));
    } catch {
      // not JSON: an error message
    }
    const cut = shown.split("\n");
    const body = cut.slice(0, lines).join("\n") + (cut.length > lines ? "\n  …" : "");
    await this.line(res.isError ? "fail" : "res", esc("← " + body));
    if (res.isError) throw new Error(`${name}: ${text}`);
    await this.scrollRight();
    await pause(this.page, 1100);
    return JSON.parse(text) as Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any
  }
}

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");
const shellQuote = (s: string) => (/^[\w./:@=,-]+$/.test(s) ? s : `"${s.replace(/(["\\$`])/g, "\\$1")}"`);

// ---------------------------------------------------------------- a minimal MCP client

/** Speaks MCP's Streamable HTTP transport to Dust's /mcp, as any MCP client would. */
export class McpClient {
  private session: string | null = null;
  private id = 0;
  private async send(method: string, params: unknown, notify = false) {
    const res = await fetch(`${BASE}/mcp`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        accept: "application/json, text/event-stream",
        ...(this.session ? { "mcp-session-id": this.session } : {}),
      },
      body: JSON.stringify(notify ? { jsonrpc: "2.0", method, params } : { jsonrpc: "2.0", id: ++this.id, method, params }),
    });
    this.session ??= res.headers.get("mcp-session-id");
    const text = await res.text();
    if (notify) return null;
    const data = /^data:/m.test(text) ? text.split("\n").filter((l) => l.startsWith("data:")).map((l) => l.slice(5)).join("") : text;
    const msg = JSON.parse(data);
    if (msg.error) throw new Error(`${method}: ${msg.error.message}`);
    return msg.result;
  }
  async connect() {
    const init = await this.send("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "dust-demo", version: "1.0.0" } });
    await this.send("notifications/initialized", {}, true);
    return init as { serverInfo: { name: string; version: string } };
  }
  async listTools() {
    return ((await this.send("tools/list", {})) as { tools: { name: string }[] }).tools;
  }
  async callTool(name: string, args: Record<string, unknown>) {
    return (await this.send("tools/call", { name, arguments: args })) as { content?: { text: string }[]; isError?: boolean };
  }
}
