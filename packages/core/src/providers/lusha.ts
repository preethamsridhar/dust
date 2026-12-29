// Lusha: phone numbers and emails with good European coverage.
// Docs: docs.lusha.com (Search & Enrich contacts, v3; Authentication; Error codes).
// The v2 Person API was retired on 2026-11-30, so this uses v3.

import { getJson, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderResult } from "./types.ts";

const URL_ = "https://api.lusha.com/v3/contacts/search-and-enrich";

interface LushaReply {
  results?: {
    phones?: { number?: string | null; type?: string | null; doNotCall?: boolean | null }[] | null;
    emails?: { email?: string | null; type?: string | null }[] | null;
    error?: { code?: string | null; message?: string | null } | null;
  }[];
  billing?: { creditsCharged?: number | null } | null;
}

const str = (v: unknown): string | null => (typeof v === "string" && v.trim() ? v.trim() : null);
const PHONE_RANK = ["mobile", "direct", "work", "unknown"];
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** Lusha reports what it charged; a phone is about 5 credits plus 1 for the match. */
const charged = (body: LushaReply | null, fallback: number) => {
  const c = body?.billing?.creditsCharged;
  return typeof c === "number" && Number.isFinite(c) ? c : fallback;
};

export const lusha: Provider = {
  id: "lusha",
  name: "Lusha",
  description: "Mobile and direct phone numbers and work emails, with good European coverage.",
  keyEnv: "LUSHA_API_KEY",
  signupUrl: "https://www.lusha.com/",
  recipes: ["phone_number", "work_email"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "lusha");
    const phone = recipe === "phone_number";
    const contact = phone
      ? { clientReferenceId: "1", linkedinUrl: input.linkedin_url! }
      : { clientReferenceId: "1", firstName: input.first_name!, lastName: input.last_name!, companyDomain: input.domain! };
    const { body } = await getJson<LushaReply>(ctx, URL_, {
      method: "POST",
      headers: { api_key: key, "Content-Type": "application/json" },
      body: JSON.stringify({ contacts: [contact], reveal: [phone ? "phones" : "emails"] }),
    });
    const result = body?.results?.[0];
    const code = str(result?.error?.code);
    // Not found and legal/compliance blocks are answers, and Lusha doesn't charge for them.
    if (code === "NOT_FOUND" || code === "COMPLIANCE_RESTRICTED") return { fields: {}, credits: charged(body, 0) };
    if (code) throw new ProviderError(`Lusha: ${code}`, undefined, code === "ENRICH_FAILED");

    if (phone) {
      const callable = (result?.phones ?? []).filter((p) => str(p?.number) && p?.doNotCall !== true);
      callable.sort((a, b) => rank(a.type) - rank(b.type));
      const best = callable[0];
      if (!best) return { fields: {}, credits: charged(body, 0) } satisfies ProviderResult;
      return { fields: { phone: str(best.number), phone_type: cap(str(best.type) ?? "unknown") }, credits: charged(body, 6) };
    }

    const emails = (result?.emails ?? []).filter((e) => str(e?.email));
    const work = emails.find((e) => e.type === "work") ?? emails.find((e) => e.type !== "private");
    if (!work) return { fields: {}, credits: charged(body, 0) };
    // Lusha doesn't say how its emails were checked, so they aren't marked valid.
    return { fields: { email: str(work.email), email_status: "unverified" }, credits: charged(body, 2) };
  },
};

function rank(type: string | null | undefined): number {
  const i = PHONE_RANK.indexOf((type ?? "unknown").toLowerCase());
  return i < 0 ? PHONE_RANK.length : i;
}
