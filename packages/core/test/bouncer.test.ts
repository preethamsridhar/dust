import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const VERIFY = "https://api.usebouncer.com/v1.1/email/verify";

function fake(body: unknown, status = 200) {
  const calls: { url: string; init: RequestInit }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init: RequestInit = {}) => {
    calls.push({ url: String(url), init });
    if (!String(url).startsWith(VERIFY)) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys: { bouncer: "bn-key" }, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}
const answer = (status: string, reason: string, acceptAll = "no", disposable = "no", toxicity = 0) => ({
  email: "ada@acme.example", status, reason, domain: { name: "acme.example", acceptAll, disposable, free: "no" }, score: 88, toxicity,
});

describe("bouncer", () => {
  it("verifies an email with x-api-key, its score as the confidence", async () => {
    const { value, ms } = await fastest(async () => {
      const f = fake(answer("deliverable", "accepted_email"));
      return { calls: f.calls, out: await PROVIDERS.bouncer!.run("verify_email", { email: "ada+news@acme.example" }, f.ctx) };
    });
    const { calls, out } = value;
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: { status: "valid" }, confidence: 88, credits: 1 });
    expect(new Headers(calls[0]!.init.headers).get("x-api-key")).toBe("bn-key");
    const q = new URL(calls[0]!.url).searchParams;
    expect([q.get("email"), q.get("timeout")]).toEqual(["ada+news@acme.example", "10"]);
  });

  it("maps risky, toxic and unknown answers like the other verifiers", async () => {
    const run = async (body: unknown) => PROVIDERS.bouncer!.run("verify_email", { email: "x@acme.example" }, fake(body).ctx);
    expect(await run(answer("risky", "low_deliverability", "yes"))).toEqual({ fields: { status: "accept_all" }, confidence: 45, credits: 1 });
    expect(await run(answer("risky", "low_quality", "no", "yes"))).toEqual({ fields: { status: "disposable" }, confidence: 90, credits: 1 });
    expect(await run(answer("deliverable", "accepted_email", "no", "no", 4))).toEqual({ fields: { status: "do_not_contact" }, confidence: 90, credits: 1 });
    expect(await run(answer("undeliverable", "rejected_email", "no", "no", 5))).toEqual({ fields: { status: "invalid" }, confidence: 95, credits: 1 });
    expect(await run({ email: "x@acme.example", status: "unknown", reason: "timeout" })).toEqual({ fields: {}, credits: 0 });
    await expect(PROVIDERS.bouncer!.run("verify_email", { email: "x@acme.example" }, fake({ status: "402", error: "Payment Required", message: "0 credits left" }, 402).ctx)).rejects.toThrow("out of credits");
  });
});
