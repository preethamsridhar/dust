// NeverBounce: email verification. Docs: developers.neverbounce.com (single check, error handling).
// Errors come back as HTTP 200 with a status other than "success". Its docs don't say which results
// are charged, so Dust asks (credits_info) and reports what it says it used. Unknown is no answer.

import { getJson, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderResult } from "./types.ts";

const CHECK = "https://api.neverbounce.com/v4.2/single/check";

interface NeverBounceReply {
  status?: string;
  result?: string;
  message?: string;
  credits_info?: { paid_credits_used?: number };
}

const RESULTS: Record<string, { status: string; confidence: number }> = {
  valid: { status: "valid", confidence: 95 },
  invalid: { status: "invalid", confidence: 95 },
  catchall: { status: "accept_all", confidence: 45 },
  disposable: { status: "disposable", confidence: 90 },
};

export const neverbounce: Provider = {
  id: "neverbounce",
  name: "NeverBounce",
  description: "Email verification: valid, invalid, catch-all and disposable. Unknown results are left for the next verifier.",
  keyEnv: "NEVERBOUNCE_API_KEY",
  signupUrl: "https://app.neverbounce.com/apps",
  recipes: ["verify_email"],
  async run(_recipe, input, ctx): Promise<ProviderResult> {
    const key = requireKey(ctx, "neverbounce");
    // timeout: how long NeverBounce keeps trying the mail server, in seconds; slower is unknown.
    const q = new URLSearchParams({ key, email: input.email ?? "", credits_info: "1", timeout: "10" });
    const { body } = await getJson<NeverBounceReply>(ctx, `${CHECK}?${q}`);
    const msg = (body?.message ?? "").trim();
    switch (body?.status) {
      case "success":
        break;
      case "auth_failure":
        throw new ProviderError("API key rejected");
      case "throttle_triggered":
        throw new ProviderError("rate limited", undefined, true);
      case "temp_unavail":
        throw new ProviderError(`NeverBounce: ${msg || "temporarily unavailable"}`, undefined, true);
      default:
        throw new ProviderError(`NeverBounce: ${msg || body?.status || "unexpected answer"}`);
    }
    const credits = typeof body.credits_info?.paid_credits_used === "number" ? body.credits_info.paid_credits_used : 0;
    const r = RESULTS[(body.result ?? "").toLowerCase()];
    if (!r) return { fields: {}, credits };
    return { fields: { status: r.status }, confidence: r.confidence, credits };
  },
};
