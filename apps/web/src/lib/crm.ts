import type { CrmPushSummary } from "@dust/core";
import type { CrmObjectName, CrmPropertyInfo } from "./api.ts";

const norm = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, "");

/** Column names that mean a HubSpot property, best first. Exact name or label matches beat all of these. */
const SYNONYMS: Record<CrmObjectName, Record<string, string[]>> = {
  contacts: {
    email: ["email", "workemail", "emailaddress", "businessemail", "email1"],
    firstname: ["firstname", "givenname", "first"],
    lastname: ["lastname", "surname", "familyname", "last"],
    jobtitle: ["jobtitle", "title", "position", "role"],
    company: ["company", "companyname", "organization", "organisation", "account"],
    website: ["companywebsite", "website", "url", "domain", "companydomain"],
    phone: ["phone", "phonenumber", "directphone", "workphone"],
    mobilephone: ["mobile", "mobilephone", "cell", "cellphone", "mobilenumber"],
    hs_linkedin_url: ["linkedin", "linkedinurl", "linkedinprofile"],
    city: ["city", "town"],
    country: ["country"],
  },
  companies: {
    name: ["company", "companyname", "name", "organization", "organisation", "account"],
    domain: ["domain", "companydomain", "companywebsite", "website", "url"],
    description: ["description", "about", "summary"],
    industry: ["industry", "sector"],
    numberofemployees: ["employees", "employeecount", "headcount", "numberofemployees", "companysize", "size"],
    annualrevenue: ["revenue", "annualrevenue"],
    linkedin_company_page: ["linkedin", "companylinkedin", "linkedinurl", "linkedinpage"],
    city: ["city", "headquarters", "hq"],
    country: ["country"],
    founded_year: ["founded", "foundedyear", "yearfounded"],
    phone: ["phone", "phonenumber"],
  },
};

/** Dust writes record IDs back into these; pushing them would be circular. */
const WRITE_BACK = /^hubspot (contact|company) id/i;

/** A best guess at which HubSpot property each column fills; each property is used once. */
export function suggestMapping(
  columns: { id: string; name: string }[],
  object: CrmObjectName,
  properties: CrmPropertyInfo[],
): Record<string, string> {
  const props = properties.map((p) => ({ name: p.name, keys: new Set([norm(p.name), norm(p.label)]), syn: SYNONYMS[object][p.name] ?? [] }));
  const pairs: { col: number; prop: string; score: number }[] = [];
  columns.forEach((c, col) => {
    if (WRITE_BACK.test(c.name)) return;
    const n = norm(c.name);
    if (!n) return;
    for (const p of props) {
      if (p.keys.has(n)) pairs.push({ col, prop: p.name, score: 0 });
      else {
        const i = p.syn.indexOf(n);
        if (i >= 0) pairs.push({ col, prop: p.name, score: i + 1 });
      }
    }
  });
  pairs.sort((a, b) => a.score - b.score || a.col - b.col);
  const out: Record<string, string> = {};
  const used = new Set<string>();
  for (const { col, prop } of pairs) {
    const id = columns[col]!.id;
    if (out[id] || used.has(prop)) continue;
    out[id] = prop;
    used.add(prop);
  }
  // Keep the table's column order, which is easier to read.
  return Object.fromEntries(columns.filter((c) => out[c.id]).map((c) => [c.id, out[c.id]!]));
}

/** "Pushing… 4 of 10", "3 created, 5 updated", "Failed: …". */
export function pushProgress(p: CrmPushSummary): string {
  if (p.status === "running") return `Pushing… ${p.done} of ${p.total}`;
  if (p.status === "failed") return `Failed: ${p.error ?? "unknown error"}`;
  const parts = (["created", "updated", "failed", "skipped"] as const).filter((k) => p[k] > 0).map((k) => `${p[k]} ${k}`);
  return parts.join(", ") || "Nothing to push";
}
