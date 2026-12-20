import { describe, expect, it, vi } from "vitest";
import { emailCandidates, isPublicDomain, parseHomepage, PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";

function ctxWith(responses: Record<string, { status?: number; body: unknown; type?: string }>, keys = {}) {
  const calls: { url: string; init?: RequestInit }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init?: RequestInit) => {
    const u = String(url);
    calls.push({ url: u, init });
    const match = Object.entries(responses).find(([prefix]) => u.startsWith(prefix));
    if (!match) return new Response("not found", { status: 404 });
    const { status = 200, body, type = "application/json" } = match[1];
    return new Response(typeof body === "string" ? body : JSON.stringify(body), {
      status,
      headers: { "content-type": type },
    });
  });
  const ctx: ProviderContext = {
    fetch: fetchFn as unknown as typeof fetch,
    keys,
    resolveMx: async (d) => (d === "acme.io" ? [{ exchange: "mx.acme.io", priority: 10 }] : []),
  };
  return { ctx, calls };
}

const person = { first_name: "Ada", last_name: "Lovelace", domain: "acme.io" };

describe("hunter", () => {
  it("finds an email with the key in a header, never in the URL", async () => {
    const { ctx, calls } = ctxWith(
      { "https://api.hunter.io/v2/email-finder": { body: { data: { email: "ada@acme.io", score: 94, verification: { status: "valid" } } } } },
      { hunter: "secret" },
    );
    const res = await PROVIDERS.hunter!.run("work_email", person, ctx);
    expect(res).toEqual({ fields: { email: "ada@acme.io", email_status: "valid" }, confidence: 94, credits: 1 });
    expect(calls[0]!.url).not.toContain("secret");
    expect((calls[0]!.init!.headers as Record<string, string>)["X-API-KEY"]).toBe("secret");
  });

  it("treats a null email as a miss and a 401 as an error", async () => {
    const { ctx } = ctxWith({ "https://api.hunter.io": { body: { data: { email: null } } } }, { hunter: "k" });
    expect((await PROVIDERS.hunter!.run("work_email", person, ctx)).fields).toEqual({});
    const bad = ctxWith({ "https://api.hunter.io": { status: 401, body: {} } }, { hunter: "k" });
    await expect(PROVIDERS.hunter!.run("work_email", person, bad.ctx)).rejects.toThrow("API key rejected");
  });
});

describe("apollo", () => {
  it("maps a match and drops the locked-email placeholder", async () => {
    const { ctx, calls } = ctxWith(
      {
        "https://api.apollo.io/api/v1/people/match": {
          body: {
            person: {
              email: "email_not_unlocked@domain.com",
              email_status: "verified",
              title: "CTO",
              linkedin_url: "http://www.linkedin.com/in/ada",
              organization: { name: "Acme" },
            },
          },
        },
      },
      { apollo: "k" },
    );
    const res = await PROVIDERS.apollo!.run("person_profile", person, ctx);
    expect(res.fields).toMatchObject({ email: null, title: "CTO", linkedin_url: "http://www.linkedin.com/in/ada", company_name: "Acme" });
    expect(calls[0]!.init!.method).toBe("POST");
  });
});

describe("pdl", () => {
  it("treats 404 as no match and ignores boolean placeholders", async () => {
    const none = ctxWith({ "https://api.peopledatalabs.com": { status: 404, body: { status: 404 } } }, { pdl: "k" });
    expect((await PROVIDERS.pdl!.run("work_email", person, none.ctx)).fields).toEqual({});

    const gated = ctxWith(
      {
        "https://api.peopledatalabs.com/v5/person/enrich": {
          body: { likelihood: 8, data: { work_email: true, job_title: "cto", linkedin_url: "linkedin.com/in/ada" } },
        },
      },
      { pdl: "k" },
    );
    const res = await PROVIDERS.pdl!.run("person_profile", person, gated.ctx);
    expect(res.fields).toMatchObject({ email: null, title: "cto", linkedin_url: "https://linkedin.com/in/ada" });
    expect(res.confidence).toBe(80);
  });
});

describe("website", () => {
  const html = `<html><head><title>Acme | Rockets for everyone</title>
    <meta name="description" content="We build rockets &amp; more.">
    </head><body>
    <a href="https://www.linkedin.com/company/acme">LinkedIn</a>
    <a href="https://twitter.com/share?u=1">share</a>
    <a href="https://x.com/acmeHQ">X</a>
    <a href="mailto:hello@acme.io?subject=hi">Email</a>
    <img src="logo@2x.png"> contact: sales@other.com
    </body></html>`;

  it("parses name, description, socials and prefers an on-domain email", () => {
    expect(parseHomepage(html, "acme.io")).toEqual({
      name: "Acme",
      description: "We build rockets & more.",
      linkedin_url: "https://www.linkedin.com/company/acme",
      twitter_url: "https://x.com/acmeHQ",
      contact_email: "hello@acme.io",
    });
  });

  it("refuses private and IP targets", async () => {
    expect(isPublicDomain("acme.io")).toBe(true);
    expect(isPublicDomain("localhost")).toBe(false);
    expect(isPublicDomain("10.0.0.1")).toBe(false);
    expect(isPublicDomain("db.internal")).toBe(false);
    const { ctx } = ctxWith({});
    await expect(PROVIDERS.website!.run("company_profile", { domain: "127.0.0.1" }, ctx)).rejects.toThrow();
  });

  it("fetches the homepage over https", async () => {
    const { ctx, calls } = ctxWith({ "https://acme.io": { body: html, type: "text/html; charset=utf-8" } });
    const res = await PROVIDERS.website!.run("company_profile", { domain: "acme.io" }, ctx);
    expect(calls[0]!.url).toBe("https://acme.io/");
    expect(res.fields.name).toBe("Acme");
    expect(res.credits).toBe(0);
  });
});

describe("pattern and mx", () => {
  it("builds normalised candidates", () => {
    expect(emailCandidates("Zoë", "O'Brien", "acme.io").slice(0, 3)).toEqual([
      "zoe.obrien@acme.io",
      "zoe@acme.io",
      "zobrien@acme.io",
    ]);
  });

  it("only guesses for domains with mail servers", async () => {
    const { ctx } = ctxWith({});
    expect((await PROVIDERS.pattern!.run("work_email", person, ctx)).fields.email).toBe("ada.lovelace@acme.io");
    expect((await PROVIDERS.pattern!.run("work_email", { ...person, domain: "nomail.io" }, ctx)).fields).toEqual({});
  });

  it("flags malformed addresses and dead domains", async () => {
    const { ctx } = ctxWith({});
    expect((await PROVIDERS.mx!.run("verify_email", { email: "nope" }, ctx)).fields.status).toBe("invalid");
    expect((await PROVIDERS.mx!.run("verify_email", { email: "a@dead.io" }, ctx)).fields.status).toBe("no_mail_server");
    expect((await PROVIDERS.mx!.run("verify_email", { email: "a@acme.io" }, ctx)).fields.status).toBe("domain_ok");
  });
});
