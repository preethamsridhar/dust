import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { RECIPES } from "../src/recipes.ts";
import { COLD_CALL_MS } from "./timing.ts";

/** A fake fetch answering every URL that starts with a route's prefix. */
function ctxWith(routes: Record<string, { status?: number; body: unknown }>, keys: Record<string, string> = {}) {
  const calls: string[] = [];
  const fetchFn = vi.fn(async (url: string | URL) => {
    const u = String(url);
    calls.push(u);
    const match = Object.keys(routes)
      .filter((p) => u.startsWith(p))
      .sort((a, b) => b.length - a.length)[0];
    if (!match) return new Response("not found", { status: 404 });
    const r = routes[match]!;
    return new Response(JSON.stringify(r.body), { status: r.status ?? 200, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}

const VALIDATE = "https://api.zerobounce.net/v2/validate";
const verify = async (routes: Record<string, { status?: number; body: unknown }>, email = "ada@acme.example") => {
  const { ctx, calls } = ctxWith(routes, { zerobounce: "zb-key" });
  const t = performance.now();
  const out = await PROVIDERS.zerobounce!.run("verify_email", { email }, ctx);
  return { out, ms: performance.now() - t, calls };
};

describe("zerobounce", () => {
  it("verifies an email, key and address in the query, one credit", async () => {
    const { out, ms, calls } = await verify({ [VALIDATE]: { body: { address: "ada@acme.example", status: "valid", sub_status: "" } } });
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: { status: "valid" }, confidence: 95, credits: 1 });
    const q = new URL(calls[0]!).searchParams;
    expect([q.get("api_key"), q.get("email"), q.get("ip_address")]).toEqual(["zb-key", "ada@acme.example", ""]);
  });

  it("maps its statuses onto the ones the other verifiers use", async () => {
    const cases: [string, string, Record<string, string>, number][] = [
      ["invalid", "mailbox_not_found", { status: "invalid" }, 95],
      ["catch-all", "", { status: "accept_all" }, 45],
      ["do_not_mail", "disposable", { status: "disposable" }, 90],
      ["do_not_mail", "role_based", { status: "do_not_contact" }, 90],
      ["spamtrap", "", { status: "do_not_contact" }, 90],
      ["abuse", "", { status: "do_not_contact" }, 90],
    ];
    for (const [status, sub, fields, confidence] of cases) {
      const { out, ms } = await verify({ [VALIDATE]: { body: { status, sub_status: sub } } });
      expect(ms).toBeLessThan(COLD_CALL_MS);
      expect(out).toEqual({ fields, confidence, credits: 1 });
    }
  });

  it("an unknown result is no answer, and free, so the waterfall moves on", async () => {
    const { out, ms } = await verify({ [VALIDATE]: { body: { status: "unknown", sub_status: "greylisted" } } });
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: {}, credits: 0 });
  });

  it("explains errors: one in the body, a rejected key, throttling", async () => {
    await expect(verify({ [VALIDATE]: { body: { error: "Invalid API key or your account ran out of credits" } } })).rejects.toThrow(
      "ZeroBounce: Invalid API key or your account ran out of credits",
    );
    await expect(verify({ [VALIDATE]: { status: 401, body: {} } })).rejects.toThrow("API key rejected");
    await expect(verify({ [VALIDATE]: { status: 429, body: {} } })).rejects.toMatchObject({ retryable: true });
  });

  it("is the first paid verifier tried, after the free MX check", () => {
    expect(PROVIDERS.zerobounce!.recipes).toEqual(["verify_email"]);
    expect(RECIPES.verify_email.defaultProviders.slice(0, 2)).toEqual(["mx", "zerobounce"]);
  });
});
