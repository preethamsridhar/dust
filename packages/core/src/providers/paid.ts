// Adapters for paid data providers. Each takes the user's own API key.
// Docs: hunter.io/api-documentation/v2, docs.apollo.io (People Enrichment),
// docs.peopledatalabs.com (Person and Company Enrichment).

import { getJson, requireKey } from "./http.ts";
import type { Provider, ProviderResult } from "./types.ts";

const str = (v: unknown): string | null => (typeof v === "string" && v.trim() ? v.trim() : null);

/** Providers often return LinkedIn URLs without a scheme. */
export function normalizeUrl(v: unknown): string | null {
  const s = str(v);
  if (!s) return null;
  return /^https?:\/\//i.test(s) ? s : `https://${s}`;
}

const MISS: ProviderResult = { fields: {}, credits: 0 };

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
    organization?: { name?: string | null } | null;
  } | null;
}

const APOLLO_CONFIDENCE: Record<string, number> = { verified: 90, likely_to_engage: 70, guessed: 40 };

export const apollo: Provider = {
  id: "apollo",
  name: "Apollo",
  description: "People match: email, title, LinkedIn.",
  keyEnv: "APOLLO_API_KEY",
  signupUrl: "https://www.apollo.io/",
  recipes: ["work_email", "person_profile"],
  async run(_recipe, input, ctx) {
    const key = requireKey(ctx, "apollo");
    const q = new URLSearchParams({ first_name: input.first_name!, last_name: input.last_name!, domain: input.domain! });
    if (input.linkedin_url) q.set("linkedin_url", input.linkedin_url);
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
  recipes: ["work_email", "person_profile", "company_profile"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "pdl");
    const headers = { "X-Api-Key": key };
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
