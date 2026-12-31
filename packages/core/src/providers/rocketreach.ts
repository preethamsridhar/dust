// RocketReach: phone numbers from a LinkedIn profile. Docs: docs.rocketreach.co (People Lookup API,
// Check person lookup status, Responses and errors, Rate limits). A lookup may come back before it
// is complete; it is then polled through person/checkStatus?ids=. Its docs don't give the cost of a
// lookup, so Dust counts 1 credit for each person it returns a phone for.

import { getJson, pause, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./types.ts";

const API = "https://api.rocketreach.co/api/v2/person/";

/** Waits before each status check: quick at first, then every 5 s. About 2 minutes in all, well inside its per-minute lookup limits. */
export const ROCKETREACH_WAITS = [2_000, 3_000, ...Array<number>(23).fill(5_000)];

interface Phone {
  number?: string;
  e164?: string;
  type?: string;
  grade?: string;
  recommended?: boolean;
}
interface Profile {
  id?: number | string;
  status?: string;
  phones?: Phone[] | null;
  detail?: string;
  message?: string;
}

const str = (v: unknown): string => (typeof v === "string" ? v.trim() : "");
const MISS: ProviderResult = { fields: {}, credits: 0 };
const KIND: Record<string, number> = { mobile: 0, "direct dial": 1 };
const GRADE: Record<string, number> = { A: 90, "A-": 75, B: 55 };

function failure(status: number, body: Profile | null): ProviderError {
  const msg = str(body?.detail) || str(body?.message);
  if (status === 401) return new ProviderError("API key rejected", status);
  // Its docs give both 402 and 403 for running out of lookup credits.
  if (status === 402 || (status === 403 && /credit/i.test(msg))) return new ProviderError("out of credits", status);
  return new ProviderError(`RocketReach: ${(msg || `HTTP ${status}`).slice(0, 200)}`, status);
}

/** The person's best number: a mobile before a direct dial before anything else, then RocketReach's grade, then its own recommendation. */
function bestPhone(profile: Profile): ProviderResult {
  const rank = (p: Phone) => [-(KIND[str(p.type).toLowerCase()] ?? 2), GRADE[str(p.grade)] ?? 0, p.recommended ? 1 : 0];
  let best: Phone | undefined;
  for (const p of profile.phones ?? []) {
    if (!str(p?.e164) && !str(p?.number)) continue;
    if (!best) {
      best = p;
      continue;
    }
    const a = rank(p), b = rank(best);
    const i = a.findIndex((v, j) => v !== b[j]);
    if (i >= 0 && a[i]! > b[i]!) best = p;
  }
  if (!best) return MISS;
  const type = str(best.type) || "other";
  return {
    fields: { phone: str(best.e164) || str(best.number), phone_type: type[0]!.toUpperCase() + type.slice(1) },
    confidence: GRADE[str(best.grade)] ?? 50,
    credits: 1,
  };
}

async function lookup(ctx: ProviderContext, key: string, linkedinUrl: string): Promise<ProviderResult> {
  const headers = { "Api-Key": key };
  const r = await getJson<Profile>(ctx, `${API}lookup?${new URLSearchParams({ linkedin_url: linkedinUrl })}`, { headers }, [400, 401, 402, 403, 404]);
  if (r.status === 404) return MISS;
  if (r.status >= 400) throw failure(r.status, r.body);
  let profile: Profile = r.body ?? {};
  for (let i = 0; ; i++) {
    const status = str(profile.status).toLowerCase();
    if (status === "complete") return bestPhone(profile);
    if (status === "failed") return MISS;
    const id = typeof profile.id === "number" ? String(profile.id) : str(profile.id);
    // Not looked up again: a second lookup could be charged again.
    if (i >= ROCKETREACH_WAITS.length || !id) throw new ProviderError("RocketReach is still working on it after 2 minutes; run the cell again later");
    await pause(ctx, ROCKETREACH_WAITS[i]!);
    if (ctx.signal?.aborted) throw new ProviderError("cancelled");
    let got: Awaited<ReturnType<typeof getJson<Profile[]>>>;
    try {
      got = await getJson<Profile[]>(ctx, `${API}checkStatus?${new URLSearchParams({ ids: id })}`, { headers }, [400, 401, 402, 403]);
    } catch (err) {
      // A blip while polling: poll again rather than let the waterfall look up again.
      if (err instanceof ProviderError && err.retryable && !ctx.signal?.aborted) continue;
      throw err;
    }
    if (got.status >= 400) throw failure(got.status, got.body as Profile | null);
    if (Array.isArray(got.body) && got.body[0]) profile = got.body[0];
  }
}

export const rocketreach: Provider = {
  id: "rocketreach",
  name: "RocketReach",
  description: "Mobile and direct-dial numbers from a LinkedIn profile, graded by how likely they are to be right.",
  keyEnv: "ROCKETREACH_API_KEY",
  signupUrl: "https://rocketreach.co/api",
  recipes: ["phone_number"],
  async run(_recipe, input, ctx) {
    const li = str(input.linkedin_url);
    if (!li) return MISS;
    return lookup(ctx, requireKey(ctx, "rocketreach"), li);
  },
};
