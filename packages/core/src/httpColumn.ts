// The HTTP request column: one call to any API per row, with {{Column}} values
// in the URL, headers and body, and a path to pick a field out of the answer.
// Secrets come from the server ({{secret:NAME}} -> DUST_SECRET_NAME) so they
// never sit in the table or reach the browser.

import type { RefreshEvery, SignalRule } from "./refresh.ts";
import type { RunCondition } from "./types.ts";
import { parseRetryAfter } from "./providers/http.ts";
import { isSafeHost, readTextLimited } from "./providers/net.ts";
import { ProviderError, type ProviderContext } from "./providers/types.ts";

export const HTTP_METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE"] as const;
export type HttpMethod = (typeof HTTP_METHODS)[number];

export interface HttpConfig {
  method: HttpMethod;
  /** Absolute http(s) URL; may contain {{Column}} and {{secret:NAME}}. */
  url: string;
  headers: { name: string; value: string }[];
  /** Request body for POST/PUT/PATCH. JSON bodies get values JSON-escaped. */
  body?: string;
  /** Path into a JSON response, e.g. "data.company.name" or "items[0].id". Empty: the whole response. */
  extract?: string;
  autoRun?: boolean;
  /** Run again on every filled row on this schedule. */
  refresh?: RefreshEvery;
  /** Record changes from scheduled re-runs that match this rule. */
  signal?: SignalRule;
  /** Most provider credits the column may spend across all its runs. */
  budget?: number;
  /** Runs only on rows that match. */
  when?: RunCondition;
}

export interface HttpRunContext extends Pick<ProviderContext, "resolveHost"> {
  fetch: typeof fetch;
  signal?: AbortSignal;
  timeoutMs?: number;
  /** Looks up DUST_SECRET_<name>. */
  secret?: (name: string) => string | undefined;
  retries?: number;
  retryBaseMs?: number;
}

export interface HttpRunResult {
  value: string | null;
  status?: number;
  /** The URL that was called, with secrets masked. */
  url: string;
  /** Column names the request needs but the row doesn't have. Nothing was called. */
  missing?: string[];
  /** The start of the response, to help pick an extract path. */
  raw?: string;
}

const PLACEHOLDER = /\{\{\s*([^{}]+?)\s*\}\}/g;
const SECRET = /^secret:([A-Za-z0-9_]+)$/;
const MAX_REDIRECTS = 4;
const MAX_RESPONSE_BYTES = 1_000_000;
const MAX_VALUE_CHARS = 10_000;
const MASK = "•••";

/** Column names (as written) and secret names a config refers to. */
export function httpRefs(cfg: Pick<HttpConfig, "url" | "headers" | "body">): { columns: string[]; secrets: string[] } {
  const columns = new Set<string>();
  const secrets = new Set<string>();
  const texts = [cfg.url, cfg.body ?? "", ...cfg.headers.flatMap((h) => [h.name, h.value])];
  for (const t of texts) {
    for (const m of t.matchAll(PLACEHOLDER)) {
      const s = SECRET.exec(m[1]!);
      if (s) secrets.add(s[1]!);
      else columns.add(m[1]!);
    }
  }
  return { columns: [...columns], secrets: [...secrets] };
}

/** Reads "a.b[0].c", "$.a.b" or "items.0.id" out of parsed JSON. */
export function extractPath(data: unknown, path: string): unknown {
  const parts = path
    .trim()
    .replace(/^\$\.?/, "")
    .replace(/\[(\d+)\]/g, ".$1")
    .split(".")
    .filter(Boolean);
  let cur: unknown = data;
  for (const p of parts) {
    if (cur === null || cur === undefined) return undefined;
    if (Array.isArray(cur)) cur = /^\d+$/.test(p) ? cur[Number(p)] : undefined;
    else if (typeof cur === "object") cur = (cur as Record<string, unknown>)[p];
    else return undefined;
  }
  return cur;
}

type Escape = (s: string) => string;

function render(template: string, values: Map<string, string>, secretOf: (name: string) => string, escape: Escape): string {
  return template.replace(PLACEHOLDER, (_, ref: string) => {
    const s = SECRET.exec(ref);
    return escape(s ? secretOf(s[1]!) : (values.get(ref.toLowerCase()) ?? ""));
  });
}

const sleep = (ms: number, signal?: AbortSignal) =>
  new Promise<void>((resolve) => {
    const t = setTimeout(resolve, ms);
    signal?.addEventListener("abort", () => (clearTimeout(t), resolve()), { once: true });
  });

/**
 * Makes the request for one row. Throws ProviderError for anything the user
 * should see as an error (blocked address, HTTP error, unset secret).
 */
export async function runHttpRequest(cfg: HttpConfig, rowValues: Record<string, string>, ctx: HttpRunContext): Promise<HttpRunResult> {
  const values = new Map(Object.entries(rowValues).map(([k, v]) => [k.toLowerCase(), v]));
  const refs = httpRefs(cfg);
  const maskedUrl = () => render(cfg.url, values, () => MASK, encodeURIComponent);

  const missing = refs.columns.filter((name) => !(values.get(name.toLowerCase()) ?? "").trim());
  if (missing.length) return { value: null, url: maskedUrl(), missing };

  const secretOf = (name: string) => {
    const v = ctx.secret?.(name);
    if (!v) throw new ProviderError(`secret DUST_SECRET_${name} is not set on the server`);
    return v;
  };
  for (const s of refs.secrets) secretOf(s);

  const url = render(cfg.url, values, secretOf, encodeURIComponent);
  const headers = new Headers();
  for (const h of cfg.headers) {
    const name = h.name.trim();
    if (!name) continue;
    // Line breaks would split the header (header injection): flatten them, wherever they came from.
    const clean = (v: string) => v.replace(/[\r\n]/g, " ");
    headers.set(clean(name), clean(render(h.value, values, secretOf, clean)));
  }
  let body: string | undefined;
  if (cfg.body && cfg.method !== "GET" && cfg.method !== "DELETE") {
    const isJson = /^\s*[[{]/.test(cfg.body);
    body = render(cfg.body, values, secretOf, isJson ? (s) => JSON.stringify(s).slice(1, -1) : (s) => s);
    if (isJson && !headers.has("content-type")) headers.set("content-type", "application/json");
  }
  if (!headers.has("user-agent")) headers.set("user-agent", "dust-enrichment/0.1 (+https://github.com/preethamsridhar/dust)");
  if (!headers.has("accept")) headers.set("accept", "application/json, text/plain;q=0.9, */*;q=0.5");

  const attempts = (ctx.retries ?? 2) + 1;
  for (let i = 0; ; i++) {
    try {
      return { ...(await once(url, cfg.method, headers, body, cfg.extract, ctx)), url: maskedUrl() };
    } catch (err) {
      const retry = err instanceof ProviderError && err.retryable && i + 1 < attempts && !ctx.signal?.aborted;
      if (!retry) throw err;
      const wait = Math.min(err.retryAfterMs ?? (ctx.retryBaseMs ?? 500) * 2 ** i, 15_000);
      await sleep(wait, ctx.signal);
      if (ctx.signal?.aborted) throw err;
    }
  }
}

async function once(
  startUrl: string,
  method: HttpMethod,
  headers: Headers,
  body: string | undefined,
  extract: string | undefined,
  ctx: HttpRunContext,
): Promise<Omit<HttpRunResult, "url">> {
  const timeout = AbortSignal.timeout(ctx.timeoutMs ?? 15_000);
  const signal = ctx.signal ? AbortSignal.any([ctx.signal, timeout]) : timeout;

  let url: URL;
  try {
    url = new URL(startUrl);
  } catch {
    throw new ProviderError("the URL isn't valid once the row's values are filled in");
  }
  let m: string = method;
  let b = body;
  let res: Response | undefined;
  // Redirects are followed by hand so every hop is checked against private networks.
  for (let hop = 0; hop <= MAX_REDIRECTS; hop++) {
    if (url.protocol !== "https:" && url.protocol !== "http:") throw new ProviderError("only http and https URLs can be called");
    if (!(await isSafeHost(ctx, url.hostname))) throw new ProviderError("refusing to call a private or local address");
    try {
      res = await ctx.fetch(url.toString(), { method: m, headers, body: b, signal, redirect: "manual" });
    } catch (err) {
      if (ctx.signal?.aborted) throw new ProviderError("stopped");
      const why = timeout.aborted ? "timed out" : err instanceof Error ? err.message : String(err);
      throw new ProviderError(`couldn't reach ${url.hostname}: ${why}`, undefined, true);
    }
    const location = res.status >= 300 && res.status < 400 ? res.headers.get("location") : null;
    if (!location) break;
    await res.body?.cancel().catch(() => undefined);
    if (hop === MAX_REDIRECTS) throw new ProviderError("too many redirects");
    if (res.status !== 307 && res.status !== 308) {
      m = "GET";
      b = undefined;
    }
    url = new URL(location, url);
  }
  if (!res) throw new ProviderError("no response");

  const text = await readTextLimited(res, MAX_RESPONSE_BYTES);
  if (!res.ok) {
    const snippet = text.replace(/\s+/g, " ").trim().slice(0, 200);
    const retryable = res.status === 429 || res.status >= 500;
    throw new ProviderError(`HTTP ${res.status}${snippet ? `: ${snippet}` : ""}`, res.status, retryable, parseRetryAfter(res.headers.get("retry-after")));
  }

  let parsed: unknown;
  let isJson = false;
  if ((res.headers.get("content-type") ?? "").includes("json") || /^\s*[[{]/.test(text)) {
    try {
      parsed = JSON.parse(text);
      isJson = true;
    } catch {
      isJson = false;
    }
  }

  let out: unknown;
  if (extract?.trim()) {
    if (!isJson) throw new ProviderError("the response isn't JSON, so the extract path can't be applied");
    out = extractPath(parsed, extract);
  } else {
    out = isJson ? parsed : text.trim();
  }
  let value: string | null;
  if (out === undefined || out === null || out === "") value = null;
  else if (typeof out === "object") value = JSON.stringify(out);
  else value = String(out);
  if (value && value.length > MAX_VALUE_CHARS) value = value.slice(0, MAX_VALUE_CHARS);
  return { value, status: res.status, raw: text.slice(0, 2000) };
}
