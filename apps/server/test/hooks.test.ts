import { createHmac } from "node:crypto";
import type { Column, Row } from "@dust/core";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { createApp } from "../src/app.ts";
import { Store } from "../src/db.ts";
import { InboundHooks } from "../src/hooks.ts";
import { EventBus, Runner } from "../src/runner.ts";
import { Settings } from "../src/settings.ts";

interface HookInfo {
  enabled: boolean;
  hookId: string;
  path: string;
  secret?: string;
  secretHint: string;
  matchColumnId: string | null;
  addColumns: boolean;
  deliveries: { status: number; added: number; updated: number; error: string | null; deliveryId: string | null }[];
}

function setup(token?: string) {
  const store = new Store(":memory:");
  const settings = new Settings(store, {});
  const bus = new EventBus();
  const clock = { now: Date.parse("2026-12-29T12:00:00Z") };
  const runner = new Runner({ store, settings, bus, makeResearcher: () => ({ research: async () => ({ text: "", sources: [] }) }) });
  const hooks = new InboundHooks({ store, runner, bus, now: () => clock.now });
  const app = createApp({ store, settings, runner, bus, hooks, token });
  const auth: Record<string, string> = token ? { authorization: `Bearer ${token}` } : {};

  const call = async <T = any>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}) => {
    const init: RequestInit = { method, headers: { ...auth, ...headers } };
    if (body !== undefined) {
      init.body = typeof body === "string" ? body : JSON.stringify(body);
      (init.headers as Record<string, string>)["content-type"] = typeof body === "string" && path.includes("import") ? "text/csv" : "application/json";
    }
    const res = await app.request(path, init);
    const text = await res.text();
    let json: T | undefined;
    try {
      json = text ? (JSON.parse(text) as T) : undefined;
    } catch {
      json = undefined;
    }
    return { status: res.status, json: json as T, text };
  };

  /** Signs like a sender would: HMAC-SHA256 of "<unix seconds>.<raw body>". */
  const sign = (secret: string, raw: string, at = clock.now) => {
    const t = Math.floor(at / 1000);
    return `t=${t},v1=${createHmac("sha256", secret).update(`${t}.${raw}`).digest("hex")}`;
  };
  /** POST to the hook with no Dust token at all, the way an outside tool would. */
  const deliver = (hook: HookInfo, payload: unknown, opts: { secret?: string; at?: number; headers?: Record<string, string> } = {}) => {
    const raw = typeof payload === "string" ? payload : JSON.stringify(payload);
    return app.request(hook.path, {
      method: "POST",
      headers: { "content-type": "application/json", "x-dust-signature": sign(opts.secret ?? hook.secret!, raw, opts.at), ...opts.headers },
      body: raw,
    });
  };

  const table = async () => {
    const created = await call<{ id: string }>("POST", "/api/tables/import?name=Inbound", "Email,First name\nada@acme.example,Ada\n");
    return created.json.id;
  };
  const snapshot = async (id: string) => (await call<{ columns: Column[]; rows: Row[] }>("GET", `/api/tables/${id}`)).json;
  const values = (snap: { columns: Column[]; rows: Row[] }, name: string) => {
    const col = snap.columns.find((c) => c.name === name)!;
    return snap.rows.map((r) => r.cells[col.id]?.value ?? null);
  };

  return { store, app, call, sign, deliver, table, snapshot, values, clock };
}

describe("inbound webhook setup", () => {
  let t: ReturnType<typeof setup>;
  beforeEach(() => (t = setup()));
  afterEach(() => t.store.close());

  it("is off until turned on, then shows the secret once", async () => {
    const id = await t.table();
    expect((await t.call<HookInfo>("GET", `/api/tables/${id}/hook`)).json).toMatchObject({ enabled: false });
    const on = await t.call<HookInfo>("POST", `/api/tables/${id}/hook`, {});
    expect(on.status).toBe(201);
    expect(on.json.path).toMatch(/^\/hooks\/hk_[A-Za-z0-9]{24,}$/);
    expect(on.json.secret).toMatch(/^whsec_[A-Za-z0-9_-]{40,}$/);
    expect(on.json.secretHint).toBe(`whsec_…${on.json.secret!.slice(-4)}`);
    const later = await t.call<HookInfo>("GET", `/api/tables/${id}/hook`);
    expect(later.json).toMatchObject({ enabled: true, path: on.json.path, addColumns: true, matchColumnId: null });
    expect(later.text).not.toContain(on.json.secret!);
    // Turning it on again keeps the same URL and secret.
    expect((await t.call<HookInfo>("POST", `/api/tables/${id}/hook`, {})).json.path).toBe(on.json.path);
  });

  it("rejects a match column from another table", async () => {
    const id = await t.table();
    expect((await t.call("POST", `/api/tables/${id}/hook`, { matchColumnId: "col_nope" })).status).toBe(400);
  });

  it("rejects matching on a formula column, whose values can't be written", async () => {
    const id = await t.table();
    const cols = (await t.call<{ columns: Column[] }>("GET", `/api/tables/${id}`)).json.columns;
    const f = await t.call<Column>("POST", `/api/tables/${id}/columns`, { name: "Lower", config: { type: "formula", op: "lower", source: cols[0]!.id } });
    const started = performance.now();
    const res = await t.call<{ error: string }>("POST", `/api/tables/${id}/hook`, { matchColumnId: f.json.id });
    expect(performance.now() - started).toBeLessThan(250);
    expect(res.status).toBe(400);
    expect(res.json.error).toMatch(/formula/);
    await t.call("POST", `/api/tables/${id}/hook`, {});
    expect((await t.call("PATCH", `/api/tables/${id}/hook`, { matchColumnId: f.json.id })).status).toBe(400);
  });
});

describe("inbound webhook deliveries", () => {
  let t: ReturnType<typeof setup>;
  let id: string;
  let hook: HookInfo;
  beforeEach(async () => {
    t = setup("dust-token");
    id = await t.table();
    hook = (await t.call<HookInfo>("POST", `/api/tables/${id}/hook`, {})).json;
  });
  afterEach(() => t.store.close());

  it("adds signed rows without the Dust token, and makes columns for new fields", async () => {
    const started = performance.now();
    const res = await t.deliver(hook, [
      { email: "grace@navy.example", "First name": "Grace", company: { name: "Navy", domain: "navy.example" } },
      { email: "alan@bletchley.example", "First name": "Alan", score: 91 },
    ]);
    expect(performance.now() - started, "delivery -> rows stored").toBeLessThan(100);
    expect(res.status).toBe(202);
    expect(await res.json()).toEqual({ added: 2, updated: 0, columnsAdded: ["company.name", "company.domain", "score"], ignored: [] });

    const snap = await t.snapshot(id);
    expect(snap.rows).toHaveLength(3);
    expect(t.values(snap, "Email")).toEqual(["ada@acme.example", "grace@navy.example", "alan@bletchley.example"]);
    expect(t.values(snap, "company.domain")).toEqual([null, "navy.example", null]);
    expect(t.values(snap, "score")).toEqual([null, null, "91"]);
    // The rest of the API still needs the token.
    expect((await t.app.request(`/api/tables/${id}`)).status).toBe(401);
  });

  it("refuses unsigned, wrongly signed and stale requests, and logs why", async () => {
    const raw = JSON.stringify({ email: "eve@evil.example" });
    const post = (headers: Record<string, string>) => t.app.request(hook.path, { method: "POST", headers: { "content-type": "application/json", ...headers }, body: raw });
    expect((await post({})).status).toBe(401);
    expect((await post({ "x-dust-signature": t.sign("whsec_wrong", raw) })).status).toBe(401);
    // Signed for a different body.
    expect((await post({ "x-dust-signature": t.sign(hook.secret!, raw + " ") })).status).toBe(401);
    // Six minutes old: a replay.
    const stale = await post({ "x-dust-signature": t.sign(hook.secret!, raw, t.clock.now - 6 * 60_000) });
    expect(stale.status).toBe(401);
    expect(((await stale.json()) as { error: string }).error).toMatch(/too old/);
    expect((await t.snapshot(id)).rows).toHaveLength(1);

    const log = (await t.call<HookInfo>("GET", `/api/tables/${id}/hook`)).json.deliveries;
    expect(log.map((d) => [d.status, d.error])).toEqual([
      [401, expect.stringMatching(/too old/)],
      [401, expect.stringMatching(/doesn't match/)],
      [401, expect.stringMatching(/doesn't match/)],
      [401, expect.stringMatching(/no signature/i)],
    ]);
  });

  it("accepts the secret itself in X-Dust-Secret, for tools that can't sign", async () => {
    const res = await t.app.request(hook.path, {
      method: "POST",
      headers: { "content-type": "application/json", "x-dust-secret": hook.secret! },
      body: JSON.stringify({ email: "lin@acme.example" }),
    });
    expect(res.status).toBe(202);
    expect((await t.app.request(hook.path, { method: "POST", headers: { "x-dust-secret": "whsec_nope" }, body: "{}" })).status).toBe(401);
  });

  it("updates the matching row instead of adding a duplicate, and never clears with blanks", async () => {
    const snap0 = await t.snapshot(id);
    const email = snap0.columns.find((c) => c.name === "Email")!.id;
    await t.call("PATCH", `/api/tables/${id}/hook`, { matchColumnId: email });
    const res = await t.deliver(hook, [
      { Email: " ADA@acme.example ", "First name": "Augusta", title: "Countess" },
      { Email: "new@acme.example", "First name": "" },
      { Email: "new@acme.example", "First name": "Newt" },
    ]);
    expect(await res.json()).toMatchObject({ added: 1, updated: 2 });
    const snap = await t.snapshot(id);
    expect(t.values(snap, "Email")).toEqual(["ada@acme.example", "new@acme.example"]);
    expect(t.values(snap, "First name")).toEqual(["Augusta", "Newt"]);
    expect(t.values(snap, "title")).toEqual(["Countess", null]);
  });

  it("with new columns off, unknown fields are ignored and reported", async () => {
    await t.call("PATCH", `/api/tables/${id}/hook`, { addColumns: false });
    const res = await t.deliver(hook, { email: "x@acme.example", utm_source: "ads" });
    expect(await res.json()).toEqual({ added: 1, updated: 0, columnsAdded: [], ignored: ["utm_source"] });
  });

  it("drops a repeated delivery with the same X-Dust-Delivery id", async () => {
    const send = () => t.deliver(hook, { email: "once@acme.example" }, { headers: { "x-dust-delivery": "evt_123" } });
    expect((await send()).status).toBe(202);
    const again = await send();
    expect(again.status).toBe(200);
    expect(await again.json()).toEqual({ duplicate: true });
    expect((await t.snapshot(id)).rows).toHaveLength(2);
  });

  it("a rotated secret works at once; the old one keeps working for 24 hours", async () => {
    const rotated = await t.call<HookInfo>("POST", `/api/tables/${id}/hook/rotate`);
    expect(rotated.json.secret).not.toBe(hook.secret);
    expect((await t.deliver(hook, { email: "a@acme.example" }, { secret: rotated.json.secret })).status).toBe(202);
    expect((await t.deliver(hook, { email: "b@acme.example" })).status).toBe(202);
    t.clock.now += 25 * 3600_000;
    expect((await t.deliver(hook, { email: "c@acme.example" })).status).toBe(401);
    expect((await t.deliver(hook, { email: "d@acme.example" }, { secret: rotated.json.secret })).status).toBe(202);
  });

  it("turning it off kills the URL; bad payloads get clear errors", async () => {
    expect((await t.deliver(hook, "not json")).status).toBe(400);
    expect((await t.deliver(hook, [1])).status).toBe(400);
    const big = { blob: "x".repeat(1_100_000) };
    expect((await t.deliver(hook, big)).status).toBe(413);
    expect((await t.app.request("/hooks/hk_doesnotexist000000000000", { method: "POST", body: "{}" })).status).toBe(404);
    expect((await t.call("DELETE", `/api/tables/${id}/hook`)).status).toBe(204);
    expect((await t.deliver(hook, { email: "z@acme.example" })).status).toBe(404);
  });

  it("deleting the table removes its hook and log", async () => {
    await t.deliver(hook, { email: "q@acme.example" });
    await t.call("DELETE", `/api/tables/${id}`);
    const n = (sql: string) => (t.store.db.prepare(sql).get() as { n: number }).n;
    expect(n("SELECT COUNT(*) AS n FROM table_hooks")).toBe(0);
    expect(n("SELECT COUNT(*) AS n FROM hook_deliveries")).toBe(0);
  });

  it("takes 1,000 rows in one delivery in under half a second", async () => {
    const rows = Array.from({ length: 1000 }, (_, i) => ({ email: `p${i}@acme.example`, "First name": `P${i}`, plan: i % 2 ? "pro" : "free" }));
    const started = performance.now();
    const res = await t.deliver(hook, { rows });
    expect(await res.json()).toMatchObject({ added: 1000 });
    expect(performance.now() - started).toBeLessThan(500);
  });
});

describe("inbound webhook body limit", () => {
  it("stops a chunked body with no Content-Length at 1 MB", async () => {
    const t = setup();
    const id = await t.table();
    const hook = (await t.call<HookInfo>("POST", `/api/tables/${id}/hook`, {})).json;
    const chunk = new TextEncoder().encode("x".repeat(64 * 1024));
    let sent = 0;
    const body = new ReadableStream<Uint8Array>({
      pull(ctl) {
        if (sent++ < 40) ctl.enqueue(chunk);
        else ctl.close();
      },
    });
    const started = performance.now();
    const res = await t.app.request(hook.path, { method: "POST", headers: { "x-dust-secret": hook.secret! }, body, duplex: "half" } as RequestInit);
    expect(res.status).toBe(413);
    expect(sent, "stopped reading early").toBeLessThan(40);
    expect(performance.now() - started).toBeLessThan(200);
    expect((await t.call<HookInfo>("GET", `/api/tables/${id}/hook`)).json.deliveries[0]).toMatchObject({ status: 413 });
    t.store.close();
  });
});
