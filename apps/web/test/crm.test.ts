import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { CRM_SPECS, WRITE_BACK, importDefaults, importTableName, parseImportLimit, pushProgress, suggestMapping } from "../src/lib/crm.ts";

const P = (...names: string[]) => names.map((n) => ({ name: n, label: n, type: "string" }));
const contactProps = [
  ...P("email", "firstname", "lastname", "jobtitle", "company", "website", "phone", "mobilephone", "city"),
  { name: "hs_linkedin_url", label: "LinkedIn URL", type: "string" },
];
const companyProps = [
  ...P("name", "domain", "description", "industry", "city", "country"),
  { name: "numberofemployees", label: "Number of Employees", type: "number" },
  { name: "annualrevenue", label: "Annual Revenue", type: "number" },
  { name: "linkedin_company_page", label: "LinkedIn Company Page", type: "string" },
];
const cols = (...names: string[]) => names.map((name, i) => ({ id: `c${i}`, name }));

describe("suggestMapping", () => {
  it("maps a people table to contact properties by name and common synonyms", () => {
    const columns = cols("First name", "Last name", "Company website", "Domain", "Company", "Work email", "Job title", "LinkedIn URL", "Mobile");
    expect(suggestMapping(columns, "contacts", contactProps)).toEqual({
      c0: "firstname",
      c1: "lastname",
      c2: "website",
      c4: "company",
      c5: "email",
      c6: "jobtitle",
      c7: "hs_linkedin_url",
      c8: "mobilephone",
    });
  });

  it("maps a company table, preferring Domain over Company website for the domain", () => {
    const columns = cols("Company", "Company website", "Domain", "Description", "Employee count", "Annual revenue", "LinkedIn");
    expect(suggestMapping(columns, "companies", companyProps)).toEqual({
      c0: "name",
      c2: "domain",
      c3: "description",
      c4: "numberofemployees",
      c5: "annualrevenue",
      c6: "linkedin_company_page",
    });
  });

  it("falls back to Company website for the domain, and never maps the ID column Dust writes back", () => {
    const columns = cols("Company website", "HubSpot company ID", "Name");
    expect(suggestMapping(columns, "companies", companyProps)).toEqual({ c0: "domain", c2: "name" });
  });

  it("only suggests properties HubSpot actually has", () => {
    expect(suggestMapping(cols("Email", "Job title"), "contacts", P("email"))).toEqual({ c0: "email" });
  });

  it("matches 200 columns against 500 properties in under 20 ms", async () => {
    const columns = cols(...Array.from({ length: 200 }, (_, i) => `Column ${i}`), "Email");
    const props = [...P(...Array.from({ length: 500 }, (_, i) => `prop_${i}`)), ...P("email")];
    // Best of 3 after a warm-up: one sample on a busy CI runner measured 21 ms (see core/test/timing.ts).
    const { value, ms } = await fastest(() => suggestMapping(columns, "contacts", props));
    expect(value).toEqual({ c200: "email" });
    expect(ms).toBeLessThan(20);
  });
});

describe("pushProgress", () => {
  it("describes a push in words", () => {
    const base = { total: 10, done: 4, created: 0, updated: 0, failed: 0, skipped: 0, problems: [] };
    expect(pushProgress({ ...base, status: "running" } as never)).toBe("Pushing… 4 of 10");
    expect(pushProgress({ ...base, status: "done", done: 10, created: 3, updated: 5, skipped: 2 } as never)).toBe("3 created, 5 updated, 2 skipped");
    expect(pushProgress({ ...base, status: "done", done: 10, updated: 10 } as never)).toBe("10 updated");
    expect(pushProgress({ ...base, status: "failed", error: "HubSpot rejected the token." } as never)).toBe("Failed: HubSpot rejected the token.");
  });
});

describe("suggestMapping for Salesforce", () => {
  const sfProps = (...names: [string, string][]) => names.map(([name, label]) => ({ name, label, type: "string" }));
  it("matches columns to Salesforce fields by label and common names", async () => {
    const columns = cols("First name", "Surname", "Work email", "Company", "Job title", "Employees", "Salesforce lead ID");
    const props = sfProps(["FirstName", "First Name"], ["LastName", "Last Name"], ["Email", "Email"], ["Company", "Company"], ["Title", "Title"], ["NumberOfEmployees", "Employees"]);
    const { value: out, ms } = await fastest(() => suggestMapping(columns, "leads", props, "salesforce"));
    expect(ms).toBeLessThan(20);
    expect(out).toEqual({ c0: "FirstName", c1: "LastName", c2: "Email", c3: "Company", c4: "Title", c5: "NumberOfEmployees" });
  });

  it("maps an Account's website and name, and skips its own ID column", () => {
    const columns = cols("Company website", "Company", "Salesforce account ID");
    expect(suggestMapping(columns, "accounts", sfProps(["Name", "Account Name"], ["Website", "Website"]), "salesforce")).toEqual({ c0: "Website", c1: "Name" });
  });
});

describe("importing from a CRM", () => {
  const contactProps = [
    { name: "email", label: "Email", type: "string" },
    { name: "firstname", label: "First Name", type: "string" },
    { name: "lastname", label: "Last Name", type: "string" },
    { name: "jobtitle", label: "Job Title", type: "string" },
    { name: "hs_lead_status", label: "Lead Status", type: "enumeration" },
  ];

  it("picks the usual fields the account has, in a sensible order", () => {
    expect(importDefaults("hubspot", "contacts", contactProps)).toEqual(["email", "firstname", "lastname", "jobtitle"]);
    expect(importDefaults("salesforce", "accounts", [{ name: "Website", label: "Website", type: "url" }, { name: "Name", label: "Account Name", type: "string" }])).toEqual([
      "Name",
      "Website",
    ]);
    expect(importDefaults("hubspot", "companies", [])).toEqual([]);
  });

  it("names the new table, and reads the row limit typed in", () => {
    expect(importTableName("hubspot", "contacts")).toBe("HubSpot contacts");
    expect(importTableName("salesforce", "leads")).toBe("Salesforce leads");
    expect(parseImportLimit("1,000")).toEqual({ limit: 1000 });
    expect(parseImportLimit(" 250 ")).toEqual({ limit: 250 });
    for (const bad of ["", "0", "-3", "1.5", "lots", "10001"]) expect(parseImportLimit(bad)).toEqual({ error: "Import from 1 to 10,000 records." });
  });

  it("picks defaults among 2,000 properties in under 5 ms", async () => {
    const many = Array.from({ length: 2000 }, (_, i) => ({ name: `custom_${i}`, label: `Custom ${i}`, type: "string" })).concat(contactProps);
    const { value, ms } = await fastest(() => importDefaults("hubspot", "contacts", many));
    expect(value).toHaveLength(4);
    expect(ms).toBeLessThan(5);
  });
});

describe("Pipedrive", () => {
  it("guesses person fields from column names, keeps written-back IDs out, and names imports", async () => {
    const custom = "a".repeat(40);
    const props = [...P("name", "first_name", "last_name", "email", "phone"), { name: custom, label: "Job title", type: "varchar" }];
    const cols = [
      { id: "c1", name: "Work email" },
      { id: "c2", name: "First name" },
      { id: "c3", name: "Surname" },
      { id: "c4", name: "Job title" },
      { id: "c5", name: "Pipedrive person ID" },
    ];
    const { value, ms } = await fastest(() => [
      suggestMapping(cols, "persons", props, "pipedrive"),
      WRITE_BACK.test("Pipedrive organization ID"),
      importTableName("pipedrive", "organizations"),
      importDefaults("pipedrive", "persons", props),
      CRM_SPECS.pipedrive.objects.map((o) => `${o.value}:${o.key}`),
    ]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { c1: "email", c2: "first_name", c3: "last_name", c4: custom },
      true,
      "Pipedrive organizations",
      ["name", "email", "phone"],
      ["persons:email", "organizations:name"],
    ]);
  });
});

describe("Attio", () => {
  it("guesses person attributes from column names, keeps written-back IDs out, and names imports", async () => {
    const props = [...P("name", "first_name", "last_name", "email_addresses", "job_title", "phone_numbers", "linkedin")];
    const cols = [
      { id: "c1", name: "Work email" },
      { id: "c2", name: "First name" },
      { id: "c3", name: "Surname" },
      { id: "c4", name: "Job title" },
      { id: "c5", name: "LinkedIn URL" },
      { id: "c6", name: "Attio person ID" },
    ];
    const { value, ms } = await fastest(() => [
      suggestMapping(cols, "people", props, "attio"),
      WRITE_BACK.test("Attio company ID"),
      importTableName("attio", "people"),
      importDefaults("attio", "people", props),
      CRM_SPECS.attio.objects.map((o) => `${o.value}:${o.key}`),
    ]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { c1: "email_addresses", c2: "first_name", c3: "last_name", c4: "job_title", c5: "linkedin" },
      true,
      "Attio people",
      ["name", "email_addresses", "job_title", "phone_numbers", "linkedin"],
      ["people:email_addresses", "companies:domains"],
    ]);
  });
});
