// Records the README's demos of the AI formula helper and Google Sheets import and export: the
// built app against the same stand-ins the browser tests use (a fake Claude and a fake Google), on a
// throwaway database with fictional people, so no real account, key or paid call is involved.
//
//   pnpm build && pnpm demo:record
//
// Each scene checks what it shows, like a test, and is saved as a GIF (docs/images, shown in the
// README) and as Playwright's own WebM video (docs/videos).
import { spawn, type ChildProcess } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium, expect, type BrowserContext, type Locator, type Page } from "@playwright/test";
import gifenc from "gifenc"; // CommonJS: no named exports in Node
const { applyPalette, GIFEncoder, quantize } = gifenc;
import jpeg from "jpeg-js";
import { dustBin } from "../../scripts/dust-bin.mjs";

const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const PORT = Number(process.env.DEMO_PORT ?? 8795); // never the 8787 a local Dust may be using
const ANTHROPIC = PORT - 10;
const GOOGLE = PORT - 9;
const BASE = `http://127.0.0.1:${PORT}`;
const VIEW = `http://127.0.0.1:${GOOGLE}/view`;
const SHEET = "https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1";
const VIEWPORT = { width: 1440, height: 900 };
const GIF_WIDTH = 1000;

// Fictional people at .example companies.
const LEADS = [
  ["First name", "Last name", "Title", "Website", "Email", "Employees"],
  ["Ada", "Lovelace", "VP Sales", "https://www.acme.example/about", "ada@acme.example", "1200"],
  ["Grace", "Hopper", "Engineer", "https://globex.example", "", "40"],
  ["Alan", "Turing", "VP Engineering", "https://initech.example/team", "alan@initech.example", "800"],
  ["Katherine", "Johnson", "Head of Ops", "https://umbrella.example", "katherine@umbrella.example", "300"],
  ["Edsger", "Dijkstra", "CTO", "https://hooli.example", "", "2500"],
];

const work = mkdtempSync(join(tmpdir(), "dust-demo-"));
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

async function api(method: string, path: string, body?: unknown, csv?: string) {
  const res = await fetch(`${BASE}/api${path}`, {
    method,
    headers: { "content-type": csv ? "text/csv" : "application/json" },
    body: csv ?? (body === undefined ? undefined : JSON.stringify(body)),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res.json() as Promise<Record<string, unknown>>;
}

// A visible cursor (headless Chrome draws none) and a caption line, in every page of the context.
const overlay = () => {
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

const pause = (page: Page, ms: number) => page.waitForTimeout(ms);
const caption = (page: Page, text: string) => page.evaluate((t) => (window as unknown as { __caption: (t: string) => void }).__caption(t), text);

async function moveTo(page: Page, target: Locator) {
  await target.scrollIntoViewIfNeeded();
  const box = await target.boundingBox();
  if (!box) throw new Error("not on screen");
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 22 });
  await pause(page, 180);
}
async function click(page: Page, target: Locator) {
  await moveTo(page, target);
  await target.click();
  await pause(page, 350);
}
async function type(page: Page, target: Locator, text: string) {
  await click(page, target);
  await target.pressSequentially(text, { delay: 55 });
  await pause(page, 400);
}

/** One scene: its own context (so its own Playwright video) and a screencast for the GIF. */
async function scene(name: string, play: (page: Page) => Promise<void>) {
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
  await play(page);
  await pause(page, 1500);
  await cdp.send("Page.stopScreencast");
  const video = page.video();
  await context.close();
  mkdirSync(join(root, "docs", "videos"), { recursive: true });
  await video?.saveAs(join(root, "docs", "videos", `${name}.webm`)); // before the browser closes
  await browser.close();
  const gif = encodeGif(frames.slice(1)); // the first frame is the blank page
  writeFileSync(join(root, "docs", "images", `${name}.gif`), gif);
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

try {
  writeFileSync(join(work, "sheet.json"), JSON.stringify({ "Prospects Q1": LEADS }));
  start("node", ["fakes/fakeAnthropic.ts", String(ANTHROPIC)], { FAKE_DELAY_MS: "900" });
  start("node", ["fakes/fakeGoogle.ts", String(GOOGLE), join(work, "sheet.json")], { FAKE_DELAY_MS: "250" });
  start(dustBin, [], {
    PORT: String(PORT), HOST: "127.0.0.1", DUST_DB: join(work, "demo.db"), DUST_TOKEN: "",
    ANTHROPIC_BASE_URL: `http://127.0.0.1:${ANTHROPIC}`,
    DUST_GOOGLE_SHEETS_URL: `http://127.0.0.1:${GOOGLE}/sheets`, DUST_GOOGLE_DOCS_URL: `http://127.0.0.1:${GOOGLE}/docs`,
  });
  await Promise.all([healthy(`${BASE}/api/health`), healthy(`http://127.0.0.1:${ANTHROPIC}/health`), healthy(`http://127.0.0.1:${GOOGLE}/health`)]);

  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  await api("PUT", "/settings", {
    keys: {
      anthropic: "sk-ant-demo",
      google: JSON.stringify({ type: "service_account", client_email: "dust@lead-lists.iam.gserviceaccount.example", private_key: privateKey.export({ type: "pkcs8", format: "pem" }), token_uri: `http://127.0.0.1:${GOOGLE}/token` }),
    },
  });
  const table = await api("POST", `/tables/import?name=${encodeURIComponent("Prospects")}`, undefined, LEADS.map((r) => r.join(",")).join("\n"));
  const cell = (page: Page, row: number, col: number) => page.getByRole("row").nth(row).getByRole("gridcell").nth(col);

  await scene("demo-formula-helper", async (page) => {
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Prospects" })).toBeVisible();
    await caption(page, "Describe a formula in plain words…");
    await pause(page, 1200);
    for (const [name, words] of [
      ["Domain", "the company domain from their website"],
      ["Score", "score VPs at big companies higher"],
    ] as const) {
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Formula/ }));
      await dialog.getByLabel("Column name").fill(name);
      const helper = dialog.getByRole("group", { name: "Write it for me" });
      await type(page, helper.getByLabel("Describe what it should give"), words);
      await click(page, helper.getByRole("button", { name: "Write it" }));
      await caption(page, "…Claude writes it, and Dust checks it and tries it on your first rows");
      await expect(helper.getByRole("button", { name: "Use this formula" })).toBeVisible();
      await expect(helper).toContainText("On the first rows:");
      await pause(page, 2600);
      await click(page, helper.getByRole("button", { name: "Use this formula" }));
      await caption(page, "Use it, look it over, and save: nothing is saved before you say so");
      if (name === "Score") {
        const rules = dialog.getByRole("group", { name: "Score rules" });
        await expect(rules.getByLabel("Rule 3 points")).toHaveValue("-10");
        await moveTo(page, rules.getByLabel("Rule 1 value"));
        await pause(page, 900);
        await moveTo(page, rules.getByLabel("Rule 3 points"));
      }
      await pause(page, name === "Score" ? 2200 : 1400);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(dialog).toBeHidden();
      await pause(page, 1200);
    }
    await expect(cell(page, 1, 6)).toHaveText("acme.example");
    await expect(cell(page, 1, 7)).toHaveText("50");
    await caption(page, "Every lead score explains itself");
    await click(page, cell(page, 1, 7));
    await expect(page.getByLabel("Score breakdown")).toBeVisible();
    await pause(page, 2800);
  });

  await scene("demo-google-sheets", async (page) => {
    await page.goto(`${VIEW}?tab=${encodeURIComponent("Prospects Q1")}`);
    await caption(page, "A Google Sheet of leads (a stand-in here, for the demo)");
    await pause(page, 2200);
    await page.goto("/");
    await caption(page, "Import it with its link");
    await click(page, page.getByRole("button", { name: "Import from Google Sheets" }));
    const dialog = page.getByRole("dialog");
    await type(page, dialog.getByLabel("Google Sheet link"), SHEET);
    await click(page, dialog.getByRole("button", { name: "Import" }));
    await expect(page.getByText("Imported 5 rows from Google Sheets.")).toBeVisible();
    await expect(page.getByRole("heading", { level: 1, name: "Prospects Q1" })).toBeVisible();
    await pause(page, 1800);

    // Back to the table with its domain and score, and out to a new tab of the same sheet.
    await page.goto(`/#/t/${table.id}`);
    await expect(cell(page, 1, 7)).toHaveText("50");
    await caption(page, "Send a table back, enriched, into a tab of the sheet");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Export to Google Sheets" }));
    const exp = page.getByRole("dialog");
    await expect(exp.getByText("dust@lead-lists.iam.gserviceaccount.example")).toBeVisible();
    await type(page, exp.getByLabel("Google Sheet link"), SHEET);
    await exp.getByLabel("Tab").fill("");
    await type(page, exp.getByLabel("Tab"), "Scored leads");
    await click(page, exp.getByRole("button", { name: "Export" }));
    await expect(page.getByText("Wrote 5 rows to a new tab, Scored leads.")).toBeVisible();
    await pause(page, 1800);
    await page.goto(`${VIEW}?tab=${encodeURIComponent("Scored leads")}`);
    await expect(page.getByText("acme.example", { exact: true })).toBeVisible();
    await caption(page, "In the sheet: every column, Domain and Score included, written as plain values");
    await pause(page, 3200);
  });
} finally {
  for (const c of children) c.kill();
  await new Promise((r) => setTimeout(r, 300));
  rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
