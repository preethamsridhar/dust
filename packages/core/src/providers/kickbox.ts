// Kickbox: email verification. From its official client libraries (github.com/kickboxio): GET
// v2/verify with "Authorization: token <key>". Every answered check counts one credit; unknown is
// no answer and the waterfall moves on.

import { getJson, requireKey } from "./http.ts";
import type { Provider, ProviderResult } from "./types.ts";

const VERIFY = "https://api.kickbox.com/v2/verify";

interface KickboxReply {
  result?: string;
  reason?: string;
  sendex?: number;
  accept_all?: boolean;
  disposable?: boolean;
  success?: boolean;
}

/** Kickbox's answer in the words the other verifiers use, with how sure it is; null for unknown. */
function statusOf(b: KickboxReply): { status: string; confidence: number } | null {
  if (b.success === false) return null;
  switch ((b.result ?? "").toLowerCase()) {
    case "deliverable":
      // Sendex: Kickbox's quality score, 0 to 1.
      return { status: "valid", confidence: typeof b.sendex === "number" && b.sendex > 0 ? Math.round(b.sendex * 100) : 95 };
    case "undeliverable":
      return { status: "invalid", confidence: 95 };
    case "risky":
      if (b.disposable === true) return { status: "disposable", confidence: 90 };
      if (b.accept_all === true) return { status: "accept_all", confidence: 45 };
      return { status: "risky", confidence: 50 };
  }
  return null;
}

export const kickbox: Provider = {
  id: "kickbox",
  name: "Kickbox",
  description: "Email verification: deliverable, undeliverable, accept-all and disposable, with Kickbox's Sendex quality score. Unknown results are left for the next verifier.",
  keyEnv: "KICKBOX_API_KEY",
  signupUrl: "https://app.kickbox.com/",
  recipes: ["verify_email"],
  async run(_recipe, input, ctx): Promise<ProviderResult> {
    const key = requireKey(ctx, "kickbox");
    // timeout: how long Kickbox keeps trying, in milliseconds (6000 by default).
    const q = new URLSearchParams({ email: input.email ?? "", timeout: "10000" });
    const { body } = await getJson<KickboxReply>(ctx, `${VERIFY}?${q}`, { headers: { authorization: `token ${key}` } }, []);
    const s = body ? statusOf(body) : null;
    if (!s) return { fields: {}, credits: 0 };
    return { fields: { status: s.status }, confidence: s.confidence, credits: 1 };
  },
};
