import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const LOOKUP = "https://api.rocketreach.co/api/v2/person/lookup";
const STATUS = "https://api.rocketreach.co/api/v2/person/checkStatus";
type Reply = { status?: number; body: unknown };

/** A fake RocketReach: the lookup reply, then status replies served in turn (the last one repeats). Waits are recorded. */
function fake(lookup: Reply, ...statuses: Reply[]) {
  const calls: { url: string; headers: Headers }[] = [];
  const sleeps: number[] = [];
  let n = 0;
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    calls.push({ url: u, headers: new Headers(init?.headers) });
    const r = u.startsWith(LOOKUP) ? lookup : u.startsWith(STATUS) ? statuses[Math.min(n++, statuses.length - 1)]! : { status: 404, body: {} };
    return new Response(JSON.stringify(r.body), { status: r.status ?? 200, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = {
    fetch: fetchFn as unknown as typeof fetch,
    keys: { rocketreach: "rr-key" },
    resolveMx: async () => [],
    resolveHost: async () => ["93.184.215.14"],
    sleep: async (ms) => void sleeps.push(ms),
  };
  return { ctx, calls, sleeps };
}

const input = { linkedin_url: "https://www.linkedin.com/in/ada-example" };
const phones = [
  { number: "+1 415-555-0100", e164: "+14155550100", type: "other", grade: "B", recommended: false },
  { number: "+1 415-555-0142", e164: "+14155550142", type: "mobile", grade: "A", recommended: true },
  { number: "+1 415-555-0177", e164: "+14155550177", type: "direct dial", grade: "A-", recommended: false },
];
const complete = { id: 5244, status: "complete", name: "Ada Lovelace", phones };
const searching = { id: 5244, status: "searching", name: "Ada Lovelace" };
const run = (ctx: ProviderContext) => PROVIDERS.rocketreach!.run("phone_number", input, ctx);

describe("rocketreach", () => {
  it("looks a person up by LinkedIn URL and returns their best mobile", async () => {
    const { value, ms } = await fastest(async () => {
      const f = fake({ body: complete });
      return { calls: f.calls, out: await run(f.ctx) };
    });
    const { calls, out } = value;
    expect(out).toEqual({ fields: { phone: "+14155550142", phone_type: "Mobile" }, confidence: 90, credits: 1 });
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(calls[0]!.headers.get("Api-Key")).toBe("rr-key");
    const q = new URL(calls[0]!.url).searchParams;
    expect([q.get("linkedin_url"), q.get("api_key")]).toEqual([input.linkedin_url, null]);
  });

  it("polls checkStatus until the lookup is complete", async () => {
    const { ctx, calls, sleeps } = fake({ body: searching }, { body: [searching] }, { body: [complete] });
    expect((await run(ctx)).fields.phone).toBe("+14155550142");
    expect(calls).toHaveLength(3);
    const u = new URL(calls[1]!.url);
    expect([u.pathname, u.searchParams.get("ids")]).toEqual(["/api/v2/person/checkStatus", "5244"]);
    expect(sleeps).toHaveLength(2);
    expect(sleeps[0]).toBeGreaterThanOrEqual(1000);
  });

  it("a direct dial when there's no mobile, and the grade sets the confidence", async () => {
    const body = { id: 1, status: "complete", phones: [{ e164: "+14155550177", type: "direct dial", grade: "A-" }, { e164: "+14155550100", type: "other", grade: "A" }] };
    expect(await run(fake({ body }).ctx)).toEqual({ fields: { phone: "+14155550177", phone_type: "Direct dial" }, confidence: 75, credits: 1 });
  });

  it("no phones, a failed lookup or an unknown person is a free miss", async () => {
    for (const r of [{ body: { id: 1, status: "complete", phones: [] } }, { body: { id: 1, status: "failed" } }, { status: 404, body: { detail: "Not found." } }]) {
      expect(await run(fake(r).ctx)).toEqual({ fields: {}, credits: 0 });
    }
  });

  it("gives up after about two minutes without looking up again", async () => {
    const { ctx, calls, sleeps } = fake({ body: searching }, { body: [searching] });
    await expect(run(ctx)).rejects.toThrow("RocketReach is still working on it after 2 minutes");
    const total = sleeps.reduce((a, b) => a + b, 0);
    expect(total).toBeGreaterThanOrEqual(100_000);
    expect(total).toBeLessThanOrEqual(150_000);
    expect(calls.filter((c) => c.url.startsWith(LOOKUP))).toHaveLength(1);
  });

  it("says why it refused", async () => {
    const refused = (status: number, body: unknown) => run(fake({ status, body }).ctx);
    await expect(refused(401, { status: 401, message: "Invalid API Key" })).rejects.toThrow("API key rejected");
    await expect(refused(402, { detail: "You have no lookup credits remaining." })).rejects.toThrow("out of credits");
    await expect(refused(403, { detail: "You are out of lookup credits." })).rejects.toThrow("out of credits");
    await expect(refused(403, { detail: "Your plan does not include API access." })).rejects.toThrow("RocketReach: Your plan does not include API access.");
  });
});
