// Bouncer: email verification. Docs: docs.usebouncer.com (real-time verify, terminology, integration
// guidelines). Its docs don't say which results are charged, so every answered check counts one
// credit; unknown is no answer and the waterfall moves on.

import { getJson, requireKey } from "./http.ts";
import type { Provider, ProviderResult } from "./types.ts";

const VERIFY = "https://api.usebouncer.com/v1.1/email/verify";

interface BouncerReply {
  status?: string;
  reason?: string;
  score?: number;
  toxicity?: number;
  domain?: { acceptAll?: string; disposable?: string };
}

/** Bouncer's answer in the words the other verifiers use, with how sure it is; null for unknown. */
function statusOf(b: BouncerReply): { status: string; confidence: number } | null {
  // Bouncer's guidance: don't send to toxicity 4 or 5, however deliverable. An address that
  // doesn't exist stays invalid, the more useful answer.
  if (typeof b.toxicity === "number" && b.toxicity >= 4 && b.status?.toLowerCase() !== "undeliverable") return { status: "do_not_contact", confidence: 90 };
  const yes = (v?: string) => v?.toLowerCase() === "yes";
  switch ((b.status ?? "").toLowerCase()) {
    case "deliverable":
      return { status: "valid", confidence: typeof b.score === "number" && b.score > 0 ? b.score : 95 };
    case "undeliverable":
      return { status: "invalid", confidence: 95 };
    case "risky":
      if (yes(b.domain?.disposable)) return { status: "disposable", confidence: 90 };
      if (yes(b.domain?.acceptAll)) return { status: "accept_all", confidence: 45 };
      return { status: "risky", confidence: 50 };
  }
  return null;
}

export const bouncer: Provider = {
  id: "bouncer",
  name: "Bouncer",
  description: "Email verification: deliverable, undeliverable, catch-all, disposable and toxic. Unknown results are left for the next verifier.",
  keyEnv: "BOUNCER_API_KEY",
  signupUrl: "https://app.usebouncer.com/",
  recipes: ["verify_email"],
  async run(_recipe, input, ctx): Promise<ProviderResult> {
    const key = requireKey(ctx, "bouncer");
    // timeout: how long Bouncer keeps trying, in seconds (its default; 30 at most).
    const q = new URLSearchParams({ email: input.email ?? "", timeout: "10" });
    const { body } = await getJson<BouncerReply>(ctx, `${VERIFY}?${q}`, { headers: { "x-api-key": key } }, []);
    const s = body ? statusOf(body) : null;
    if (!s) return { fields: {}, credits: 0 };
    return { fields: { status: s.status }, confidence: s.confidence, credits: 1 };
  },
};
