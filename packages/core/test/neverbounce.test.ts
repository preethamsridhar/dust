import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const CHECK = "https://api.neverbounce.com/v4.2/single/check";

function fake(body: unknown) {
  const calls: string[] = [];
  const fetchFn = vi.fn(async (url: string | URL) => {
    calls.push(String(url));
    if (!String(url).startsWith(CHECK)) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys: { neverbounce: "nb-key" }, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}
const answer = (result: string, paid: number) => ({ status: "success", result, flags: [], suggested_correction: "", execution_time: 499, credits_info: { paid_credits_used: paid, free_credits_used: 0 } });

describe("neverbounce", () => {
  it("verifies an email with the key in the query, and counts the credits it says it used", async () => {
    const { value, ms } = await fastest(async () => {
      const f = fake(answer("valid", 1));
      return { calls: f.calls, out: await PROVIDERS.neverbounce!.run("verify_email", { email: "ada+news@acme.example" }, f.ctx) };
    });
    const { calls, out } = value;
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: { status: "valid" }, confidence: 95, credits: 1 });
    const q = new URL(calls[0]!).searchParams;
    expect([q.get("key"), q.get("email"), q.get("credits_info"), q.get("timeout")]).toEqual(["nb-key", "ada+news@acme.example", "1", "10"]);
  });

  it("maps its results, leaves unknown for the next verifier, and reads failures from the status", async () => {
    expect(await PROVIDERS.neverbounce!.run("verify_email", { email: "x@acme.example" }, fake(answer("catchall", 1)).ctx)).toEqual({ fields: { status: "accept_all" }, confidence: 45, credits: 1 });
    expect(await PROVIDERS.neverbounce!.run("verify_email", { email: "x@acme.example" }, fake(answer("unknown", 0)).ctx)).toEqual({ fields: {}, credits: 0 });
    await expect(PROVIDERS.neverbounce!.run("verify_email", { email: "x@acme.example" }, fake({ status: "auth_failure", message: "Invalid API key" }).ctx)).rejects.toThrow("API key rejected");
    await expect(PROVIDERS.neverbounce!.run("verify_email", { email: "x@acme.example" }, fake({ status: "general_failure", message: "Missing required parameter 'email'" }).ctx)).rejects.toThrow("NeverBounce: Missing required parameter 'email'");
  });
});
