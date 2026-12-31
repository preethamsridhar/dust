import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { RECIPES } from "../src/recipes.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const BASE = "https://api.leadmagic.io/v1/people/";

/** A fake LeadMagic: one reply per path, and the requests it got. */
function fake(path: string, body: unknown, status = 200, keys: Record<string, string> = { leadmagic: "lm_test" }) {
  const calls: { url: string; init: RequestInit }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init: RequestInit = {}) => {
    calls.push({ url: String(url), init });
    if (String(url) !== BASE + path) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}

const person = { first_name: "Ada", last_name: "Lovelace", domain: "acme.example" };

describe("leadmagic", () => {
  it("finds a verified work email by name and domain, with X-API-Key", async () => {
    const { value, ms } = await fastest(async () => {
      const f = fake("email-finder", { email: "ada@acme.example", status: "valid", credits_consumed: 1 });
      return { calls: f.calls, out: await PROVIDERS.leadmagic!.run("work_email", person, f.ctx) };
    });
    const { calls, out } = value;
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(out).toEqual({ fields: { email: "ada@acme.example", email_status: "valid" }, confidence: 90, credits: 1 });
    expect(new Headers(calls[0]!.init.headers).get("x-api-key")).toBe("lm_test");
    expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ first_name: "Ada", last_name: "Lovelace", domain: "acme.example" });
  });

  it("treats a miss, or a check that didn't finish, as a free miss", async () => {
    for (const body of [{ email: null, status: null, credits_consumed: 0 }, { email: null, status: "unknown", credits_consumed: 0, retryable: true }]) {
      const { ctx } = fake("email-finder", body);
      expect(await PROVIDERS.leadmagic!.run("work_email", person, ctx)).toEqual({ fields: {}, credits: 0 });
    }
  });

  it("finds a mobile number from a LinkedIn profile, and verifies emails (unknown is left for the next verifier)", async () => {
    const phone = fake("mobile-finder", { mobile_number: "+14155552671", credits_consumed: 5 });
    expect(await PROVIDERS.leadmagic!.run("phone_number", { linkedin_url: "https://www.linkedin.com/in/ada-lovelace" }, phone.ctx)).toEqual({ fields: { phone: "+14155552671" }, credits: 5 });
    const valid = fake("email-validation", { email_status: "valid", credits_consumed: 0.25 });
    expect(await PROVIDERS.leadmagic!.run("verify_email", { email: "ada@acme.example" }, valid.ctx)).toEqual({ fields: { status: "valid" }, confidence: 90, credits: 0.25 });
    const unknown = fake("email-validation", { email_status: "unknown", credits_consumed: 0 });
    expect(await PROVIDERS.leadmagic!.run("verify_email", { email: "ada@acme.example" }, unknown.ctx)).toEqual({ fields: {}, credits: 0 });
  });

  it("joins the email, phone and verification waterfalls after the providers already there", () => {
    expect(RECIPES.work_email.defaultProviders).toEqual(["hunter", "apollo", "prospeo", "findymail", "leadmagic", "enrow", "dropcontact", "lusha", "pdl", "pattern"]);
    expect(RECIPES.phone_number.defaultProviders).toEqual(["findymail", "prospeo", "leadmagic", "lusha", "rocketreach", "datagma", "dropcontact"]);
    expect(RECIPES.verify_email.defaultProviders).toEqual(["mx", "zerobounce", "neverbounce", "bouncer", "kickbox", "leadmagic", "hunter", "findymail", "dropcontact"]);
  });
});
