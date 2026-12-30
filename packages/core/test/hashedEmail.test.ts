import { describe, expect, it, vi } from "vitest";
import { emailHash, PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { fastest } from "./timing.ts";

const SHA = "97817c0c49994eb500ad0a5e7e2d8aed51977b26424d508f66e4e8887746a152";
const MD5 = "8d935115b9ff4489f2d1f9249503cadf";

function ctxWith(responses: Record<string, unknown>, keys: Record<string, string>) {
  const calls: string[] = [];
  const fetchFn = vi.fn(async (url: string | URL) => {
    const u = String(url);
    calls.push(u);
    const match = Object.entries(responses).find(([prefix]) => u.startsWith(prefix));
    if (!match) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(match[1]), { status: 200, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}

describe("person from hashed email", () => {
  it("accepts MD5 and SHA-256 hashes, in any case, with or without a prefix", async () => {
    const { value, ms } = await fastest(() => [SHA, ` ${MD5}\n`, SHA.toUpperCase(), `sha256:${SHA}`, "ada@acme.example", "abc"].map(emailHash));
    expect(value).toEqual([SHA, MD5, SHA, SHA, null, null]);
    expect(ms).toBeLessThan(2);
  });

  it("asks PDL by email_hash, and names the person", async () => {
    const { ctx, calls } = ctxWith(
      {
        "https://api.peopledatalabs.com/v5/person/enrich": {
          likelihood: 9,
          data: { first_name: "ada", last_name: "lovelace", work_email: "ada@acme.example", job_title: "cto", job_company_name: "acme", job_company_website: "acme.example", linkedin_url: "linkedin.com/in/ada" },
        },
      },
      { pdl: "k" },
    );
    const { value: res, ms } = await fastest(() => PROVIDERS.pdl!.run("hashed_email", { email_hash: SHA }, ctx), 1);
    expect(res).toEqual({
      fields: { first_name: "Ada", last_name: "Lovelace", email: "ada@acme.example", title: "cto", company_name: "acme", company_domain: "acme.example", linkedin_url: "https://linkedin.com/in/ada" },
      confidence: 90,
      credits: 1,
    });
    expect(calls[0]).toBe(`https://api.peopledatalabs.com/v5/person/enrich?email_hash=${SHA}&min_likelihood=2`);
    expect(ms).toBeLessThan(50);
  });

  it("asks Apollo by hashed_email", async () => {
    const { ctx, calls } = ctxWith(
      {
        "https://api.apollo.io/api/v1/people/match": {
          person: { first_name: "Ada", last_name: "Lovelace", email: "ada@acme.example", email_status: "verified", title: "CTO", organization: { name: "Acme", primary_domain: "acme.example" } },
        },
      },
      { apollo: "k" },
    );
    const res = await PROVIDERS.apollo!.run("hashed_email", { email_hash: MD5 }, ctx);
    expect(res.fields).toMatchObject({ first_name: "Ada", last_name: "Lovelace", email: "ada@acme.example", title: "CTO", company_name: "Acme", company_domain: "acme.example" });
    expect(calls[0]).toBe(`https://api.apollo.io/api/v1/people/match?hashed_email=${MD5}`);
  });

  it("refuses anything that isn't a hash before sending a request", async () => {
    const { ctx, calls } = ctxWith({}, { pdl: "k", apollo: "k" });
    for (const p of ["pdl", "apollo"]) {
      await expect(PROVIDERS[p]!.run("hashed_email", { email_hash: "ada@acme.example" }, ctx)).rejects.toThrow("isn't an MD5 or SHA-256 email hash");
    }
    expect(calls).toEqual([]);
  });
});

describe("a waterfall where every provider fails", () => {
  it("says the reason when they all give the same one", async () => {
    const { runWaterfall } = await import("../src/waterfall.ts");
    const { ctx } = ctxWith({}, { pdl: "k", apollo: "k" });
    const { value: res, ms } = await fastest(() => runWaterfall({ recipe: "hashed_email", output: "email", input: { email_hash: "ada@acme.example" }, providers: ["pdl", "apollo"], ctx }));
    expect(res.error).toBe("every provider failed: that isn't an MD5 or SHA-256 email hash (32 or 64 hex characters)");
    expect(res.credits).toBe(0);
    expect(ms).toBeLessThan(20);
  });
});
