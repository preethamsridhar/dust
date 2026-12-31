// LeadMagic: work emails, mobile numbers from LinkedIn, and email validation. Docs: leadmagic.io/docs.
// POST JSON to api.leadmagic.io with X-API-Key. A finder miss costs nothing, and so does an "unknown"
// validation (what catch-all domains get), so both are no answer and the waterfall moves on.

import { getJson, requireKey } from "./http.ts";
import type { Provider, ProviderResult } from "./types.ts";

const BASE = "https://api.leadmagic.io/v1/people/";
const MISS: ProviderResult = { fields: {}, credits: 0 };

interface LeadMagicReply {
  email?: string | null;
  status?: string | null;
  email_status?: string | null;
  mobile_number?: string | null;
  phone_number?: string | null;
  credits_consumed?: number | null;
}

const str = (v: unknown) => (typeof v === "string" ? v.trim() : "");

export const leadmagic: Provider = {
  id: "leadmagic",
  name: "LeadMagic",
  description: "Verified work emails, mobile numbers from LinkedIn, and email validation; misses are free.",
  keyEnv: "LEADMAGIC_API_KEY",
  signupUrl: "https://app.leadmagic.io/settings/api",
  recipes: ["work_email", "phone_number", "verify_email"],
  async run(recipe, input, ctx): Promise<ProviderResult> {
    const key = requireKey(ctx, "leadmagic");
    const post = async (path: string, payload: unknown) => {
      const { body } = await getJson<LeadMagicReply>(
        ctx,
        BASE + path,
        { method: "POST", headers: { "X-API-Key": key, "Content-Type": "application/json" }, body: JSON.stringify(payload) },
        [],
      );
      return { body, credits: typeof body?.credits_consumed === "number" ? body.credits_consumed : 0 };
    };
    if (recipe === "phone_number") {
      const { body, credits } = await post("mobile-finder", { profile_url: input.linkedin_url ?? "" });
      const phone = str(body?.mobile_number) || str(body?.phone_number);
      // LeadMagic doesn't say what kind of line it is.
      return phone ? { fields: { phone }, credits } : MISS;
    }
    if (recipe === "verify_email") {
      const { body, credits } = await post("email-validation", { email: input.email ?? "" });
      const status = str(body?.email_status).toLowerCase();
      if (status !== "valid" && status !== "invalid") return MISS;
      return { fields: { status }, confidence: 90, credits };
    }
    const { body, credits } = await post("email-finder", { first_name: input.first_name ?? "", last_name: input.last_name ?? "", domain: input.domain ?? "" });
    const email = str(body?.email);
    if (!email) return MISS;
    const status = str(body?.status).toLowerCase();
    return { fields: { email, email_status: status || "unknown" }, confidence: status === "valid" ? 90 : 50, credits };
  },
};
