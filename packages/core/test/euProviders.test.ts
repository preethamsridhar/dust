import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { RECIPES } from "../src/recipes.ts";
import { runWaterfall } from "../src/waterfall.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

type Reply = { status?: number; body: unknown };

/** A fake fetch. Each route is a reply, or a list of replies served in turn (the last one repeats). */
function ctxWith(routes: Record<string, Reply | Reply[]>, keys: Record<string, string> = {}) {
  const calls: { url: string; method: string; headers: Headers; body?: unknown }[] = [];
  const served: Record<string, number> = {};
  const sleeps: number[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    calls.push({
      url: u,
      method: init?.method ?? "GET",
      headers: new Headers(init?.headers),
      body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
    });
    const match = Object.keys(routes)
      .filter((prefix) => u.startsWith(prefix))
      .sort((a, b) => b.length - a.length)[0];
    if (!match) return new Response("not found", { status: 404 });
    const r = routes[match]!;
    const i = served[match] ?? 0;
    served[match] = i + 1;
    const reply = Array.isArray(r) ? r[Math.min(i, r.length - 1)]! : r;
    return new Response(typeof reply.body === "string" ? reply.body : JSON.stringify(reply.body), {
      status: reply.status ?? 200,
      headers: { "content-type": "application/json" },
    });
  });
  const ctx: ProviderContext = {
    fetch: fetchFn as unknown as typeof fetch,
    keys,
    resolveMx: async () => [],
    resolveHost: async () => ["93.184.215.14"],
    // Polling waits are recorded, not slept, so tests stay fast.
    sleep: async (ms) => {
      sleeps.push(ms);
    },
  };
  return { ctx, calls, sleeps };
}

async function timed<T>(fn: () => Promise<T>): Promise<{ value: T; ms: number }> {
  const t = performance.now();
  const value = await fn();
  return { value, ms: performance.now() - t };
}

const person = { first_name: "Ada", last_name: "Lovelace", domain: "acme.example" };
const linkedin = { linkedin_url: "https://www.linkedin.com/in/ada-lovelace-example" };

// ---------------------------------------------------------------- Dropcontact

describe("dropcontact", () => {
  const SUBMIT = "https://api.dropcontact.com/v1/enrich/all";
  const POLL = `${SUBMIT}/req_1`;
  const accepted: Reply = { body: { credits_left: 100, request_id: "req_1", error: false, success: true } };
  const notReady: Reply = { body: { error: false, reason: "Request not ready yet, try again in 30 seconds", success: false } };
  const ready = (record: Record<string, unknown>): Reply => ({ body: { error: false, success: true, credits_left: 99, data: [record] } });

  it("submits, polls until ready and returns a nominative email, key in X-Access-Token", async () => {
    const { ctx, calls, sleeps } = ctxWith(
      {
        [SUBMIT]: accepted,
        [POLL]: [notReady, notReady, ready({ email: [{ email: "ada@acme.example", qualification: "nominative@pro" }] })],
      },
      { dropcontact: "dk" },
    );
    const { value: res, ms } = await timed(() => PROVIDERS.dropcontact!.run("work_email", person, ctx));
    expect(res).toEqual({ fields: { email: "ada@acme.example", email_status: "valid" }, confidence: 90, credits: 1 });
    expect(calls[0]).toMatchObject({ url: SUBMIT, method: "POST" });
    expect(calls[0]!.headers.get("X-Access-Token")).toBe("dk");
    expect(calls[0]!.body).toEqual({
      data: [{ first_name: "Ada", last_name: "Lovelace", website: "acme.example" }],
      language: "en",
    });
    expect(calls.slice(1).map((c) => c.url)).toEqual([POLL, POLL, POLL]);
    expect(calls[1]!.headers.get("X-Access-Token")).toBe("dk");
    expect(calls.every((c) => !c.url.includes("dk"))).toBe(true);
    // It waits before each poll and backs off, without hammering the API.
    expect(sleeps.length).toBe(3);
    expect(sleeps[0]).toBeGreaterThanOrEqual(2000);
    expect(sleeps[2]).toBeGreaterThan(sleeps[0]!);
    expect(ms).toBeLessThan(COLD_CALL_MS);
  });

  it("a miss is free, and non-personal emails don't count as a work email", async () => {
    const run = async (record: Record<string, unknown>) =>
      PROVIDERS.dropcontact!.run(
        "work_email",
        person,
        ctxWith({ [SUBMIT]: accepted, [POLL]: ready(record) }, { dropcontact: "dk" }).ctx,
      );
    expect(await run({ first_name: "Ada" })).toEqual({ fields: {}, credits: 0 });
    expect(await run({ email: [{ email: "hello@acme.example", qualification: "generic@pro" }] })).toEqual({ fields: {}, credits: 0 });
    expect(await run({ email: [{ email: "ada@gmail.example", qualification: "nominative@perso" }] })).toEqual({ fields: {}, credits: 0 });
    expect(await run({ email: [{ email: "ada@acme.example", qualification: "Do_Not_Contact@pro" }] })).toEqual({ fields: {}, credits: 0 });
    // A catch-all domain can't be checked: kept, but below the bar, so a better answer wins.
    const catchAll = await run({ email: [{ email: "ada@acme.example", qualification: "catch-all@pro" }] });
    expect(catchAll.fields).toEqual({ email: "ada@acme.example", email_status: "accept_all" });
    expect(catchAll.confidence).toBeLessThan(RECIPES.work_email.minConfidence);
  });

  it("finds a mobile number from a LinkedIn URL", async () => {
    const { ctx, calls } = ctxWith(
      { [SUBMIT]: accepted, [POLL]: ready({ mobile_phone: "+33 6 12 34 56 78", phone: "+33 1 23 45 67 89" }) },
      { dropcontact: "dk" },
    );
    const res = await PROVIDERS.dropcontact!.run("phone_number", linkedin, ctx);
    // `phone` is the company switchboard, so only `mobile_phone` answers this.
    expect(res).toEqual({ fields: { phone: "+33 6 12 34 56 78", phone_type: "Mobile" }, credits: 0 });
    expect(calls[0]!.body).toMatchObject({ data: [{ linkedin: linkedin.linkedin_url }] });

    const switchboardOnly = ctxWith({ [SUBMIT]: accepted, [POLL]: ready({ phone: "+33 1 23 45 67 89" }) }, { dropcontact: "dk" });
    expect((await PROVIDERS.dropcontact!.run("phone_number", linkedin, switchboardOnly.ctx)).fields).toEqual({});
  });

  it("enriches a person: title, LinkedIn, email and company", async () => {
    const { ctx } = ctxWith(
      {
        [SUBMIT]: accepted,
        [POLL]: ready({
          job: "Head of Engineering",
          linkedin: "www.linkedin.com/in/ada-lovelace-example",
          company: "Acme",
          email: [{ email: "ada@acme.example", qualification: "nominative@pro" }],
        }),
      },
      { dropcontact: "dk" },
    );
    const res = await PROVIDERS.dropcontact!.run("person_profile", person, ctx);
    expect(res.fields).toEqual({
      title: "Head of Engineering",
      linkedin_url: "https://www.linkedin.com/in/ada-lovelace-example",
      email: "ada@acme.example",
      company_name: "Acme",
    });
    expect(res.credits).toBe(1);
  });

  it("verifies an email from its qualification (always one credit)", async () => {
    const run = async (qualification: string) =>
      PROVIDERS.dropcontact!.run(
        "verify_email",
        { email: "ada@acme.example" },
        ctxWith({ [SUBMIT]: accepted, [POLL]: ready({ email: [{ email: "ada@acme.example", qualification }] }) }, { dropcontact: "dk" })
          .ctx,
      );
    expect(await run("nominative@pro")).toEqual({ fields: { status: "valid" }, confidence: 90, credits: 1 });
    expect((await run("catch-all@pro")).fields).toEqual({ status: "accept_all" });
    expect((await run("invalid@pro")).fields).toEqual({ status: "invalid" });
    expect((await run("nominative@disposable")).fields).toEqual({ status: "disposable" });
    expect((await run("nominative@invalid domain")).fields).toEqual({ status: "invalid" });
  });

  it("gives up after about two minutes without charging again", async () => {
    const { ctx, calls, sleeps } = ctxWith({ [SUBMIT]: accepted, [POLL]: notReady }, { dropcontact: "dk" });
    await expect(PROVIDERS.dropcontact!.run("work_email", person, ctx)).rejects.toMatchObject({
      message: expect.stringContaining("still working"),
      retryable: false,
    });
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
    const waited = sleeps.reduce((a, b) => a + b, 0);
    expect(waited).toBeGreaterThanOrEqual(110_000);
    expect(waited).toBeLessThanOrEqual(130_000);
  });

  it("rides out a failed poll without submitting (and paying) again", async () => {
    const { ctx, calls } = ctxWith(
      { [SUBMIT]: accepted, [POLL]: [{ status: 503, body: "" }, ready({ email: [{ email: "ada@acme.example", qualification: "nominative@pro" }] })] },
      { dropcontact: "dk" },
    );
    expect((await PROVIDERS.dropcontact!.run("work_email", person, ctx)).fields.email).toBe("ada@acme.example");
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });

  it("explains errors: bad key, no credits, bad request", async () => {
    const run = (reply: Reply) =>
      PROVIDERS.dropcontact!.run("work_email", person, ctxWith({ [SUBMIT]: reply }, { dropcontact: "dk" }).ctx);
    await expect(run({ status: 401, body: { error: true, reason: "invalid-api-key" } })).rejects.toThrow("API key rejected");
    await expect(
      run({ status: 403, body: { error: true, detail: "You submitted 1 valid items but only have 0 credits left" } }),
    ).rejects.toThrow("out of credits");
    await expect(run({ status: 403, body: { error: true, reason: "Sorry, you must contact the support to enable your API access!" } })).rejects.toThrow(
      "API access",
    );
    await expect(run({ status: 200, body: { error: true, success: false, reason: "Missing data in JSON" } })).rejects.toThrow("Missing data");
  });

  it("stops waiting as soon as the run is cancelled", async () => {
    const abort = new AbortController();
    const { ctx } = ctxWith({ [SUBMIT]: accepted, [POLL]: notReady }, { dropcontact: "dk" });
    ctx.sleep = async () => abort.abort();
    ctx.signal = abort.signal;
    const { ms } = await timed(() => PROVIDERS.dropcontact!.run("work_email", person, ctx).catch((e: Error) => e));
    expect(ms).toBeLessThan(COLD_CALL_MS);
  });
});

// ---------------------------------------------------------------- Lusha

describe("lusha", () => {
  const URL_ = "https://api.lusha.com/v3/contacts/search-and-enrich";
  const result = (r: Record<string, unknown>, billing: Record<string, unknown> = { creditsCharged: 6 }): Reply => ({
    body: { requestId: "r1", results: [{ clientReferenceId: "1", ...r }], billing },
  });

  it("finds a phone from a LinkedIn URL, preferring mobile, key in the api_key header", async () => {
    const { ctx, calls } = ctxWith(
      {
        [URL_]: result({
          phones: [
            { number: "+33123456789", type: "work" },
            { number: "+33612345678", type: "mobile" },
            { number: "+33698765432", type: "direct" },
          ],
        }),
      },
      { lusha: "lk" },
    );
    const { value: res, ms } = await fastest(() => PROVIDERS.lusha!.run("phone_number", linkedin, ctx));
    expect(res).toEqual({ fields: { phone: "+33612345678", phone_type: "Mobile" }, credits: 6 });
    expect(calls[0]).toMatchObject({ url: URL_, method: "POST" });
    expect(calls[0]!.headers.get("api_key")).toBe("lk");
    expect(calls[0]!.body).toEqual({ contacts: [{ clientReferenceId: "1", linkedinUrl: linkedin.linkedin_url }], reveal: ["phones"] });
    expect(ms).toBeLessThan(COLD_CALL_MS);
  });

  it("skips numbers marked do-not-call", async () => {
    const { ctx } = ctxWith(
      { [URL_]: result({ phones: [{ number: "+33612345678", type: "mobile", doNotCall: true }, { number: "+33698765432", type: "direct" }] }) },
      { lusha: "lk" },
    );
    expect((await PROVIDERS.lusha!.run("phone_number", linkedin, ctx)).fields).toEqual({ phone: "+33698765432", phone_type: "Direct" });
    const onlyDnc = ctxWith({ [URL_]: result({ phones: [{ number: "+33612345678", type: "mobile", doNotCall: true }] }, {}) }, { lusha: "lk" });
    expect((await PROVIDERS.lusha!.run("phone_number", linkedin, onlyDnc.ctx)).fields).toEqual({});
  });

  it("finds a work email by name and company domain", async () => {
    const { ctx, calls } = ctxWith(
      {
        [URL_]: result(
          { emails: [{ email: "ada@home.example", type: "private" }, { email: "ada@acme.example", type: "work" }] },
          { creditsCharged: 2 },
        ),
      },
      { lusha: "lk" },
    );
    const res = await PROVIDERS.lusha!.run("work_email", person, ctx);
    expect(res).toEqual({ fields: { email: "ada@acme.example", email_status: "unverified" }, credits: 2 });
    expect(calls[0]!.body).toEqual({
      contacts: [{ clientReferenceId: "1", firstName: "Ada", lastName: "Lovelace", companyDomain: "acme.example" }],
      reveal: ["emails"],
    });
  });

  it("treats not found and compliance blocks as free misses; other failures as errors", async () => {
    const run = (r: Record<string, unknown>) =>
      PROVIDERS.lusha!.run("phone_number", linkedin, ctxWith({ [URL_]: result(r, { creditsCharged: 0 }) }, { lusha: "lk" }).ctx);
    expect(await run({ error: { code: "NOT_FOUND" } })).toEqual({ fields: {}, credits: 0 });
    expect(await run({ error: { code: "COMPLIANCE_RESTRICTED" } })).toEqual({ fields: {}, credits: 0 });
    expect(await run({ phones: [] })).toEqual({ fields: {}, credits: 0 });
    await expect(run({ error: { code: "ENRICH_FAILED" } })).rejects.toMatchObject({ retryable: true });
    const run2 = (reply: Reply) => PROVIDERS.lusha!.run("phone_number", linkedin, ctxWith({ [URL_]: reply }, { lusha: "lk" }).ctx);
    await expect(run2({ status: 401, body: { statusCode: 401, message: "Unauthorized", errors: [] } })).rejects.toThrow("API key rejected");
    await expect(run2({ status: 402, body: { statusCode: 402, message: "Payment required", errors: [] } })).rejects.toThrow("out of credits");
    await expect(run2({ status: 429, body: { statusCode: 429, message: "Too Many Requests", errors: [] } })).rejects.toThrow("rate limited");
  });
});

// ---------------------------------------------------------------- BuiltWith

describe("builtwith", () => {
  const URL_ = "https://api.builtwith.com/v27/api.json";
  const tech = (Name: string, confidence = 1) => ({ Name, Tag: "x", Categories: [], FirstDetected: 1, LastDetected: 2, IsPremium: "No", confidence });

  it("lists live technologies across every path, deduplicated and sorted; key in a header", async () => {
    const { ctx, calls } = ctxWith(
      {
        [URL_]: {
          body: {
            Results: [
              {
                Lookup: "acme.example",
                Result: {
                  Paths: [
                    { Domain: "acme.example", Technologies: [tech("Stripe"), tech("HubSpot"), tech("Google Tag Manager")] },
                    { Domain: "acme.example", SubDomain: "docs", Technologies: [tech("HubSpot"), tech("Algolia"), tech("Unsure", 0)] },
                  ],
                },
              },
            ],
            Errors: [],
          },
        },
      },
      { builtwith: "bk" },
    );
    const { value: res, ms } = await fastest(() => PROVIDERS.builtwith!.run("tech_stack", { domain: "https://www.acme.example/pricing" }, ctx));
    expect(res).toEqual({ fields: { technologies: "Algolia, Google Tag Manager, HubSpot, Stripe" }, confidence: 90, credits: 1 });
    const u = new URL(calls[0]!.url);
    expect(u.searchParams.get("LOOKUP")).toBe("acme.example");
    expect(u.searchParams.get("LIVEONLY")).toBe("yes");
    expect(u.searchParams.has("KEY")).toBe(false);
    expect(calls[0]!.headers.get("Authorization")).toBe("API bk");
    expect(ms).toBeLessThan(COLD_CALL_MS);
  });

  it("maps BuiltWith's error codes", async () => {
    const run = (Code: number) =>
      PROVIDERS.builtwith!.run(
        "tech_stack",
        { domain: "acme.example" },
        ctxWith({ [URL_]: { body: { Results: [], Errors: [{ Lookup: null, Code, Message: "msg" }] } } }, { builtwith: "bk" }).ctx,
      );
    await expect(run(-2)).rejects.toThrow("API key rejected");
    await expect(run(-3)).rejects.toThrow("out of credits");
    expect(await run(-8)).toEqual({ fields: {}, credits: 0 });
    await expect(run(-99)).rejects.toMatchObject({ retryable: true });
  });

  it("an empty result is a miss that still used the lookup", async () => {
    const { ctx } = ctxWith({ [URL_]: { body: { Results: [{ Lookup: "acme.example", Result: { Paths: [] } }], Errors: [] } } }, { builtwith: "bk" });
    expect(await PROVIDERS.builtwith!.run("tech_stack", { domain: "acme.example" }, ctx)).toEqual({ fields: {}, credits: 1 });
  });
});

// ---------------------------------------------------------------- waterfalls

describe("default waterfalls with the new providers", () => {
  it("phone numbers try Lusha and Dropcontact for European coverage", () => {
    expect(RECIPES.phone_number.defaultProviders).toEqual(["findymail", "prospeo", "leadmagic", "lusha", "rocketreach", "datagma", "dropcontact"]);
    expect(RECIPES.work_email.defaultProviders).toEqual(
      expect.arrayContaining(["dropcontact", "lusha"]),
    );
    expect(RECIPES.work_email.defaultProviders.at(-1)).toBe("pattern");
  });

  it("tech stack asks BuiltWith first when it has a key, and the free scan otherwise", async () => {
    expect(RECIPES.tech_stack.defaultProviders).toEqual(["builtwith", "website", "apollo"]);
    const { ctx } = ctxWith({});
    ctx.fetch = (async () =>
      new Response('<html><script src="https://js.stripe.com/v3"></script></html>', {
        headers: { "content-type": "text/html" },
      })) as unknown as typeof fetch;
    const { value: res, ms } = await fastest(() =>
      runWaterfall({ recipe: "tech_stack", output: "technologies", input: { domain: "acme.example" }, providers: RECIPES.tech_stack.defaultProviders, ctx }),
    );
    expect(res.provider).toBe("website");
    expect(res.attempts[0]).toMatchObject({ provider: "builtwith", outcome: "skipped", note: "no API key" });
    expect(ms).toBeLessThan(200);
  });
});
