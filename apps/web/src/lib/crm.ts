import type { CrmPushSummary } from "@dust/core";
import type { CrmId, CrmObjectName, CrmPropertyInfo } from "./api.ts";

const norm = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, "");

/** What the push dialog shows for each CRM and object. */
export const CRM_SPECS: Record<
  CrmId,
  {
    name: string;
    fieldWord: string;
    objects: { value: CrmObjectName; label: string; key: string; keyLabel: string; hint: string; idColumn: string }[];
  }
> = {
  hubspot: {
    name: "HubSpot",
    fieldWord: "property",
    objects: [
      { value: "contacts", label: "Contacts", key: "email", keyLabel: "Email", hint: "Matched by email: existing contacts are updated, new ones created.", idColumn: "HubSpot contact ID" },
      { value: "companies", label: "Companies", key: "domain", keyLabel: "Company domain", hint: "Matched by domain: existing companies are updated, new ones created.", idColumn: "HubSpot company ID" },
    ],
  },
  salesforce: {
    name: "Salesforce",
    fieldWord: "field",
    objects: [
      { value: "leads", label: "Leads", key: "Email", keyLabel: "Email", hint: "Matched by email (converted leads are left alone); new ones are created.", idColumn: "Salesforce lead ID" },
      { value: "contacts", label: "Contacts", key: "Email", keyLabel: "Email", hint: "Matched by email: existing contacts are updated, new ones created.", idColumn: "Salesforce contact ID" },
      { value: "accounts", label: "Accounts", key: "Website", keyLabel: "Website", hint: "Matched by website domain: existing accounts are updated, new ones created.", idColumn: "Salesforce account ID" },
    ],
  },
  pipedrive: {
    name: "Pipedrive",
    fieldWord: "field",
    objects: [
      { value: "persons", label: "People", key: "email", keyLabel: "Email", hint: "Matched by email: existing people are updated (their emails and phones are left as they are), new ones created.", idColumn: "Pipedrive person ID" },
      { value: "organizations", label: "Organizations", key: "name", keyLabel: "Name", hint: "Matched by exact name: existing organizations are updated, new ones created.", idColumn: "Pipedrive organization ID" },
    ],
  },
  attio: {
    name: "Attio",
    fieldWord: "attribute",
    objects: [
      { value: "people", label: "People", key: "email_addresses", keyLabel: "Email", hint: "Matched by email: existing people are updated (emails and phone numbers are added, never removed), new ones created.", idColumn: "Attio person ID" },
      { value: "companies", label: "Companies", key: "domains", keyLabel: "Domain", hint: "Matched by domain: existing companies are updated (domains are added, never removed), new ones created.", idColumn: "Attio company ID" },
    ],
  },
};

const PERSON_SF = {
  Email: ["email", "workemail", "emailaddress", "businessemail", "email1"],
  FirstName: ["firstname", "givenname", "first"],
  LastName: ["lastname", "surname", "familyname", "last"],
  Title: ["jobtitle", "title", "position", "role"],
  Phone: ["phone", "phonenumber", "directphone", "workphone"],
  MobilePhone: ["mobile", "mobilephone", "cell", "cellphone", "mobilenumber"],
  Description: ["description", "about", "summary", "notes"],
};

/** Column names that mean a CRM field, best first. Exact name or label matches beat all of these. */
const SYNONYMS: Record<CrmId, Partial<Record<CrmObjectName, Record<string, string[]>>>> = {
  hubspot: {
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
  },
  salesforce: {
    leads: {
      ...PERSON_SF,
      Company: ["company", "companyname", "organization", "organisation", "account"],
      Website: ["companywebsite", "website", "url", "domain", "companydomain"],
      Industry: ["industry", "sector"],
      NumberOfEmployees: ["employees", "employeecount", "headcount", "numberofemployees", "companysize", "size"],
      AnnualRevenue: ["revenue", "annualrevenue"],
      City: ["city", "town"],
      Country: ["country"],
    },
    contacts: {
      ...PERSON_SF,
      Department: ["department", "team"],
      MailingCity: ["city", "town"],
      MailingCountry: ["country"],
    },
    accounts: {
      Name: ["company", "companyname", "name", "organization", "organisation", "account"],
      Website: ["companywebsite", "website", "url", "domain", "companydomain"],
      Description: ["description", "about", "summary"],
      Industry: ["industry", "sector"],
      NumberOfEmployees: ["employees", "employeecount", "headcount", "numberofemployees", "companysize", "size"],
      AnnualRevenue: ["revenue", "annualrevenue"],
      Phone: ["phone", "phonenumber"],
      BillingCity: ["city", "headquarters", "hq"],
      BillingCountry: ["country"],
    },
  },
  pipedrive: {
    persons: {
      email: ["email", "workemail", "emailaddress", "businessemail", "email1"],
      first_name: ["firstname", "givenname", "first"],
      last_name: ["lastname", "surname", "familyname", "last"],
      name: ["name", "fullname", "contactname", "person"],
      phone: ["phone", "phonenumber", "directphone", "workphone", "mobile"],
    },
    organizations: {
      name: ["company", "companyname", "name", "organization", "organisation", "account"],
      website: ["companywebsite", "website", "url", "domain", "companydomain"],
      linkedin: ["linkedin", "companylinkedin", "linkedinurl", "linkedinpage"],
      address: ["address", "headquarters", "hq", "location"],
    },
  },
  attio: {
    people: {
      email_addresses: ["email", "workemail", "emailaddress", "businessemail", "email1", "emailaddresses"],
      first_name: ["firstname", "givenname", "first"],
      last_name: ["lastname", "surname", "familyname", "last"],
      name: ["name", "fullname", "contactname", "person"],
      job_title: ["title", "jobtitle", "role", "position"],
      phone_numbers: ["phone", "phonenumber", "directphone", "workphone", "mobile", "phonenumbers"],
      linkedin: ["linkedin", "linkedinurl", "linkedinprofile", "personlinkedin"],
    },
    companies: {
      name: ["company", "companyname", "name", "organization", "organisation", "account"],
      domains: ["domain", "companydomain", "website", "companywebsite", "url", "domains"],
      description: ["description", "about", "companydescription"],
      linkedin: ["linkedin", "companylinkedin", "linkedinurl", "linkedinpage"],
    },
  },
};

/** Dust writes record IDs back into these; pushing them would be circular. */
export const WRITE_BACK = /^(hubspot (contact|company)|salesforce (lead|contact|account)|pipedrive (person|organization)|attio (person|company)) id/i;

/** A best guess at which CRM field each column fills; each field is used once. */
export function suggestMapping(
  columns: { id: string; name: string }[],
  object: CrmObjectName,
  properties: CrmPropertyInfo[],
  crm: CrmId = "hubspot",
): Record<string, string> {
  const synonyms = SYNONYMS[crm][object] ?? {};
  const props = properties.map((p) => ({ name: p.name, keys: new Set([norm(p.name), norm(p.label)]), syn: synonyms[p.name] ?? [] }));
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

/** Fields an import reads unless you pick others (the server's defaults are the same). */
export const IMPORT_DEFAULTS: Record<CrmId, Partial<Record<CrmObjectName, string[]>>> = {
  hubspot: {
    contacts: ["email", "firstname", "lastname", "jobtitle", "company", "website", "phone"],
    companies: ["name", "domain", "industry", "numberofemployees", "city", "country"],
  },
  salesforce: {
    leads: ["FirstName", "LastName", "Email", "Company", "Title", "Website", "Phone"],
    contacts: ["FirstName", "LastName", "Email", "Title", "Phone"],
    accounts: ["Name", "Website", "Industry", "NumberOfEmployees", "BillingCity", "BillingCountry"],
  },
  pipedrive: {
    persons: ["name", "email", "phone"],
    organizations: ["name", "website", "address"],
  },
  attio: {
    people: ["name", "email_addresses", "job_title", "phone_numbers", "linkedin"],
    companies: ["name", "domains", "description", "linkedin"],
  },
};

/** The default fields this account has, in the default order. */
export function importDefaults(crm: CrmId, object: CrmObjectName, properties: CrmPropertyInfo[]): string[] {
  const has = new Set(properties.map((p) => p.name));
  return (IMPORT_DEFAULTS[crm][object] ?? []).filter((n) => has.has(n));
}

/** "HubSpot contacts", "Salesforce leads". */
export function importTableName(crm: CrmId, object: CrmObjectName): string {
  return `${CRM_SPECS[crm].name} ${object}`;
}

export const MAX_IMPORT = 10_000;

/** Reads the number of records to import. */
export function parseImportLimit(text: string): { limit: number } | { error: string } {
  const n = Number(text.trim().replace(/,/g, ""));
  if (!text.trim() || !Number.isInteger(n) || n < 1 || n > MAX_IMPORT) return { error: "Import from 1 to 10,000 records." };
  return { limit: n };
}
