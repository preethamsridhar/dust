import { describe, expect, it, vi } from "vitest";
import { detectTech, PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { RECIPES } from "../src/recipes.ts";
import { fastest } from "./timing.ts";

type Reply = { status?: number; body: unknown; type?: string; headers?: Record<string, string> };

function ctxWith(responses: Record<string, Reply | ((init?: RequestInit) => Reply)>, keys: Record<string, string> = {}) {
  const calls: { url: string; init?: RequestInit; body?: unknown }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    calls.push({ url: u, init, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    const match = Object.entries(responses).find(([prefix]) => u.startsWith(prefix));
    if (!match) return new Response("not found", { status: 404 });
    const r = typeof match[1] === "function" ? match[1](init) : match[1];
    return new Response(typeof r.body === "string" ? r.body : JSON.stringify(r.body), {
      status: r.status ?? 200,
      headers: { "content-type": r.type ?? "application/json", ...r.headers },
    });
  });
  const ctx: ProviderContext = {
    fetch: fetchFn as unknown as typeof fetch,
    keys,
    resolveMx: async () => [],
    resolveHost: async () => ["93.184.215.14"],
  };
  return { ctx, calls };
}

const person = { first_name: "Ada", last_name: "Lovelace", domain: "acme.example" };
const header = (init: RequestInit | undefined, name: string) => new Headers(init?.headers).get(name);

describe("prospeo", () => {
  const URL_ = "https://api.prospeo.io/enrich-person";

  it("finds a work email from name and domain, key in the X-KEY header", async () => {
    const { ctx, calls } = ctxWith(
      { [URL_]: { body: { error: false, person: { email: { status: "VERIFIED", email: "ada@acme.example", revealed: true } } } } },
      { prospeo: "pk" },
    );
    const res = await PROVIDERS.prospeo!.run("work_email", person, ctx);
    expect(res).toEqual({ fields: { email: "ada@acme.example", email_status: "valid" }, confidence: 90, credits: 1 });
    expect(calls[0]!.init?.method).toBe("POST");
    expect(header(calls[0]!.init, "X-KEY")).toBe("pk");
    expect(calls[0]!.body).toMatchObject({ data: { first_name: "Ada", last_name: "Lovelace", company_website: "acme.example" } });
    expect(calls[0]!.url).not.toContain("pk");
  });

  it("treats NO_MATCH as a miss and explains other errors", async () => {
    const reply = (code: string): Reply => ({ status: 400, body: { error: true, error_code: code } });
    const run = (code: string) => PROVIDERS.prospeo!.run("work_email", person, ctxWith({ [URL_]: reply(code) }, { prospeo: "pk" }).ctx);
    expect(await run("NO_MATCH")).toEqual({ fields: {}, credits: 0 });
    await expect(run("INSUFFICIENT_CREDITS")).rejects.toThrow("out of credits");
    await expect(run("INVALID_API_KEY")).rejects.toThrow("API key rejected");
    await expect(run("INVALID_DATAPOINTS")).rejects.toThrow("INVALID_DATAPOINTS");
  });

  it("finds a mobile from a LinkedIn URL, and ignores masked numbers", async () => {
    const found = ctxWith(
      { [URL_]: { body: { error: false, person: { mobile: { status: "VERIFIED", mobile: "+1 415-555-0134", mobile_international: "+14155550134", revealed: true } } } } },
      { prospeo: "pk" },
    );
    const res = await PROVIDERS.prospeo!.run("phone_number", { linkedin_url: "https://www.linkedin.com/in/ada" }, found.ctx);
    expect(res).toMatchObject({ fields: { phone: "+14155550134" }, credits: 10 });
    expect(found.calls[0]!.body).toMatchObject({ enrich_mobile: true, data: { linkedin_url: "https://www.linkedin.com/in/ada" } });

    const masked = ctxWith(
      { [URL_]: { body: { error: false, person: { mobile: { status: "VERIFIED", mobile: "+1 415-5**-****", revealed: false } } } } },
      { prospeo: "pk" },
    );
    expect((await PROVIDERS.prospeo!.run("phone_number", { linkedin_url: "https://www.linkedin.com/in/ada" }, masked.ctx)).fields).toEqual({});
  });
});

describe("findymail", () => {
  it("finds an email by full name and domain with a Bearer key", async () => {
    const { ctx, calls } = ctxWith(
      { "https://app.findymail.com/api/search/name": { body: { contact: { name: "Ada Lovelace", domain: "acme.example", email: "ada@acme.example" } } } },
      { findymail: "fk" },
    );
    const res = await PROVIDERS.findymail!.run("work_email", person, ctx);
    expect(res).toEqual({ fields: { email: "ada@acme.example", email_status: "valid" }, confidence: 85, credits: 1 });
    expect(header(calls[0]!.init, "Authorization")).toBe("Bearer fk");
    expect(calls[0]!.body).toEqual({ name: "Ada Lovelace", domain: "acme.example" });
  });

  it("treats a missing contact as a free miss", async () => {
    const { ctx } = ctxWith({ "https://app.findymail.com/api/search/name": { body: { contact: null } } }, { findymail: "fk" });
    expect(await PROVIDERS.findymail!.run("work_email", person, ctx)).toEqual({ fields: {}, credits: 0 });
  });

  it("finds a phone from LinkedIn, and a null phone is a miss", async () => {
    const hit = ctxWith({ "https://app.findymail.com/api/search/phone": { body: { phone: "+14155550134", line_type: "Mobile" } } }, { findymail: "fk" });
    expect(await PROVIDERS.findymail!.run("phone_number", { linkedin_url: "linkedin.com/in/ada" }, hit.ctx)).toEqual({
      fields: { phone: "+14155550134", phone_type: "Mobile" },
      credits: 10,
    });
    const miss = ctxWith({ "https://app.findymail.com/api/search/phone": { body: { phone: null, line_type: null } } }, { findymail: "fk" });
    expect((await PROVIDERS.findymail!.run("phone_number", { linkedin_url: "linkedin.com/in/ada" }, miss.ctx)).fields).toEqual({});
  });

  it("verifies an email (a paid check either way)", async () => {
    const yes = ctxWith({ "https://app.findymail.com/api/verify": { body: { email: "ada@acme.example", verified: true, provider: "Google" } } }, { findymail: "fk" });
    expect(await PROVIDERS.findymail!.run("verify_email", { email: "ada@acme.example" }, yes.ctx)).toEqual({
      fields: { status: "valid" },
      confidence: 90,
      credits: 1,
    });
    const no = ctxWith({ "https://app.findymail.com/api/verify": { body: { email: "x@acme.example", verified: false } } }, { findymail: "fk" });
    expect((await PROVIDERS.findymail!.run("verify_email", { email: "x@acme.example" }, no.ctx)).fields).toEqual({ status: "invalid" });
  });

  it("reports running out of credits", async () => {
    const { ctx } = ctxWith({ "https://app.findymail.com": { status: 402, body: { error: "Not enough credits" } } }, { findymail: "fk" });
    await expect(PROVIDERS.findymail!.run("work_email", person, ctx)).rejects.toThrow("out of credits");
  });
});

describe("apollo company enrichment", () => {
  const org = {
    organization: {
      name: "Acme Rockets",
      short_description: "Reusable rockets.",
      industry: "aviation & aerospace",
      estimated_num_employees: 240,
      annual_revenue: 52000000,
      annual_revenue_printed: "52M",
      founded_year: 2019,
      total_funding: 251200000,
      total_funding_printed: "251.2M",
      latest_funding_stage: "Series C",
      latest_funding_round_date: "2026-10-01T00:00:00.000+00:00",
      city: "Austin",
      state: "Texas",
      country: "United States",
      linkedin_url: "http://www.linkedin.com/company/acme-rockets",
      twitter_url: "https://twitter.com/acme",
      technology_names: ["Stripe", "HubSpot", "Next.js"],
    },
  };

  it("maps firmographics and funding from a domain", async () => {
    const { ctx, calls } = ctxWith({ "https://api.apollo.io/api/v1/organizations/enrich": { body: org } }, { apollo: "ak" });
    const res = await PROVIDERS.apollo!.run("company_profile", { domain: "acme.example" }, ctx);
    expect(res.fields).toEqual({
      name: "Acme Rockets",
      description: "Reusable rockets.",
      industry: "aviation & aerospace",
      employee_count: "240",
      revenue: "52M",
      founded_year: "2019",
      total_funding: "251.2M",
      latest_funding_stage: "Series C",
      latest_funding_date: "2026-10-01",
      location: "Austin, Texas, United States",
      linkedin_url: "http://www.linkedin.com/company/acme-rockets",
      twitter_url: "https://twitter.com/acme",
      technologies: "HubSpot, Next.js, Stripe",
    });
    expect(res.credits).toBe(1);
    expect(calls[0]!.init?.method ?? "GET").toBe("GET");
    expect(calls[0]!.url).toBe("https://api.apollo.io/api/v1/organizations/enrich?domain=acme.example");
    expect(header(calls[0]!.init, "x-api-key")).toBe("ak");
  });

  it("answers the tech-stack enrichment too", async () => {
    const { ctx } = ctxWith({ "https://api.apollo.io/api/v1/organizations/enrich": { body: org } }, { apollo: "ak" });
    expect((await PROVIDERS.apollo!.run("tech_stack", { domain: "acme.example" }, ctx)).fields.technologies).toBe("HubSpot, Next.js, Stripe");
  });

  it("treats an unknown domain as a miss", async () => {
    for (const body of [{ organization: null }, { organization: {} }, {}]) {
      const { ctx } = ctxWith({ "https://api.apollo.io/api/v1/organizations/enrich": { body } }, { apollo: "ak" });
      expect(await PROVIDERS.apollo!.run("company_profile", { domain: "nope.example" }, ctx)).toEqual({ fields: {}, credits: 0 });
    }
  });
});

describe("tech-stack detection", () => {
  const html = `<html><head>
    <meta name="generator" content="WordPress 6.9">
    <script src="https://js.stripe.com/v3/"></script>
    <script src="//js.hs-scripts.com/123.js"></script>
    <script async src="https://www.googletagmanager.com/gtag/js?id=G-1"></script>
    <script src="https://widget.intercom.io/widget/abc"></script>
    <link rel="stylesheet" href="/wp-content/themes/x/style.css">
  </head><body>Hello</body></html>`;

  it("finds tools from scripts, links, meta tags and headers", () => {
    expect(detectTech(html, new Headers({ server: "cloudflare" }))).toEqual(["Cloudflare", "Google Analytics", "HubSpot", "Intercom", "Stripe", "WordPress"]);
    expect(detectTech('<script id="__NEXT_DATA__">{}</script><script src="/_next/static/a.js"></script>', new Headers({ "x-vercel-id": "1" }))).toEqual([
      "Next.js",
      "Vercel",
    ]);
  });

  it("doesn't guess from ordinary words on the page", () => {
    expect(detectTech("<p>We love Stripe, HubSpot and WordPress. Pay with stripe.</p>", new Headers())).toEqual([]);
  });

  it("the free website provider answers it without a key", async () => {
    const { ctx } = ctxWith({ "https://acme.example/": { body: html, type: "text/html", headers: { server: "cloudflare" } } });
    const res = await PROVIDERS.website!.run("tech_stack", { domain: "acme.example" }, ctx);
    expect(res.fields.technologies).toBe("Cloudflare, Google Analytics, HubSpot, Intercom, Stripe, WordPress");
    expect(res.credits).toBe(0);
  });

  it("scans a 1 MB page in under 50 ms", async () => {
    const big = html + "<div>filler text</div>".repeat(45_000);
    const { ms } = await fastest(() => detectTech(big, new Headers()), 7);
    expect(ms).toBeLessThan(50);
  });
});

describe("recipes and providers fit together", () => {
  it("has phone and tech-stack enrichments", () => {
    expect(RECIPES.phone_number.inputs.map((i) => i.name)).toEqual(["linkedin_url"]);
    expect(RECIPES.tech_stack.outputs.map((o) => o.name)).toEqual(["technologies"]);
    expect(RECIPES.company_profile.outputs.map((o) => o.name)).toEqual(
      expect.arrayContaining(["revenue", "founded_year", "total_funding", "latest_funding_stage", "latest_funding_date", "location"]),
    );
  });

  it("every default waterfall only names providers that support it, free ones first", () => {
    for (const r of Object.values(RECIPES)) {
      for (const id of r.defaultProviders) expect(PROVIDERS[id]?.recipes, `${r.id}: ${id}`).toContain(r.id);
      const firstPaid = r.defaultProviders.findIndex((id) => PROVIDERS[id]!.keyEnv);
      const lastFree = r.defaultProviders.map((id) => !PROVIDERS[id]!.keyEnv).lastIndexOf(true);
      // Two deliberate exceptions: pattern guessing is a last resort, and BuiltWith is far deeper than the free scan.
      if (r.id !== "work_email" && r.id !== "tech_stack") expect(lastFree < firstPaid || firstPaid === -1, r.id).toBe(true);
    }
    // Every recipe can be answered by at least one provider.
    for (const r of Object.values(RECIPES)) expect(Object.values(PROVIDERS).some((p) => p.recipes.includes(r.id))).toBe(true);
  });
});
