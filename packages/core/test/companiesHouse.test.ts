import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import { sameCompanyName } from "../src/providers/companiesHouse.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { COLD_CALL_MS } from "./timing.ts";

const API = "https://api.company-information.service.gov.uk";
type Reply = { status?: number; body: unknown };

/** A fake Companies House answering by path, longest prefix first. */
function fake(routes: Record<string, Reply>) {
  const calls: { url: string; headers: Headers }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    calls.push({ url: u, headers: new Headers(init?.headers) });
    const key = Object.keys(routes).filter((k) => u.startsWith(API + k)).sort((a, b) => b.length - a.length)[0];
    const r = key ? routes[key]! : { status: 404, body: {} };
    return new Response(JSON.stringify(r.body), { status: r.status ?? 200, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = {
    fetch: fetchFn as unknown as typeof fetch,
    keys: { companieshouse: "ch-key" },
    resolveMx: async () => [],
    resolveHost: async () => ["93.184.215.14"],
    sleep: async () => {},
  };
  return { ctx, calls };
}

const search = {
  total_results: 3,
  items: [
    { company_number: "09999999", title: "ACME WIDGETS HOLDINGS LIMITED", company_status: "active" },
    { company_number: "01111111", title: "ACME WIDGETS LIMITED", company_status: "dissolved" },
    { company_number: "07654321", title: "ACME WIDGETS LTD.", company_status: "active" },
  ],
};
const profile = {
  company_name: "ACME WIDGETS LTD.", company_number: "07654321", company_status: "active", date_of_creation: "2011-06-14", type: "ltd",
  sic_codes: ["62012", "62020"],
  registered_office_address: { premises: "1", address_line_1: "Example Street", locality: "London", postal_code: "EC1A 1AA", country: "England" },
};
const officers = {
  items: [
    { name: "LOVELACE, Ada Augusta", officer_role: "director" },
    { name: "BABBAGE, Charles", officer_role: "director", resigned_on: "2019-01-01" },
    { name: "O'NEIL-SMITH, Grace", officer_role: "director" },
    { name: "EXAMPLE SECRETARIES LIMITED", officer_role: "corporate-secretary" },
  ],
};
const full = {
  company_number: "07654321", legal_name: "ACME WIDGETS LTD.", status: "Active", incorporated_on: "2011-06-14",
  company_type: "Private limited company", sic_codes: "62012, 62020",
  registered_address: "1 Example Street, London, EC1A 1AA, England", directors: "Ada Augusta Lovelace; Grace O'Neil-Smith",
};
const run = (ctx: ProviderContext, input: Record<string, string>) => PROVIDERS.companieshouse!.run("uk_company", input, ctx);

describe("Companies House", () => {
  it("finds the active company with exactly this name, then its record and directors", async () => {
    const { ctx, calls } = fake({ "/search/companies": { body: search }, "/company/07654321": { body: profile }, "/company/07654321/officers": { body: officers } });
    const started = performance.now();
    const res = await run(ctx, { company_name: "Acme Widgets Limited" });
    expect(performance.now() - started).toBeLessThan(COLD_CALL_MS);
    expect(res).toEqual({ fields: full, confidence: 90, credits: 0 });
    expect(calls[0]!.headers.get("authorization")).toBe(`Basic ${btoa("ch-key:")}`);
    expect(new URL(calls[0]!.url).searchParams.get("q")).toBe("Acme Widgets Limited");
    expect(calls).toHaveLength(3);
  });

  it("a company number skips the search, padded to 8 characters", async () => {
    const { ctx, calls } = fake({ "/company/07654321": { body: profile }, "/company/07654321/officers": { body: officers } });
    expect(await run(ctx, { company_name: "Acme", company_number: " 7654321 " })).toEqual({ fields: full, confidence: 95, credits: 0 });
    expect(calls).toHaveLength(2);
  });

  it("only a dissolved company of that name is returned, less sure", async () => {
    const { ctx } = fake({
      "/search/companies": { body: { items: [search.items[1]] } },
      "/company/01111111": { body: { company_name: "ACME WIDGETS LIMITED", company_number: "01111111", company_status: "dissolved", type: "ltd" } },
      "/company/01111111/officers": { body: { items: [] } },
    });
    const res = await run(ctx, { company_name: "Acme Widgets Ltd" });
    expect(res.fields.status).toBe("Dissolved");
    expect(res.confidence).toBe(70);
  });

  it("no company with exactly that name is a miss, never a guess; a malformed number says so", async () => {
    const { ctx, calls } = fake({ "/search/companies": { body: { items: [search.items[0]] } } });
    expect(await run(ctx, { company_name: "Acme Widgets" })).toEqual({ fields: {}, credits: 0 });
    expect(calls).toHaveLength(1);
    expect(await run(fake({}).ctx, { company_name: "Acme", company_number: "sc123456" })).toEqual({ fields: {}, credits: 0 });
    await expect(run(fake({}).ctx, { company_name: "Acme", company_number: "12-34" })).rejects.toThrow("12-34 isn't a Companies House number");
  });

  it("a rejected key stops the column", async () => {
    await expect(run(fake({ "/search/companies": { status: 401, body: { error: "Invalid Authorization" } } }).ctx, { company_name: "Acme" })).rejects.toThrow("API key rejected");
  });

  it("matches names ignoring case, punctuation and Limited / Ltd / PLC / LLP", () => {
    expect(sameCompanyName("Acme Widgets Limited", "ACME WIDGETS LTD.")).toBe(true);
    expect(sameCompanyName("Smith & Jones plc", "SMITH AND JONES PLC")).toBe(true);
    expect(sameCompanyName("Example LLP", "EXAMPLE L.L.P.")).toBe(true);
    expect(sameCompanyName("Acme Widgets", "ACME WIDGETS HOLDINGS LIMITED")).toBe(false);
  });
});
