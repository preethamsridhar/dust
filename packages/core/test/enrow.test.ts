import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { RECIPES } from "../src/recipes.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const FIND = "https://api.enrow.io/email/find/single";
type Reply = { status?: number; body: unknown };

/** A fake Enrow: the launch reply, then poll replies served in turn (the last one repeats). Waits are recorded. */
function fake(launch: Reply, ...results: Reply[]) {
  const calls: { url: string; method: string; headers: Headers; body?: unknown }[] = [];
  const sleeps: number[] = [];
  let polled = 0;
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    calls.push({ url: u, method: init?.method ?? "GET", headers: new Headers(init?.headers), body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    const r = u.startsWith(`${FIND}?id=`) ? results[Math.min(polled++, results.length - 1)]! : u === FIND ? launch : { status: 404, body: "not found" };
    return new Response(typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = {
    fetch: fetchFn as unknown as typeof fetch,
    keys: { enrow: "en-key" },
    resolveMx: async () => [],
    resolveHost: async () => ["93.184.215.14"],
    sleep: async (ms) => void sleeps.push(ms),
  };
  return { ctx, calls, sleeps };
}

const person = { first_name: "Ada", last_name: "Lovelace", domain: "acme.example" };
const started: Reply = { body: { message: "Single search operating", id: "srch_1", credits_used: 1 } };
const ongoing: Reply = { status: 202, body: { qualification: "ongoing" } };
const found: Reply = { body: { email: "ada.lovelace@acme.example", qualification: "valid", credits_used: 1, info: { company_domain: "acme.example" } } };

describe("enrow", () => {
  it("starts a search, polls until it is done, and returns the verified email", async () => {
    // The fastest of a few runs, each with its own stand-in: one slow run on a busy CI machine isn't the provider.
    const { value, ms } = await fastest(async () => {
      const f = fake(started, ongoing, ongoing, found);
      return { ...f, out: await PROVIDERS.enrow!.run("work_email", person, f.ctx) };
    });
    const { calls, sleeps, out } = value;
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: { email: "ada.lovelace@acme.example", email_status: "valid" }, confidence: 90, credits: 1 });
    expect([calls[0]!.url, calls[0]!.method]).toEqual([FIND, "POST"]);
    expect(calls[0]!.headers.get("x-api-key")).toBe("en-key");
    expect(calls[0]!.body).toEqual({ fullname: "Ada Lovelace", company_domain: "acme.example" });
    expect(calls.slice(1).map((c) => [c.url, c.method])).toEqual(Array(3).fill([`${FIND}?id=srch_1`, "GET"]));
    expect(sleeps).toHaveLength(3);
    expect(sleeps[0]).toBeGreaterThanOrEqual(1000);
  });

  it("a miss costs what Enrow says it cost, usually nothing", async () => {
    expect(await PROVIDERS.enrow!.run("work_email", person, fake(started, { body: { qualification: "invalid", credits_used: 0 } }).ctx)).toEqual({ fields: {}, credits: 0 });
    expect(await PROVIDERS.enrow!.run("work_email", person, fake(started, { body: { qualification: "invalid", credits_used: 0.25 } }).ctx)).toEqual({ fields: {}, credits: 0.25 });
  });

  it("a blip while polling polls again instead of starting a second, paid search", async () => {
    const { ctx, calls } = fake(started, { status: 503, body: {} }, found);
    expect((await PROVIDERS.enrow!.run("work_email", person, ctx)).fields.email).toBe("ada.lovelace@acme.example");
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });

  it("gives up after about two minutes, without searching again", async () => {
    const { ctx, calls, sleeps } = fake(started, ongoing);
    await expect(PROVIDERS.enrow!.run("work_email", person, ctx)).rejects.toThrow("Enrow is still working on it after 2 minutes");
    const total = sleeps.reduce((a, b) => a + b, 0);
    expect(total).toBeGreaterThanOrEqual(100_000);
    expect(total).toBeLessThanOrEqual(150_000);
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });

  it("says why it refused", async () => {
    const refused = (status: number, body: unknown) => PROVIDERS.enrow!.run("work_email", person, fake({ status, body }).ctx);
    await expect(refused(401, { message: "This apikey is not valid" })).rejects.toThrow("API key rejected");
    await expect(refused(402, { reason: "insufficient_credits", success: false })).rejects.toThrow("out of credits");
    await expect(refused(402, { reason: "subscription_paused", success: false })).rejects.toThrow("Enrow: your subscription is paused");
    await expect(refused(403, { message: "This apikey has limited access and cannot use the Email Finder." })).rejects.toThrow("this API key can't use the Email Finder");
    await expect(refused(400, { message: "missing fullname" })).rejects.toThrow("Enrow: missing fullname");
    await expect(refused(402, { reason: "transaction_failed", success: false })).rejects.toMatchObject({ retryable: true });
  });

  it("needs a name and a domain, and sits in the work email waterfall after LeadMagic", async () => {
    const { ctx, calls } = fake(started);
    expect(await PROVIDERS.enrow!.run("work_email", { ...person, last_name: "" }, ctx)).toEqual({ fields: {}, credits: 0 });
    expect(calls).toHaveLength(0);
    expect(RECIPES.work_email.defaultProviders).toEqual(["hunter", "apollo", "prospeo", "findymail", "leadmagic", "enrow", "dropcontact", "lusha", "pdl", "pattern"]);
  });
});
