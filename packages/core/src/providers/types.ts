import type { RecipeId } from "../types.ts";

export type Fields = Record<string, string | null | undefined>;

export interface ProviderResult {
  /** Fields this provider found; empty or missing means not found. */
  fields: Fields;
  /** 0-100. Providers that don't score answers leave it undefined. */
  confidence?: number;
  /** Paid credits this call consumed (0 for free sources and most misses). */
  credits: number;
}

export interface MxRecord {
  exchange: string;
  priority: number;
}

export interface ProviderContext {
  fetch: typeof fetch;
  /** API keys by provider id. */
  keys: Record<string, string | undefined>;
  resolveMx: (domain: string) => Promise<MxRecord[]>;
  /** All IP addresses a host resolves to. Used to refuse private networks. */
  resolveHost?: (host: string) => Promise<string[]>;
  signal?: AbortSignal;
  timeoutMs?: number;
  /** Waits between polls of an asynchronous API. Defaults to a timer that stops early when `signal` aborts. */
  sleep?: (ms: number) => Promise<void>;
}

export interface Provider {
  id: string;
  name: string;
  description: string;
  /** Env var holding the key; undefined for free sources that need none. */
  keyEnv?: string;
  signupUrl?: string;
  recipes: RecipeId[];
  run(recipe: RecipeId, input: Record<string, string>, ctx: ProviderContext): Promise<ProviderResult>;
}

/** An error that is the provider's fault or ours, as opposed to "not found". */
export class ProviderError extends Error {
  constructor(
    message: string,
    readonly status?: number,
    readonly retryable = false,
    /** From a Retry-After header, when the provider sent one. */
    readonly retryAfterMs?: number,
  ) {
    super(message);
    this.name = "ProviderError";
  }
}
