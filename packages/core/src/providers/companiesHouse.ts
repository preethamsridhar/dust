// Companies House: the UK's register of companies. Its Public Data API is free with a key (HTTP Basic,
// the key as the user name and no password), 600 requests per 5 minutes. Docs:
// developer-specs.company-information.service.gov.uk (search companies, company profile, officers list).
// A name is matched exactly (ignoring case, punctuation and Limited / Ltd / PLC / LLP), never guessed:
// the register holds many similar names.

import { getJson, requireKey } from "./http.ts";
import { ProviderError, type Provider, type ProviderContext, type ProviderResult } from "./types.ts";

const API = "https://api.company-information.service.gov.uk";
const MISS: ProviderResult = { fields: {}, credits: 0 };
const SUFFIXES = new Set(["limited", "ltd", "plc", "llp"]);
const TYPES: Record<string, string> = {
  ltd: "Private limited company",
  plc: "Public limited company",
  llp: "Limited liability partnership",
  "private-unlimited": "Private unlimited company",
  "private-limited-guarant-nsc": "Private company limited by guarantee",
  "limited-partnership": "Limited partnership",
  "oversea-company": "Overseas company",
};

interface Item { company_number?: string; title?: string; company_status?: string }
interface Address { premises?: string; address_line_1?: string; address_line_2?: string; locality?: string; region?: string; postal_code?: string; country?: string }
interface Profile { company_name?: string; company_number?: string; company_status?: string; date_of_creation?: string; type?: string; sic_codes?: string[]; registered_office_address?: Address }
interface Officer { name?: string; officer_role?: string; resigned_on?: string }

const str = (v: unknown): string => (typeof v === "string" ? v.trim() : "");
const words = (s: string): string => {
  const t = s.replaceAll("-", " ");
  return t ? t[0]!.toUpperCase() + t.slice(1) : t;
};

/** A company name as compared: lower case, "&" as "and", no punctuation, no Limited / Ltd / PLC / LLP at the end. */
function nameKey(name: string): string {
  const w = name.toLowerCase().replaceAll("&", " and ").replaceAll(".", "").replace(/[^\p{L}\p{N}\s]+/gu, " ").split(/\s+/).filter(Boolean);
  while (w.length > 1 && SUFFIXES.has(w[w.length - 1]!)) w.pop();
  return w.join(" ");
}

export function sameCompanyName(a: string, b: string): boolean {
  const k = nameKey(a);
  return k !== "" && k === nameKey(b);
}

/** The register's "LOVELACE, Ada Augusta" as "Ada Augusta Lovelace". */
function personName(name: string): string {
  const i = name.indexOf(",");
  if (i < 0) return name.trim(); // a company acting as an officer
  const surname = name.slice(0, i).trim().toLowerCase().replace(/(^|[ \-'])(\p{L})/gu, (_, sep: string, c: string) => sep + c.toUpperCase());
  return `${name.slice(i + 1).trim()} ${surname}`.trim();
}

async function lookup(ctx: ProviderContext, key: string, name: string, typedNumber: string): Promise<ProviderResult> {
  const headers = { authorization: `Basic ${btoa(`${key}:`)}` };
  const get = async <T>(path: string): Promise<T | null> => {
    const r = await getJson<T>(ctx, API + path, { headers });
    return r.status === 404 ? null : r.body;
  };
  let number = typedNumber;
  let confidence = 95; // a number given is the company
  if (!number) {
    const found = await get<{ items?: Item[] }>(`/search/companies?${new URLSearchParams({ q: name, items_per_page: "20" })}`);
    // The active company with exactly this name (names are unique among active companies); failing
    // that, a dissolved one, less sure: the name may since have gone to someone else.
    const same = (found?.items ?? []).filter((it) => sameCompanyName(name, str(it.title)));
    const active = same.find((it) => it.company_status === "active");
    number = str((active ?? same[0])?.company_number);
    confidence = active ? 90 : 70;
    if (!number) return MISS;
  }
  const profile = await get<Profile>(`/company/${number}`);
  if (!profile) return MISS;
  const officers = await get<{ items?: Officer[] }>(`/company/${number}/officers?items_per_page=100`);
  const directors = (officers?.items ?? [])
    .filter((o) => !o.resigned_on && (str(o.officer_role).includes("director") || str(o.officer_role).startsWith("llp-")))
    .map((o) => personName(str(o.name)));
  const a = profile.registered_office_address ?? {};
  const parts = [a.address_line_1, a.address_line_2, a.locality, a.region, a.postal_code, a.country].map(str).filter(Boolean);
  // "1" and "Example Street" read as one line: "1 Example Street".
  const premises = str(a.premises);
  if (premises) parts.length ? (parts[0] = `${premises} ${parts[0]}`) : parts.push(premises);
  const type = str(profile.type);
  const fields: Record<string, string> = {
    company_number: str(profile.company_number) || number,
    legal_name: str(profile.company_name),
    status: words(str(profile.company_status)),
    incorporated_on: str(profile.date_of_creation),
    company_type: TYPES[type] ?? words(type),
    sic_codes: (profile.sic_codes ?? []).map(str).filter(Boolean).join(", "),
    registered_address: parts.join(", "),
    directors: directors.join("; "),
  };
  for (const k of Object.keys(fields)) if (!fields[k]) delete fields[k];
  return { fields, confidence, credits: 0 };
}

export const companiesHouse: Provider = {
  id: "companieshouse",
  name: "Companies House",
  description: "The UK register: company number, registered name, status, incorporation date, SIC codes, registered address and directors. Free with a key.",
  keyEnv: "COMPANIES_HOUSE_API_KEY",
  signupUrl: "https://developer.company-information.service.gov.uk/get-started",
  recipes: ["uk_company"],
  async run(_recipe, input, ctx) {
    const name = str(input.company_name);
    let number = str(input.company_number).replaceAll(" ", "").toUpperCase();
    if (!name && !number) return MISS;
    if (/^\d{1,7}$/.test(number)) number = number.padStart(8, "0");
    if (number && !/^[A-Z0-9]{8}$/.test(number)) {
      throw new ProviderError(`Companies House: ${str(input.company_number)} isn't a Companies House number (8 characters, like 01234567 or SC123456)`);
    }
    return lookup(ctx, requireKey(ctx, "companieshouse"), name, number);
  },
};
