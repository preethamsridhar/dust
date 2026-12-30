// Adapters for paid data providers. Each takes the user's own API key.
// Docs: hunter.io/api-documentation/v2, docs.apollo.io (People Enrichment,
// Organization Enrichment), prospeo.io/api-docs (Enrich Person),
// app.findymail.com/docs, docs.peopledatalabs.com (Person and Company Enrichment).

import { extractDomain } from "../template.ts";
import { getJson, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./types.ts";

const str = (v: unknown): string | null => (typeof v === "string" && v.trim() ? v.trim() : null);

/** Providers often return LinkedIn URLs without a scheme. */
export function normalizeUrl(v: unknown): string | null {
  const s = str(v);
  if (!s) return null;
  return /^https?:\/\//i.test(s) ? s : `https://${s}`;
}

const MISS: ProviderResult = { fields: {}, credits: 0 };

/** s as an MD5 or SHA-256 email hash (lower-case hex, an optional "md5:" or "sha256:" prefix dropped), or null. */
export function emailHash(s: string): string | null {
  const h = s.trim().toLowerCase().replace(/^(sha-?256|md5):/, "");
  return /^(?:[0-9a-f]{32}|[0-9a-f]{64})$/.test(h) ? h : null;
}

/** The hashed_email recipe's hash, refused before any request (and any credit) when it isn't one. */
function hashInput(input: Record<string, string | undefined>): string {
  const h = emailHash(input.email_hash ?? "");
  if (!h) throw new ProviderError("that isn't an MD5 or SHA-256 email hash (32 or 64 hex characters)");
  return h;
}

/** Capitalizes a name a provider sent in lower case ("ada lovelace" -> "Ada Lovelace"). */
function nameCase(s: string | null): string | null {
  if (!s || s !== s.toLowerCase()) return s;
  return s.replace(/(^|[ '-])(\p{L})/gu, (_, sep: string, c: string) => sep + c.toUpperCase());
}

// ---------------------------------------------------------------- Hunter

interface HunterFinder {
  data?: { email?: string | null; score?: number | null; verification?: { status?: string | null } | null };
}
interface HunterVerifier {
  data?: { status?: string | null; score?: number | null };
}

export const hunter: Provider = {
  id: "hunter",
  name: "Hunter",
  description: "Email finder and verifier.",
  keyEnv: "HUNTER_API_KEY",
  signupUrl: "https://hunter.io/api",
  recipes: ["work_email", "verify_email"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "hunter");
    const headers = { "X-API-KEY": key };
    if (recipe === "work_email") {
      const q = new URLSearchParams({ domain: input.domain!, first_name: input.first_name!, last_name: input.last_name! });
      const { body } = await getJson<HunterFinder>(ctx, `https://api.hunter.io/v2/email-finder?${q}`, { headers });
      const email = str(body?.data?.email);
      if (!email) return MISS;
      return {
        fields: { email, email_status: str(body?.data?.verification?.status) ?? "unverified" },
        confidence: body?.data?.score ?? undefined,
        credits: 1,
      };
    }
    const q = new URLSearchParams({ email: input.email! });
    const { status, body } = await getJson<HunterVerifier>(ctx, `https://api.hunter.io/v2/email-verifier?${q}`, {
      headers,
    });
    // 202 means Hunter is still checking; treat as no answer yet.
    const s = status === 202 ? null : str(body?.data?.status);
    if (!s) return MISS;
    const score = body?.data?.score;
    return { fields: { status: s, score: score == null ? null : String(score) }, confidence: score ?? undefined, credits: 1 };
  },
};

// ---------------------------------------------------------------- Apollo

interface ApolloMatch {
  person?: {
    email?: string | null;
    email_status?: string | null;
    title?: string | null;
    linkedin_url?: string | null;
    first_name?: string | null;
    last_name?: string | null;
    organization?: { name?: string | null; primary_domain?: string | null } | null;
  } | null;
}

const APOLLO_CONFIDENCE: Record<string, number> = { verified: 90, likely_to_engage: 70, guessed: 40 };

interface ApolloOrg {
  organization?: Record<string, unknown> | null;
}

const num = (v: unknown): string | null => (typeof v === "number" && Number.isFinite(v) ? String(v) : null);

/** Organization Enrichment: one credit per company, firmographics, funding and technologies. */
async function apolloCompany(ctx: ProviderContext, key: string, domain: string): Promise<ProviderResult> {
  const q = new URLSearchParams({ domain });
  const { body } = await getJson<ApolloOrg>(ctx, `https://api.apollo.io/api/v1/organizations/enrich?${q}`, {
    headers: { "x-api-key": key, "Cache-Control": "no-cache" },
  });
  const o = body?.organization;
  if (!o || !str(o.name)) return MISS;
  const tech = Array.isArray(o.technology_names) ? o.technology_names.filter((t): t is string => typeof t === "string" && Boolean(t.trim())) : [];
  const date = str(o.latest_funding_round_date);
  return {
    fields: {
      name: str(o.name),
      description: str(o.short_description),
      industry: str(o.industry),
      employee_count: num(o.estimated_num_employees),
      revenue: str(o.annual_revenue_printed) ?? num(o.annual_revenue),
      founded_year: num(o.founded_year),
      total_funding: str(o.total_funding_printed) ?? num(o.total_funding),
      latest_funding_stage: str(o.latest_funding_stage),
      latest_funding_date: date ? date.slice(0, 10) : null,
      location: [o.city, o.state, o.country].map(str).filter(Boolean).join(", ") || null,
      linkedin_url: normalizeUrl(o.linkedin_url),
      twitter_url: normalizeUrl(o.twitter_url),
      technologies: tech.length ? [...new Set(tech)].sort((a, b) => a.localeCompare(b)).join(", ") : null,
    },
    credits: 1,
  };
}

export const apollo: Provider = {
  id: "apollo",
  name: "Apollo",
  description: "People match (email, title, LinkedIn) and company data: size, revenue, funding, tech stack.",
  keyEnv: "APOLLO_API_KEY",
  signupUrl: "https://www.apollo.io/",
  recipes: ["work_email", "person_profile", "company_profile", "tech_stack", "hashed_email"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "apollo");
    if (recipe === "company_profile" || recipe === "tech_stack") return apolloCompany(ctx, key, input.domain!);
    const hashed = recipe === "hashed_email";
    const q = hashed ? new URLSearchParams({ hashed_email: hashInput(input) }) : new URLSearchParams({ first_name: input.first_name!, last_name: input.last_name!, domain: input.domain! });
    if (!hashed && input.linkedin_url) q.set("linkedin_url", input.linkedin_url);
    const { body } = await getJson<ApolloMatch>(ctx, `https://api.apollo.io/api/v1/people/match?${q}`, {
      method: "POST",
      headers: { "x-api-key": key, "Content-Type": "application/json", "Cache-Control": "no-cache" },
    });
    const p = body?.person;
    if (!p) return MISS;
    let email = str(p.email);
    // Apollo returns a placeholder address when the email isn't unlocked.
    if (email && /email_not_unlocked/i.test(email)) email = null;
    const status = str(p.email_status);
    return {
      fields: {
        email,
        email_status: email ? (status ?? "unknown") : null,
        title: str(p.title),
        linkedin_url: normalizeUrl(p.linkedin_url),
        company_name: str(p.organization?.name),
        company_domain: p.organization?.primary_domain ? extractDomain(p.organization.primary_domain) || null : null,
        // A hash identifies nobody by itself: the name is part of the answer.
        ...(hashed ? { first_name: str(p.first_name), last_name: str(p.last_name) } : {}),
      },
      confidence: email && status ? (APOLLO_CONFIDENCE[status] ?? 50) : undefined,
      credits: 1,
    };
  },
};

// ---------------------------------------------------------------- People Data Labs

interface PdlPerson {
  likelihood?: number;
  data?: Record<string, unknown>;
}
interface PdlCompany {
  likelihood?: number;
  name?: unknown;
  summary?: unknown;
  industry?: unknown;
  employee_count?: unknown;
  linkedin_url?: unknown;
  twitter_url?: unknown;
}

export const pdl: Provider = {
  id: "pdl",
  name: "People Data Labs",
  description: "Person and company enrichment.",
  keyEnv: "PDL_API_KEY",
  signupUrl: "https://www.peopledatalabs.com/",
  recipes: ["work_email", "person_profile", "company_profile", "hashed_email"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "pdl");
    const headers = { "X-Api-Key": key };
    if (recipe === "hashed_email") {
      const q = new URLSearchParams({ email_hash: hashInput(input), min_likelihood: "2" });
      const { status, body } = await getJson<PdlPerson>(ctx, `https://api.peopledatalabs.com/v5/person/enrich?${q}`, { headers });
      if (status === 404 || !body?.data) return MISS;
      const d = body.data;
      const site = str(d.job_company_website);
      return {
        fields: {
          first_name: nameCase(str(d.first_name)),
          last_name: nameCase(str(d.last_name)),
          email: str(d.work_email),
          title: str(d.job_title),
          company_name: str(d.job_company_name),
          company_domain: site ? extractDomain(site) || null : null,
          linkedin_url: normalizeUrl(d.linkedin_url),
        },
        confidence: body.likelihood != null ? body.likelihood * 10 : undefined,
        credits: 1,
      };
    }
    if (recipe === "company_profile") {
      const q = new URLSearchParams({ website: input.domain! });
      const { status, body } = await getJson<PdlCompany>(
        ctx,
        `https://api.peopledatalabs.com/v5/company/enrich?${q}`,
        { headers },
      );
      if (status === 404 || !body) return MISS;
      const count = body.employee_count;
      return {
        fields: {
          name: str(body.name),
          description: str(body.summary),
          industry: str(body.industry),
          employee_count: typeof count === "number" ? String(count) : null,
          linkedin_url: normalizeUrl(body.linkedin_url),
          twitter_url: normalizeUrl(body.twitter_url),
        },
        confidence: body.likelihood != null ? body.likelihood * 10 : undefined,
        credits: 1,
      };
    }
    const q = new URLSearchParams({
      first_name: input.first_name!,
      last_name: input.last_name!,
      company: input.domain!,
      min_likelihood: "2",
    });
    if (input.linkedin_url) q.set("profile", input.linkedin_url);
    const { status, body } = await getJson<PdlPerson>(ctx, `https://api.peopledatalabs.com/v5/person/enrich?${q}`, {
      headers,
    });
    if (status === 404 || !body?.data) return MISS;
    const d = body.data;
    // On some plans PDL returns `true` instead of the value for gated fields.
    const email = str(d.work_email);
    return {
      fields: {
        email,
        email_status: email ? "unverified" : null,
        title: str(d.job_title),
        linkedin_url: normalizeUrl(d.linkedin_url),
        company_name: str(d.job_company_name),
      },
      confidence: body.likelihood != null ? body.likelihood * 10 : undefined,
      credits: 1,
    };
  },
};

// ---------------------------------------------------------------- Prospeo

interface ProspeoReply {
  error?: boolean;
  error_code?: string;
  person?: {
    email?: { status?: string | null; email?: string | null; revealed?: boolean } | null;
    mobile?: { status?: string | null; mobile?: string | null; mobile_international?: string | null; revealed?: boolean } | null;
  } | null;
}

export const prospeo: Provider = {
  id: "prospeo",
  name: "Prospeo",
  description: "Work emails, and mobile numbers from a LinkedIn profile.",
  keyEnv: "PROSPEO_API_KEY",
  signupUrl: "https://prospeo.io/api",
  recipes: ["work_email", "phone_number"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "prospeo");
    const phone = recipe === "phone_number";
    const data = phone
      ? { linkedin_url: input.linkedin_url! }
      : { first_name: input.first_name!, last_name: input.last_name!, company_website: input.domain! };
    // Prospeo answers "no match" and its other errors as HTTP 400 with an error_code.
    const { status, body } = await getJson<ProspeoReply>(
      ctx,
      "https://api.prospeo.io/enrich-person",
      {
        method: "POST",
        headers: { "X-KEY": key, "Content-Type": "application/json" },
        body: JSON.stringify({ only_verified_email: false, enrich_mobile: phone, only_verified_mobile: false, data }),
      },
      [400, 404],
    );
    if (status === 400 || body?.error) {
      const code = body?.error_code ?? "unknown error";
      if (code === "NO_MATCH") return MISS;
      if (code === "INSUFFICIENT_CREDITS") throw new ProviderError("out of credits", status);
      if (code === "INVALID_API_KEY") throw new ProviderError("API key rejected", status);
      throw new ProviderError(`Prospeo: ${code}`, status, code === "INTERNAL_ERROR");
    }
    if (phone) {
      const m = body?.person?.mobile;
      const number = str(m?.mobile_international) ?? str(m?.mobile);
      // Without a reveal Prospeo sends a masked number like +1 415-5**-****: useless as a value.
      if (!number || m?.revealed === false || number.includes("*")) return MISS;
      return { fields: { phone: number, phone_type: "Mobile" }, credits: 10 };
    }
    const e = body?.person?.email;
    const email = str(e?.email);
    if (!email || email.includes("*") || e?.revealed === false) return MISS;
    const verified = str(e?.status)?.toUpperCase() === "VERIFIED";
    return { fields: { email, email_status: verified ? "valid" : (str(e?.status)?.toLowerCase() ?? "unverified") }, confidence: verified ? 90 : 50, credits: 1 };
  },
};

// ---------------------------------------------------------------- Findymail

interface FindymailContact {
  contact?: { email?: string | null } | null;
}
interface FindymailPhone {
  phone?: string | null;
  line_type?: string | null;
}
interface FindymailVerify {
  verified?: boolean | null;
}

export const findymail: Provider = {
  id: "findymail",
  name: "Findymail",
  description: "Verified work emails, US phone numbers from LinkedIn, and email verification.",
  keyEnv: "FINDYMAIL_API_KEY",
  signupUrl: "https://www.findymail.com/",
  recipes: ["work_email", "phone_number", "verify_email"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "findymail");
    const post = <T>(path: string, payload: unknown) =>
      getJson<T>(ctx, `https://app.findymail.com/api/${path}`, {
        method: "POST",
        headers: { Authorization: `Bearer ${key}`, "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
    if (recipe === "phone_number") {
      const { body } = await post<FindymailPhone>("search/phone", { linkedin_url: input.linkedin_url });
      const phone = str(body?.phone);
      if (!phone) return MISS; // only US numbers are returned; nothing found is free
      return { fields: { phone, phone_type: str(body?.line_type) }, credits: 10 };
    }
    if (recipe === "verify_email") {
      const { body } = await post<FindymailVerify>("verify", { email: input.email });
      if (typeof body?.verified !== "boolean") return { fields: {}, credits: 1 };
      return { fields: { status: body.verified ? "valid" : "invalid" }, confidence: 90, credits: 1 };
    }
    const { body } = await post<FindymailContact>("search/name", { name: `${input.first_name} ${input.last_name}`, domain: input.domain });
    const email = str(body?.contact?.email);
    if (!email) return MISS;
    // Findymail only returns emails it has verified.
    return { fields: { email, email_status: "valid" }, confidence: 85, credits: 1 };
  },
};
