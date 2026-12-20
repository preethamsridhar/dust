import { ProviderError, type ProviderContext } from "./types.ts";

export interface JsonResponse<T> {
  status: number;
  body: T | null;
}

/**
 * fetch + JSON with a timeout. 404 comes back as a normal response because
 * several providers use it for "no match". Auth, rate-limit and server errors
 * throw ProviderError so the waterfall records them as errors, not misses.
 */
export async function getJson<T>(
  ctx: ProviderContext,
  url: string,
  init: RequestInit = {},
): Promise<JsonResponse<T>> {
  const timeout = AbortSignal.timeout(ctx.timeoutMs ?? 15_000);
  const signal = ctx.signal ? AbortSignal.any([ctx.signal, timeout]) : timeout;
  let res: Response;
  try {
    res = await ctx.fetch(url, { ...init, signal });
  } catch (err) {
    const msg = err instanceof Error && err.name === "TimeoutError" ? "timed out" : String(err);
    throw new ProviderError(`request failed: ${msg}`, undefined, true);
  }
  const text = await res.text();
  let body: T | null = null;
  if (text) {
    try {
      body = JSON.parse(text) as T;
    } catch {
      body = null;
    }
  }
  if (res.status === 401 || res.status === 403) throw new ProviderError("API key rejected", res.status);
  if (res.status === 402) throw new ProviderError("out of credits", res.status);
  if (res.status === 429) throw new ProviderError("rate limited", res.status, true);
  if (res.status >= 500) throw new ProviderError(`server error ${res.status}`, res.status, true);
  if (res.status >= 400 && res.status !== 404) {
    throw new ProviderError(`HTTP ${res.status}: ${text.slice(0, 200)}`, res.status);
  }
  return { status: res.status, body };
}

export function requireKey(ctx: ProviderContext, id: string): string {
  const key = ctx.keys[id];
  if (!key) throw new ProviderError("no API key configured");
  return key;
}
