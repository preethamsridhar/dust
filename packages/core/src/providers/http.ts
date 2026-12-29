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
  ctx: Pick<ProviderContext, "fetch" | "signal" | "timeoutMs">,
  url: string,
  init: RequestInit = {},
  /** Error statuses the provider uses for answers (404 "no match" by default); returned, not thrown. */
  accept: number[] = [404],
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
  // A provider that explains its own errors in the body takes those statuses over by accepting them.
  if (accept.includes(res.status)) return { status: res.status, body };
  if (res.status === 401 || res.status === 403) throw new ProviderError("API key rejected", res.status);
  if (res.status === 402) throw new ProviderError("out of credits", res.status);
  if (res.status === 429) throw new ProviderError("rate limited", res.status, true, parseRetryAfter(res.headers.get("retry-after")));
  if (res.status >= 500) throw new ProviderError(`server error ${res.status}`, res.status, true);
  if (res.status >= 400 && !accept.includes(res.status)) {
    throw new ProviderError(`HTTP ${res.status}: ${text.slice(0, 200)}`, res.status);
  }
  return { status: res.status, body };
}

/** Retry-After as seconds or an HTTP date, in ms. */
export function parseRetryAfter(value: string | null, now = Date.now()): number | undefined {
  if (!value) return undefined;
  const secs = Number(value);
  if (Number.isFinite(secs)) return Math.max(0, secs * 1000);
  const at = Date.parse(value);
  return Number.isNaN(at) ? undefined : Math.max(0, at - now);
}

/** Wait `ms`, or less if the run is cancelled. Tests pass their own `ctx.sleep`. */
export function pause(ctx: Pick<ProviderContext, "sleep" | "signal">, ms: number): Promise<void> {
  if (ctx.sleep) return ctx.sleep(ms);
  return new Promise((resolve) => {
    if (ctx.signal?.aborted) return resolve();
    const timer = setTimeout(done, ms);
    ctx.signal?.addEventListener("abort", done, { once: true });
    function done() {
      clearTimeout(timer);
      ctx.signal?.removeEventListener("abort", done);
      resolve();
    }
  });
}

export function requireKey(ctx: ProviderContext, id: string): string {
  const key = ctx.keys[id];
  if (!key) throw new ProviderError("no API key configured");
  return key;
}
