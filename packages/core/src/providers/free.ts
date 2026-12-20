// Free sources: no API key, no credits. They run first in the default
// waterfalls so paid providers only see the rows these can't answer.

import { extractDomain } from "../template.ts";
import { isPrivateIp, readTextLimited } from "./net.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./types.ts";

const MISS: ProviderResult = { fields: {}, credits: 0 };
const MAX_REDIRECTS = 4;
const MAX_HTML_BYTES = 1_000_000;

/** A host is safe to fetch if it's a public name and every address it resolves to is public. */
async function isSafeHost(ctx: ProviderContext, host: string): Promise<boolean> {
  const h = host.replace(/^\[|\]$/g, "").toLowerCase();
  if (/^[\d.]+$/.test(h) || h.includes(":")) return !isPrivateIp(h);
  if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(h) || /(^|\.)(localhost|local|internal|lan|home|arpa)$/.test(h)) return false;
  if (!ctx.resolveHost) return true;
  try {
    const ips = await ctx.resolveHost(h);
    return ips.length > 0 && ips.every((ip) => !isPrivateIp(ip));
  } catch {
    return false;
  }
}

/** Rejects IP literals and local names so the server can't be pointed at its own network. */
export function isPublicDomain(domain: string): boolean {
  if (!domain || domain !== extractDomain(domain)) return false;
  if (/^\d+(\.\d+){3}$/.test(domain)) return false;
  return !/(^|\.)(localhost|local|internal|lan|home|arpa)$/.test(domain);
}

async function hasMx(ctx: ProviderContext, domain: string): Promise<boolean> {
  try {
    const records = await ctx.resolveMx(domain);
    return records.some((r) => r.exchange && r.exchange !== ".");
  } catch {
    return false;
  }
}

// ---------------------------------------------------------------- website

const decode = (s: string) =>
  s
    .replace(/&amp;/g, "&")
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&nbsp;/g, " ")
    .replace(/\s+/g, " ")
    .trim();

function meta(html: string, key: string): string | null {
  const patterns = [
    new RegExp(`<meta[^>]+(?:name|property)=["']${key}["'][^>]*content=["']([^"']*)["']`, "i"),
    new RegExp(`<meta[^>]+content=["']([^"']*)["'][^>]*(?:name|property)=["']${key}["']`, "i"),
  ];
  for (const p of patterns) {
    const m = html.match(p);
    if (m?.[1]) return decode(m[1]) || null;
  }
  return null;
}

const IGNORED_EMAIL = /\.(png|jpe?g|gif|svg|webp)$|@(example|sentry|wixpress|domain)\./i;

/** Pulls company details out of a homepage's HTML. Exported for tests. */
export function parseHomepage(html: string, domain: string): Record<string, string | null> {
  const title = html.match(/<title[^>]*>([\s\S]*?)<\/title>/i)?.[1];
  const siteName = meta(html, "og:site_name");
  // "Acme | Build better rockets" -> "Acme"
  const titleName = title ? decode(title).split(/\s[|\-–—:·]\s/)[0]!.trim() : null;
  const description = meta(html, "description") ?? meta(html, "og:description");

  const links = [...html.matchAll(/href=["']([^"']+)["']/gi)].map((m) => decode(m[1]!));
  const linkedin = links.find((h) => /linkedin\.com\/(company|school)\//i.test(h)) ?? null;
  const twitter =
    links.find((h) => /^https?:\/\/(www\.)?(twitter|x)\.com\/(?!share|intent|home)[A-Za-z0-9_]+\/?$/i.test(h)) ?? null;

  const emails = new Set<string>();
  for (const h of links) if (h.toLowerCase().startsWith("mailto:")) emails.add(h.slice(7).split("?")[0]!.toLowerCase());
  for (const m of html.matchAll(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g)) emails.add(m[0].toLowerCase());
  const candidates = [...emails].filter((e) => !IGNORED_EMAIL.test(e));
  // Prefer an address on the company's own domain.
  const contact = candidates.find((e) => e.endsWith("@" + domain)) ?? candidates[0] ?? null;

  return {
    name: siteName ?? titleName ?? null,
    description,
    linkedin_url: linkedin,
    twitter_url: twitter,
    contact_email: contact,
  };
}

export const website: Provider = {
  id: "website",
  name: "Company website",
  description: "Reads the company homepage: name, description, socials, contact email. Free.",
  recipes: ["company_profile"],
  async run(_recipe, input, ctx) {
    const domain = extractDomain(input.domain ?? "");
    if (!isPublicDomain(domain)) throw new ProviderError("not a public domain");
    const timeout = AbortSignal.timeout(ctx.timeoutMs ?? 10_000);
    const signal = ctx.signal ? AbortSignal.any([ctx.signal, timeout]) : timeout;

    // Follow redirects by hand so every hop is checked against private networks.
    let url = new URL(`https://${domain}`);
    let res: Response | undefined;
    for (let hop = 0; hop <= MAX_REDIRECTS; hop++) {
      if (url.protocol !== "https:" && url.protocol !== "http:") return MISS;
      if (!(await isSafeHost(ctx, url.hostname))) throw new ProviderError("site resolves to a private address");
      try {
        res = await ctx.fetch(url.toString(), {
          signal,
          redirect: "manual",
          headers: { "User-Agent": "Mozilla/5.0 (compatible; dust-enrichment/0.1)", Accept: "text/html" },
        });
      } catch {
        return MISS; // unreachable site: a miss, not a provider failure
      }
      const location = res.status >= 300 && res.status < 400 ? res.headers.get("location") : null;
      if (!location) break;
      await res.body?.cancel().catch(() => undefined);
      url = new URL(location, url);
      res = undefined;
    }
    if (!res || !res.ok || !(res.headers.get("content-type") ?? "").includes("html")) return MISS;
    const html = await readTextLimited(res, MAX_HTML_BYTES);
    return { fields: parseHomepage(html, domain), confidence: 60, credits: 0 };
  },
};

// ---------------------------------------------------------------- pattern

/** Common corporate formats, most common first. */
export function emailCandidates(first: string, last: string, domain: string): string[] {
  const clean = (s: string) =>
    s
      .normalize("NFKD")
      .replace(/[̀-ͯ]/g, "")
      .toLowerCase()
      .replace(/[^a-z]/g, "");
  const f = clean(first);
  const l = clean(last);
  if (!f || !domain) return [];
  const locals = l ? [`${f}.${l}`, f, `${f[0]}${l}`, `${f}${l}`, `${f}_${l}`, `${f}${l[0]}`, l] : [f];
  return [...new Set(locals)].map((local) => `${local}@${domain}`);
}

export const pattern: Provider = {
  id: "pattern",
  name: "Pattern guess",
  description: "Guesses first.last@domain when the domain accepts mail. Free, unverified: use as a last resort.",
  recipes: ["work_email"],
  async run(_recipe, input, ctx) {
    const domain = extractDomain(input.domain ?? "");
    if (!isPublicDomain(domain) || !(await hasMx(ctx, domain))) return MISS;
    const [best] = emailCandidates(input.first_name ?? "", input.last_name ?? "", domain);
    if (!best) return MISS;
    return { fields: { email: best, email_status: "guessed" }, confidence: 30, credits: 0 };
  },
};

// ---------------------------------------------------------------- mx

export const mx: Provider = {
  id: "mx",
  name: "MX check",
  description: "Checks the email's domain has mail servers. Free; catches dead domains, not dead mailboxes.",
  recipes: ["verify_email"],
  async run(_recipe, input, ctx) {
    const email = (input.email ?? "").trim().toLowerCase();
    if (!/^[^@\s]+@[^@\s]+\.[a-z]{2,}$/.test(email)) return { fields: { status: "invalid", score: "0" }, confidence: 95, credits: 0 };
    const domain = email.split("@")[1]!;
    if (await hasMx(ctx, domain)) return { fields: { status: "domain_ok" }, confidence: 40, credits: 0 };
    return { fields: { status: "no_mail_server", score: "0" }, confidence: 90, credits: 0 };
  },
};
