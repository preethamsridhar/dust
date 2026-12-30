// The waterfall: try providers in order and stop at the first one that
// returns the wanted field with enough confidence. Cheap and free sources
// go first, so paid credits are only spent on rows they couldn't answer.

import { PROVIDERS } from "./providers/index.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./providers/types.ts";
import { RECIPES } from "./recipes.ts";
import type { Attempt, RecipeId } from "./types.ts";

export interface ResultCache {
  get(key: string): Promise<ProviderResult | undefined> | ProviderResult | undefined;
  set(key: string, value: ProviderResult): Promise<void> | void;
}

/** Runs one provider call; lets the caller cap concurrency per provider. */
export type Limiter = <T>(providerId: string, fn: () => Promise<T>) => Promise<T>;

export interface WaterfallOptions {
  recipe: RecipeId;
  output: string;
  input: Record<string, string>;
  providers: string[];
  minConfidence?: number;
  ctx: ProviderContext;
  registry?: Record<string, Provider>;
  cache?: ResultCache;
  limiter?: Limiter;
  now?: () => number;
  /** Extra attempts for rate limits, timeouts and 5xx. Default 2. */
  retries?: number;
  /** Base backoff in ms, doubled per retry. Default 500. */
  backoffMs?: number;
  sleep?: (ms: number) => Promise<void>;
}

const MAX_RETRY_WAIT_MS = 15_000;

async function withRetries<T>(fn: () => Promise<T>, opts: WaterfallOptions): Promise<T> {
  const retries = opts.retries ?? 2;
  const base = opts.backoffMs ?? 500;
  const sleep = opts.sleep ?? ((ms: number) => new Promise<void>((r) => setTimeout(r, ms)));
  for (let attempt = 0; ; attempt++) {
    try {
      return await fn();
    } catch (err) {
      const retryable = err instanceof ProviderError && err.retryable;
      if (!retryable || attempt >= retries || opts.ctx.signal?.aborted) throw err;
      const wait = Math.min(err.retryAfterMs ?? base * 2 ** attempt, MAX_RETRY_WAIT_MS);
      await sleep(wait);
      if (opts.ctx.signal?.aborted) throw err;
    }
  }
}

export interface WaterfallResult {
  value: string | null;
  provider?: string;
  confidence?: number;
  /** True when no provider met minConfidence and the best weaker answer was used. */
  lowConfidence?: boolean;
  attempts: Attempt[];
  credits: number;
  /** Set when the row can't be enriched at all (missing inputs) or every provider failed. */
  error?: string;
}

export function cacheKey(providerId: string, recipe: RecipeId, input: Record<string, string>): string {
  const spec = RECIPES[recipe].inputs.map((i) => [i.name, (input[i.name] ?? "").trim().toLowerCase()]);
  return `${providerId}:${recipe}:${JSON.stringify(spec)}`;
}

export function missingInputs(recipe: RecipeId, input: Record<string, string>): string[] {
  return RECIPES[recipe].inputs.filter((i) => i.required && !(input[i.name] ?? "").trim()).map((i) => i.label);
}

export async function runWaterfall(opts: WaterfallOptions): Promise<WaterfallResult> {
  const registry = opts.registry ?? PROVIDERS;
  const now = opts.now ?? (() => performance.now());
  const limiter: Limiter = opts.limiter ?? ((_id, fn) => fn());
  const min = opts.minConfidence ?? RECIPES[opts.recipe].minConfidence;
  const input = Object.fromEntries(Object.entries(opts.input).map(([k, v]) => [k, v.trim()]));

  const missing = missingInputs(opts.recipe, input);
  if (missing.length) return { value: null, attempts: [], credits: 0, error: `missing input: ${missing.join(", ")}` };

  const attempts: Attempt[] = [];
  let credits = 0;
  let fallback: { value: string; provider: string; confidence?: number } | undefined;

  for (const id of opts.providers) {
    if (opts.ctx.signal?.aborted) break;
    const provider = registry[id];
    if (!provider || !provider.recipes.includes(opts.recipe)) {
      attempts.push({ provider: id, outcome: "skipped", ms: 0, credits: 0, note: "doesn't support this enrichment" });
      continue;
    }
    if (provider.keyEnv && !opts.ctx.keys[id]) {
      attempts.push({ provider: id, outcome: "skipped", ms: 0, credits: 0, note: "no API key" });
      continue;
    }

    const key = cacheKey(id, opts.recipe, input);
    const started = now();
    let result = await opts.cache?.get(key);
    const cached = result !== undefined;
    if (!result) {
      try {
        result = await withRetries(() => limiter(id, () => provider.run(opts.recipe, input, opts.ctx)), opts);
      } catch (err) {
        const note = err instanceof ProviderError || err instanceof Error ? err.message : String(err);
        attempts.push({ provider: id, outcome: "error", ms: Math.round(now() - started), credits: 0, note });
        continue;
      }
      await opts.cache?.set(key, result);
      credits += result.credits;
    }
    const ms = Math.round(now() - started);
    const spent = cached ? 0 : result.credits;
    const value = result.fields[opts.output];
    if (!value) {
      attempts.push({ provider: id, outcome: "miss", ms, cached, credits: spent });
      continue;
    }
    if (result.confidence !== undefined && result.confidence < min) {
      attempts.push({ provider: id, outcome: "low_confidence", ms, cached, credits: spent, confidence: result.confidence });
      if (!fallback || (result.confidence ?? 0) > (fallback.confidence ?? 0)) {
        fallback = { value, provider: id, confidence: result.confidence };
      }
      continue;
    }
    attempts.push({ provider: id, outcome: "hit", ms, cached, credits: spent, confidence: result.confidence });
    return { value, provider: id, confidence: result.confidence, attempts, credits };
  }

  if (fallback) return { ...fallback, lowConfidence: true, attempts, credits };
  const allFailed = attempts.length > 0 && attempts.every((a) => a.outcome === "error" || a.outcome === "skipped");
  const anyError = attempts.some((a) => a.outcome === "error");
  return {
    value: null,
    attempts,
    credits,
    error: allFailed ? (anyError ? failedBecause(attempts) : "no provider available: add an API key in Settings") : undefined,
  };
}

/** "every provider failed", with the reason when they all gave the same one (an input no provider accepts, say). */
function failedBecause(attempts: Attempt[]): string {
  const reasons = new Set(attempts.filter((a) => a.outcome === "error").map((a) => a.note ?? ""));
  const [only] = reasons;
  return reasons.size === 1 && only ? `every provider failed: ${only}` : "every provider failed";
}
