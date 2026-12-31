// Enrow: verified work emails. Docs: docs.enrow.io (Find single, Get single result, Credits &
// billing, Rate limits, Error handling). The API is asynchronous: POST email/find/single returns
// an id, then GET email/find/single?id= answers 202 "ongoing" until it is done. A found email is
// verified and costs 1 credit; a search that finds nothing is usually free, and the result's
// credits_used says what was charged.

import { getJson, pause, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./types.ts";

const FIND = "https://api.enrow.io/email/find/single";

/** Waits before each poll: quick at first, then every 5 s. About 2 minutes in all. Enrow's docs give no typical duration, and its GET endpoints aren't rate limited. */
export const ENROW_WAITS = [2_000, 3_000, ...Array<number>(23).fill(5_000)];

interface Reply {
  id?: string;
  email?: string | null;
  qualification?: string;
  credits_used?: number;
  message?: string;
  reason?: string;
}

const str = (v: unknown): string => (typeof v === "string" ? v.trim() : "");

/** Enrow's refusals, in the messages every provider uses. */
function failure(status: number, body: Reply | null): ProviderError {
  const reason = str(body?.reason);
  let msg = str(body?.message) || reason;
  if (status === 401) return new ProviderError("API key rejected", status);
  if (["insufficient_credits", "insufficient_team_credits", "quota_exceeded"].includes(reason) || msg === "insufficient_credits") return new ProviderError("out of credits", status);
  if (reason === "subscription_paused") return new ProviderError("Enrow: your subscription is paused", status);
  if (reason === "transaction_failed") return new ProviderError("Enrow: the payment failed; trying again", status, true);
  if (status === 403) return new ProviderError("this API key can't use the Email Finder: change its access at app.enrow.io/api", status);
  if (!msg) msg = `HTTP ${status}`;
  return new ProviderError(`Enrow: ${msg.slice(0, 200)}`, status);
}

async function search(ctx: ProviderContext, key: string, fullname: string, domain: string): Promise<ProviderResult> {
  const headers = { "x-api-key": key };
  const sent = await getJson<Reply>(
    ctx,
    FIND,
    { method: "POST", headers: { ...headers, "Content-Type": "application/json" }, body: JSON.stringify({ fullname, company_domain: domain }) },
    [400, 401, 402, 403],
  );
  const id = str(sent.body?.id);
  if (sent.status >= 400 || !id) throw failure(sent.status, sent.body);

  for (const ms of ENROW_WAITS) {
    await pause(ctx, ms);
    if (ctx.signal?.aborted) throw new ProviderError("cancelled");
    let got: Awaited<ReturnType<typeof getJson<Reply>>>;
    try {
      got = await getJson<Reply>(ctx, `${FIND}?${new URLSearchParams({ id })}`, { headers }, [400, 401, 403]);
    } catch (err) {
      // A blip while polling: poll again rather than let the waterfall search again (and pay twice).
      if (err instanceof ProviderError && err.retryable && !ctx.signal?.aborted) continue;
      throw err;
    }
    if (got.status >= 400) throw failure(got.status, got.body);
    const q = str(got.body?.qualification).toLowerCase();
    if (got.status === 202 || q === "ongoing") continue;
    const credits = typeof got.body?.credits_used === "number" ? got.body.credits_used : 0;
    const email = str(got.body?.email);
    if (q !== "valid" || !email) return { fields: {}, credits };
    return { fields: { email, email_status: "valid" }, confidence: 90, credits };
  }
  // Not retried: a second search could be charged again.
  throw new ProviderError("Enrow is still working on it after 2 minutes; run the cell again later");
}

export const enrow: Provider = {
  id: "enrow",
  name: "Enrow",
  description: "Verified work emails from a name and a company domain. A search that finds nothing is usually free.",
  keyEnv: "ENROW_API_KEY",
  signupUrl: "https://app.enrow.io/",
  recipes: ["work_email"],
  async run(_recipe, input, ctx) {
    const first = str(input.first_name), last = str(input.last_name), domain = str(input.domain);
    if (!first || !last || !domain) return { fields: {}, credits: 0 };
    return search(ctx, requireKey(ctx, "enrow"), `${first} ${last}`, domain);
  },
};
