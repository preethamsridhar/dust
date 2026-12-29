// Dropcontact: GDPR-native enrichment, strongest on European (especially French) contacts.
// Docs: developer.dropcontact.com (Enrich a batch of records, Fetch enrichment results,
// Enriched record, Credits, Errors). The API is asynchronous: POST returns a
// request_id, then GET is polled until `success` is true.

import { getJson, pause, requireKey } from "./http.ts";
import { normalizeUrl } from "./paid.ts";
import type { RecipeId } from "../types.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./types.ts";

const BASE = "https://api.dropcontact.com/v1/enrich/all";

/** Waits before each poll: quick at first (most answers take a few seconds), then every 10 s. About 2 minutes in all. */
export const DROPCONTACT_WAITS = [3_000, 5_000, ...Array<number>(11).fill(10_000)];

interface Reply {
  success?: boolean;
  error?: boolean;
  reason?: string;
  detail?: unknown;
  request_id?: string;
  data?: DropRecord[];
}

interface DropRecord {
  email?: { email?: string | null; qualification?: string | null }[] | null;
  mobile_phone?: string | null;
  job?: string | null;
  linkedin?: string | null;
  company?: string | null;
}

const str = (v: unknown): string | null => (typeof v === "string" && v.trim() ? v.trim() : null);
const MISS: ProviderResult = { fields: {}, credits: 0 };

/** "nominative@pro" → ["nominative", "pro"], lower-cased. Labels are English because we ask for language "en". */
function qualification(q: string | null | undefined): [string, string] {
  const s = (q ?? "").toLowerCase();
  const at = s.indexOf("@");
  return at < 0 ? [s, ""] : [s.slice(0, at), s.slice(at + 1)];
}

/** Our status words, shared with Hunter's: valid, accept_all, webmail, disposable, invalid, do_not_contact, unknown. */
function statusOf(q: string | null | undefined): { status: string; confidence: number } {
  const [local, domain] = qualification(q);
  if (local === "invalid" || domain.startsWith("invalid")) return { status: "invalid", confidence: 90 };
  if (domain === "disposable") return { status: "disposable", confidence: 90 };
  if (local === "do_not_contact") return { status: "do_not_contact", confidence: 90 };
  if (local === "catch-all") return { status: "accept_all", confidence: 45 };
  if (local === "non_validated") return { status: "unknown", confidence: 30 };
  if (domain === "perso") return { status: "webmail", confidence: 80 };
  if (local === "nominative" || local === "generic") return { status: "valid", confidence: 90 };
  return { status: "unknown", confidence: 30 };
}

/** The person's own work address: named or catch-all, at a business domain. */
function workEmail(rec: DropRecord | undefined) {
  for (const e of rec?.email ?? []) {
    const email = str(e?.email);
    const [local, domain] = qualification(e?.qualification);
    if (!email || domain !== "pro") continue;
    if (local === "nominative") return { email, status: "valid", confidence: 90, paid: true };
    if (local === "catch-all") return { email, status: "accept_all", confidence: 45, paid: false };
  }
  return null;
}

function failure(status: number, body: Reply | null): ProviderError {
  const msg = str(body?.reason) ?? (typeof body?.detail === "string" ? body.detail : null) ?? `HTTP ${status}`;
  if (status === 401 || /invalid-api-key|no-credentials|unknown account/i.test(msg)) return new ProviderError("API key rejected", status);
  if (/credits? left|credits/i.test(msg)) return new ProviderError("out of credits", status);
  if (/enable your api access/i.test(msg)) return new ProviderError("API access isn't enabled on this account: ask Dropcontact support", status);
  return new ProviderError(`Dropcontact: ${msg.slice(0, 200)}`, status);
}

async function enrich(ctx: ProviderContext, key: string, record: Record<string, string>): Promise<DropRecord | undefined> {
  const headers = { "X-Access-Token": key, "Content-Type": "application/json" };
  const sent = await getJson<Reply>(
    ctx,
    BASE,
    { method: "POST", headers, body: JSON.stringify({ data: [record], language: "en" }) },
    [400, 401, 403, 422],
  );
  const requestId = str(sent.body?.request_id);
  if (sent.status >= 400 || sent.body?.error || !requestId) throw failure(sent.status, sent.body);

  for (const ms of DROPCONTACT_WAITS) {
    await pause(ctx, ms);
    if (ctx.signal?.aborted) throw new ProviderError("cancelled");
    let got: Awaited<ReturnType<typeof getJson<Reply>>>;
    try {
      got = await getJson<Reply>(ctx, `${BASE}/${encodeURIComponent(requestId)}`, { headers: { "X-Access-Token": key } }, [400, 401, 403]);
    } catch (err) {
      // A blip while polling: poll again rather than let the waterfall resubmit (and pay twice).
      if (err instanceof ProviderError && err.retryable && !ctx.signal?.aborted) continue;
      throw err;
    }
    if (got.status >= 400 || got.body?.error) throw failure(got.status, got.body);
    // 200 with success: false means "not ready yet".
    if (got.body?.success) return got.body.data?.[0];
  }
  // Not retried: a second submit could be charged again.
  throw new ProviderError("Dropcontact is still working on it after 2 minutes; run the cell again later", undefined, false);
}

export const dropcontact: Provider = {
  id: "dropcontact",
  name: "Dropcontact",
  description: "Work emails, job titles and mobile numbers; strongest in Europe. You only pay when it finds an email.",
  keyEnv: "DROPCONTACT_API_KEY",
  signupUrl: "https://www.dropcontact.com/",
  recipes: ["work_email", "person_profile", "verify_email", "phone_number"],
  async run(recipe: RecipeId, input, ctx) {
    const key = requireKey(ctx, "dropcontact");
    if (recipe === "verify_email") {
      const rec = await enrich(ctx, key, { email: input.email! });
      const q = rec?.email?.find((e) => str(e?.email)?.toLowerCase() === input.email!.toLowerCase()) ?? rec?.email?.[0];
      // Checking an email costs a credit whatever the answer.
      if (!q) return { fields: {}, credits: 1 };
      const { status, confidence } = statusOf(q.qualification);
      return { fields: { status }, confidence, credits: 1 };
    }

    if (recipe === "phone_number") {
      const rec = await enrich(ctx, key, { linkedin: input.linkedin_url! });
      // `phone` is the company switchboard; only `mobile_phone` is the person's.
      const phone = str(rec?.mobile_phone);
      const credits = workEmail(rec)?.paid ? 1 : 0;
      return phone ? { fields: { phone, phone_type: "Mobile" }, credits } : { fields: {}, credits };
    }

    const record: Record<string, string> = { first_name: input.first_name!, last_name: input.last_name!, website: input.domain! };
    if (recipe === "person_profile" && input.linkedin_url) record.linkedin = input.linkedin_url;
    const rec = await enrich(ctx, key, record);
    const found = workEmail(rec);
    // Pay on success: a credit is only kept when a verified (nominative) email comes back.
    const credits = found?.paid ? 1 : 0;

    if (recipe === "work_email") {
      if (!found) return MISS;
      return { fields: { email: found.email, email_status: found.status }, confidence: found.confidence, credits };
    }

    const fields = {
      title: str(rec?.job),
      linkedin_url: normalizeUrl(rec?.linkedin),
      email: found?.paid ? found.email : null,
      company_name: str(rec?.company),
    };
    if (!Object.values(fields).some(Boolean)) return { fields: {}, credits };
    return { fields, credits };
  },
};
