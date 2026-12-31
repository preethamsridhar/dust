// Find people and companies: turning the dialog's fields into a search, and saying what it found.

export type FindKind = "people" | "companies";

/** GET /api/find/providers */
export interface FindProvider {
  id: string;
  name: string;
  configured: boolean;
  /** What a search costs, per kind; a kind it can't find is missing. */
  cost: Partial<Record<FindKind, string>>;
}

export interface FindFilters {
  titles?: string[];
  keywords?: string[];
  locations?: string[];
  domains?: string[];
  /** Seed domains: find companies like these (lookalikes; Ocean.io only). */
  similarTo?: string[];
  /** Tools the company uses now, like Salesforce (Apollo only). */
  technologies?: string[];
  /** Job titles in the company's open postings (companies; Apollo only). */
  hiring?: string[];
  /** YYYY-MM-DD: the latest funding round was on or after it (companies; Apollo only). */
  fundedSince?: string;
  /** Your product on G2, by slug or id: companies researching it (G2 only). */
  intentProduct?: string;
  /** Lowest G2 intent score, 0 to 100 (G2 only). */
  minIntent?: number;
  /** Count G2 activity in the last this many days; the server's default is 30 (G2 only). */
  activeDays?: number;
  minEmployees?: number;
  maxEmployees?: number;
}

/** The body of POST /api/tables/find. */
export interface FindRequest {
  provider: string;
  kind: FindKind;
  filters: FindFilters;
  limit: number;
  name?: string;
}

/** What a search found and spent (the table is null when nothing matched). */
export interface FindCounts {
  rows: number;
  total: number;
  skipped: number;
  credits: number;
  /** Why the search stopped early; the rows it found first are still in the table. */
  partial?: string;
}

/** The dialog's fields, as typed. */
export interface FindForm {
  provider: string;
  kind: FindKind;
  titles: string;
  keywords: string;
  locations: string;
  domains: string;
  /** Seed domains for a lookalike search (companies only). */
  similarTo: string;
  technologies: string;
  hiring: string;
  /** Months: raised a round in the last this many; "" for any time. */
  fundedWithin: string;
  /** G2 buyer intent: your product's slug, id or G2 link. */
  intentProduct: string;
  minIntent: string;
  /** Days; "" for the default. */
  activeDays: string;
  minEmployees: string;
  maxEmployees: string;
  limit: string;
  name: string;
}

const MAX_VALUES = 50;
const MAX_DOMAINS = 1000;

/** Splits a filter on commas and new lines, or on semicolons and new lines when it has a semicolon (so a place
 * like "Austin, Texas, United States" keeps its commas); blanks and repeats (any case) are dropped. */
export function splitList(text: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of text.split(text.includes(";") ? /[;\n]/ : /[,\n]/)) {
    const v = part.trim();
    if (v && !seen.has(v.toLowerCase())) {
      seen.add(v.toLowerCase());
      out.push(v);
    }
  }
  return out;
}

/** A whole number from "1,000"; undefined when blank, NaN when not a whole number. */
function whole(text: string): number | undefined {
  const t = text.replace(/[,\s_]/g, "");
  if (t === "") return undefined;
  return /^\d+$/.test(t) ? Number(t) : NaN;
}

/** The search to send, or what to fix first. */
export function buildFindRequest(f: FindForm, now = Date.now()): FindRequest | { error: string } {
  const people = f.kind === "people";
  if (f.provider === "g2") return g2Request(f);
  const filters: FindFilters = {};
  const titles = people ? splitList(f.titles) : [];
  const keywords = splitList(f.keywords);
  const locations = splitList(f.locations);
  const domains = splitList(f.domains);
  const similarTo = people ? [] : splitList(f.similarTo);
  const technologies = splitList(f.technologies);
  const hiring = people ? [] : splitList(f.hiring);
  const fundedSince = people || !f.fundedWithin ? "" : monthsBefore(now, Number(f.fundedWithin));
  if ((technologies.length || hiring.length || fundedSince) && f.provider !== "apollo") {
    return { error: "Only Apollo filters by technology, hiring or funding: pick it under Search with." };
  }
  if (f.provider === "ocean") {
    if (people) return { error: "Ocean.io finds companies, not people." };
    if (locations.some((l) => !/^[A-Za-z]{2}$/.test(l))) return { error: "Ocean.io takes countries as two-letter codes, like us, de or gb." };
  } else if (similarTo.length) {
    return { error: "Only Ocean.io finds lookalike companies: pick it under Search with." };
  }
  if ([titles, keywords, locations, similarTo, technologies, hiring].some((l) => l.length > MAX_VALUES)) return { error: `Up to ${MAX_VALUES} values per filter.` };
  if (domains.length > MAX_DOMAINS) return { error: "Up to 1,000 domains." };
  const min = whole(f.minEmployees);
  const max = whole(f.maxEmployees);
  if (Number.isNaN(min) || Number.isNaN(max)) return { error: "Employee counts must be whole numbers." };
  if (min !== undefined && max !== undefined && max > 0 && max < min) return { error: "The most employees must be at least the fewest." };
  if (titles.length) filters.titles = titles;
  if (keywords.length) filters.keywords = keywords;
  if (locations.length) filters.locations = locations;
  if (domains.length) filters.domains = domains;
  if (similarTo.length) filters.similarTo = similarTo;
  if (technologies.length) filters.technologies = technologies;
  if (hiring.length) filters.hiring = hiring;
  if (fundedSince) filters.fundedSince = fundedSince;
  if (min) filters.minEmployees = min;
  if (max) filters.maxEmployees = max;
  if (Object.keys(filters).length === 0) {
    return { error: `Add at least one filter, like ${people ? "a job title" : "an industry"} or a location.` };
  }
  const limit = whole(f.limit);
  if (limit === undefined || Number.isNaN(limit) || limit < 1 || limit > 1000) return { error: "Find from 1 to 1,000 at a time." };
  const req: FindRequest = { provider: f.provider, kind: f.kind, limit, filters };
  if (f.name.trim()) req.name = f.name.trim();
  return req;
}

function count(n: number, one: string, many: string): string {
  return `${n.toLocaleString("en")} ${n === 1 ? one : many}`;
}

/** Why a search kept nothing: no match, or people the provider found but couldn't reveal (not charged). */
export function noRowsMessage(r: FindCounts, kind: FindKind, provider: string): string {
  if (r.skipped === 0) return "Nothing matched. Try fewer or broader filters.";
  // G2 leaves out companies with no domain: there is nothing to enrich them by.
  if (provider === "G2") return `G2 found ${count(r.skipped, "company", "companies")}, but none with a domain to enrich them by, so nothing was added.`;
  if (r.skipped === 1) return `${provider} found 1 ${kind === "people" ? "person" : "company"} but couldn't reveal them, so nothing was charged or added.`;
  return `${provider} found ${r.skipped.toLocaleString("en")} ${kind} but couldn't reveal any of them, so nothing was charged or added.`;
}

/** "Found 120 people with Apollo (of 4,200 matches) · 120 credits." */
export function findToast(r: FindCounts, kind: FindKind, provider: string): string {
  let s = `Found ${kind === "people" ? count(r.rows, "person", "people") : count(r.rows, "company", "companies")} with ${provider}`;
  if (r.total > r.rows + r.skipped) s += ` (of ${r.total.toLocaleString("en")} matches)`;
  if (r.credits > 0) s += ` · ${count(r.credits, "credit", "credits")}`;
  if (r.skipped > 0) s += provider === "G2" ? ` · ${r.skipped.toLocaleString("en")} without a domain ${r.skipped === 1 ? "was" : "were"} left out` : ` · ${r.skipped.toLocaleString("en")} that ${provider} couldn't reveal were left out`;
  s += ".";
  if (r.partial) s += ` Stopped early: ${r.partial}.`;
  return s;
}

/** The date, YYYY-MM-DD in UTC, this many months before now; a day the month lacks is its last day. */
export function monthsBefore(now: number, months: number): string {
  const d = new Date(now);
  const total = d.getUTCFullYear() * 12 + d.getUTCMonth() - months;
  const year = Math.floor(total / 12);
  const month = total - year * 12;
  const last = new Date(Date.UTC(year, month + 1, 0)).getUTCDate();
  const day = Math.min(d.getUTCDate(), last);
  return `${year}-${String(month + 1).padStart(2, "0")}-${String(day).padStart(2, "0")}`;
}

/** A G2 product from its slug, id or link (g2.com/products/<slug>/reviews gives the slug). */
export function g2Product(text: string): string {
  const t = text.trim();
  const m = /g2\.com\/products\/([^/?#\s]+)/i.exec(t);
  return m ? m[1]! : t;
}

/** A G2 buyer intent search: companies researching your product; only the fields G2 filters on. */
function g2Request(f: FindForm): FindRequest | { error: string } {
  if (f.kind === "people") return { error: "G2 finds companies, not people." };
  const intentProduct = g2Product(f.intentProduct);
  if (!intentProduct) return { error: "Name your product on G2: its slug, as in g2.com/products/<slug>." };
  const minIntent = whole(f.minIntent);
  if (Number.isNaN(minIntent) || (minIntent !== undefined && minIntent > 100)) return { error: "The minimum intent score is from 0 to 100." };
  const activeDays = whole(f.activeDays);
  if (Number.isNaN(activeDays) || (activeDays !== undefined && (activeDays < 1 || activeDays > 365))) return { error: "Recent activity is from 1 to 365 days." };
  const domains = splitList(f.domains);
  if (domains.length > MAX_DOMAINS) return { error: "Up to 1,000 domains." };
  const filters: FindFilters = { intentProduct };
  if (minIntent) filters.minIntent = minIntent;
  if (activeDays) filters.activeDays = activeDays;
  if (domains.length) filters.domains = domains;
  const limit = whole(f.limit);
  if (limit === undefined || Number.isNaN(limit) || limit < 1 || limit > 1000) return { error: "Find from 1 to 1,000 at a time." };
  const req: FindRequest = { provider: "g2", kind: "companies", limit, filters };
  if (f.name.trim()) req.name = f.name.trim();
  return req;
}
