import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const VERIFY = "https://api.kickbox.com/v2/verify";

function fake(body: unknown, status = 200) {
  const calls: { url: string; init: RequestInit }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init: RequestInit = {}) => {
    calls.push({ url: String(url), init });
    if (!String(url).startsWith(VERIFY)) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys: { kickbox: "kb-key" }, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}
const answer = (result: string, reason: string, acceptAll = false, disposable = false, sendex = 0) => ({
  result, reason, role: false, free: false, disposable, accept_all: acceptAll, did_you_mean: null, sendex, email: "ada@acme.example", user: "ada", domain: "acme.example", success: true, message: null,
});

describe("kickbox", () => {
  it("verifies an email with its token, the Sendex score as the confidence", async () => {
    const { value, ms } = await fastest(async () => {
      const f = fake(answer("deliverable", "accepted_email", false, false, 0.86));
      return { calls: f.calls, out: await PROVIDERS.kickbox!.run("verify_email", { email: "ada+news@acme.example" }, f.ctx) };
    });
    const { calls, out } = value;
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: { status: "valid" }, confidence: 86, credits: 1 });
    expect(new Headers(calls[0]!.init.headers).get("authorization")).toBe("token kb-key");
    const q = new URL(calls[0]!.url).searchParams;
    expect([q.get("email"), q.get("timeout")]).toEqual(["ada+news@acme.example", "10000"]);
  });

  it("maps risky and unknown answers like the other verifiers", async () => {
    const run = async (body: unknown) => PROVIDERS.kickbox!.run("verify_email", { email: "x@acme.example" }, fake(body).ctx);
    expect(await run(answer("undeliverable", "rejected_email"))).toEqual({ fields: { status: "invalid" }, confidence: 95, credits: 1 });
    expect(await run(answer("risky", "low_deliverability", true))).toEqual({ fields: { status: "accept_all" }, confidence: 45, credits: 1 });
    expect(await run(answer("risky", "low_quality", false, true))).toEqual({ fields: { status: "disposable" }, confidence: 90, credits: 1 });
    expect(await run(answer("risky", "low_quality"))).toEqual({ fields: { status: "risky" }, confidence: 50, credits: 1 });
    expect(await run(answer("unknown", "no_connect"))).toEqual({ fields: {}, credits: 0 });
    expect(await run({ success: false, message: "Unexpected error" })).toEqual({ fields: {}, credits: 0 });
    await expect(PROVIDERS.kickbox!.run("verify_email", { email: "x@acme.example" }, fake({ success: false, message: "Invalid API key" }, 403).ctx)).rejects.toThrow("API key rejected");
  });
});
