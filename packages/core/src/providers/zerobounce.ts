// ZeroBounce: email verification. Docs: zerobounce.net/docs (v2 validate, status codes, error codes).
// It never charges for an "unknown" result, so that is no answer and the waterfall moves on.

import { getJson, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderResult } from "./types.ts";

const URL_ = "https://api.zerobounce.net/v2/validate";

interface ZeroBounceReply {
  status?: string | null;
  sub_status?: string | null;
  error?: string | null;
}

/** ZeroBounce's statuses in the words the other verifiers use, with how sure each is. */
function statusOf(status: string, sub: string): { status: string; confidence: number } | null {
  switch (status) {
    case "valid":
      return { status: "valid", confidence: 95 };
    case "invalid":
      return { status: "invalid", confidence: 95 };
    case "catch-all":
      return { status: "accept_all", confidence: 45 };
    case "do_not_mail":
      return { status: sub === "disposable" ? "disposable" : "do_not_contact", confidence: 90 };
    case "spamtrap":
    case "abuse":
      return { status: "do_not_contact", confidence: 90 };
  }
  return null; // unknown: not charged, no answer
}

export const zerobounce: Provider = {
  id: "zerobounce",
  name: "ZeroBounce",
  description: "Email verification: valid, invalid, catch-all, disposable and do-not-mail. Unknown results are free.",
  keyEnv: "ZEROBOUNCE_API_KEY",
  signupUrl: "https://www.zerobounce.net/",
  recipes: ["verify_email"],
  async run(_recipe, input, ctx): Promise<ProviderResult> {
    const key = requireKey(ctx, "zerobounce");
    const q = new URLSearchParams({ api_key: key, email: input.email ?? "", ip_address: "" });
    const { body } = await getJson<ZeroBounceReply>(ctx, `${URL_}?${q}`);
    if (typeof body?.error === "string" && body.error.trim()) throw new ProviderError(`ZeroBounce: ${body.error.trim()}`);
    const s = statusOf((body?.status ?? "").toLowerCase(), (body?.sub_status ?? "").toLowerCase());
    if (!s) return { fields: {}, credits: 0 };
    return { fields: { status: s.status }, confidence: s.confidence, credits: 1 };
  },
};
