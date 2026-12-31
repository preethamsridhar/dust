import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { buildFindRequest, findToast, noRowsMessage, splitList, type FindForm } from "../src/lib/find.ts";

const form = (over: Partial<FindForm> = {}): FindForm => ({
  provider: "apollo",
  kind: "people",
  titles: "",
  keywords: "",
  locations: "",
  domains: "",
  similarTo: "",
  technologies: "",
  hiring: "",
  fundedWithin: "",
  intentProduct: "",
  minIntent: "",
  activeDays: "",
  minEmployees: "",
  maxEmployees: "",
  limit: "100",
  name: "",
  ...over,
});

describe("Find people and companies", () => {
  it("splits a filter on commas and new lines, dropping blanks and repeats", () => {
    expect(splitList(" VP Sales, Head of Sales ,,\nvp sales\n CRO ")).toEqual(["VP Sales", "Head of Sales", "CRO"]);
    expect(splitList("   ")).toEqual([]);
  });

  it("with a semicolon, splits on semicolons only, so a place keeps its commas", async () => {
    const { value, ms } = await fastest(() => splitList("Texas, United States; Austin, Texas, United States\nLondon, United Kingdom;;"));
    expect(value).toEqual(["Texas, United States", "Austin, Texas, United States", "London, United Kingdom"]);
    expect(ms).toBeLessThan(1);
  });

  it("builds the request the server takes", () => {
    expect(
      buildFindRequest(form({ titles: "VP Sales, CRO", locations: "Texas", minEmployees: "50", maxEmployees: "1,000", limit: "250", name: " Texas " })),
    ).toEqual({
      provider: "apollo",
      kind: "people",
      limit: 250,
      name: "Texas",
      filters: { titles: ["VP Sales", "CRO"], locations: ["Texas"], minEmployees: 50, maxEmployees: 1000 },
    });
    // Job titles don't apply to companies, so a title typed before switching is left out.
    expect(buildFindRequest(form({ kind: "companies", titles: "CTO", keywords: "fintech" }))).toEqual({
      provider: "apollo",
      kind: "companies",
      limit: 100,
      filters: { keywords: ["fintech"] },
    });
  });

  it("says what's wrong before sending", () => {
    expect(buildFindRequest(form())).toEqual({ error: "Add at least one filter, like a job title or a location." });
    expect(buildFindRequest(form({ kind: "companies", titles: "CTO" }))).toEqual({ error: "Add at least one filter, like an industry or a location." });
    expect(buildFindRequest(form({ titles: "CTO", limit: "0" }))).toEqual({ error: "Find from 1 to 1,000 at a time." });
    expect(buildFindRequest(form({ titles: "CTO", limit: "2000" }))).toEqual({ error: "Find from 1 to 1,000 at a time." });
    expect(buildFindRequest(form({ titles: "CTO", minEmployees: "lots" }))).toEqual({ error: "Employee counts must be whole numbers." });
    expect(buildFindRequest(form({ titles: "CTO", minEmployees: "500", maxEmployees: "50" }))).toEqual({
      error: "The most employees must be at least the fewest.",
    });
    const many = Array.from({ length: 51 }, (_, i) => `Title ${i}`).join(", ");
    expect(buildFindRequest(form({ titles: many }))).toEqual({ error: "Up to 50 values per filter." });
  });

  it("says what a search found and spent", () => {
    expect(findToast({ rows: 120, total: 4200, skipped: 0, credits: 120 }, "people", "Apollo")).toBe(
      "Found 120 people with Apollo (of 4,200 matches) · 120 credits.",
    );
    expect(findToast({ rows: 1, total: 1, skipped: 0, credits: 1 }, "companies", "People Data Labs")).toBe("Found 1 company with People Data Labs · 1 credit.");
    // Everyone matched was found, so the total isn't repeated; the people Apollo couldn't reveal are.
    expect(findToast({ rows: 8, total: 10, skipped: 2, credits: 8 }, "people", "Apollo")).toBe(
      "Found 8 people with Apollo · 8 credits · 2 that Apollo couldn't reveal were left out.",
    );
    expect(findToast({ rows: 3, total: 3, skipped: 0, credits: 0 }, "people", "Apollo")).toBe("Found 3 people with Apollo.");
    // Rows found before a failure are kept, and the toast says why it stopped.
    expect(findToast({ rows: 10, total: 30, skipped: 0, credits: 10, partial: "Apollo: out of credits (stopped after 10 people)" }, "people", "Apollo")).toBe(
      "Found 10 people with Apollo (of 30 matches) · 10 credits. Stopped early: Apollo: out of credits (stopped after 10 people).",
    );
  });

  it("says why a search kept nothing: no match, or people the provider couldn't reveal", async () => {
    const { value, ms } = await fastest(() => noRowsMessage({ rows: 0, total: 40, skipped: 40, credits: 0 }, "people", "Apollo"));
    expect(ms).toBeLessThan(5);
    expect(value).toBe("Apollo found 40 people but couldn't reveal any of them, so nothing was charged or added.");
    expect(noRowsMessage({ rows: 0, total: 1, skipped: 1, credits: 0 }, "people", "Apollo")).toBe(
      "Apollo found 1 person but couldn't reveal them, so nothing was charged or added.",
    );
    expect(noRowsMessage({ rows: 0, total: 0, skipped: 0, credits: 0 }, "companies", "Apollo")).toBe("Nothing matched. Try fewer or broader filters.");
  });

  it("says G2 companies were left out for having no domain, not for being hidden", async () => {
    const { value, ms } = await fastest(() => noRowsMessage({ rows: 0, total: 2, skipped: 2, credits: 0 }, "companies", "G2"));
    expect(ms).toBeLessThan(5);
    expect(value).toBe(
      "G2 found 2 companies, but none with a domain to enrich them by, so nothing was added.",
    );
    expect(findToast({ rows: 3, total: 4, skipped: 1, credits: 0 }, "companies", "G2")).toBe("Found 3 companies with G2 · 1 without a domain was left out.");
    expect(findToast({ rows: 3, total: 5, skipped: 2, credits: 0 }, "companies", "G2")).toBe("Found 3 companies with G2 · 2 without a domain were left out.");
  });

  it("is instant", async () => {
    const big = Array.from({ length: 1000 }, (_, i) => `Title ${i}`).join(", ");
    const { ms } = await fastest(() => buildFindRequest(form({ titles: big })));
    expect(ms).toBeLessThan(5);
  });
});

describe("Lookalike companies (Ocean.io)", () => {
  it("sends the seed domains as similarTo, cleaned like any domain list", async () => {
    const { value, ms } = await fastest(() =>
      buildFindRequest(form({ provider: "ocean", kind: "companies", similarTo: "attio.com, hubspot.com\nattio.com", locations: "us, de", limit: "50" })),
    );
    expect(value).toEqual({ provider: "ocean", kind: "companies", limit: 50, filters: { similarTo: ["attio.com", "hubspot.com"], locations: ["us", "de"] } });
    expect(ms).toBeLessThan(1);
  });

  it("a lookalike search alone is enough of a filter", () => {
    expect(buildFindRequest(form({ provider: "ocean", kind: "companies", similarTo: "attio.com" }))).toMatchObject({ filters: { similarTo: ["attio.com"] } });
  });

  it("says what to change before sending a search Ocean.io can't run", () => {
    expect(buildFindRequest(form({ provider: "apollo", kind: "companies", similarTo: "attio.com" }))).toEqual({
      error: "Only Ocean.io finds lookalike companies: pick it under Search with.",
    });
    expect(buildFindRequest(form({ provider: "ocean", kind: "people", titles: "CEO" }))).toEqual({ error: "Ocean.io finds companies, not people." });
    expect(buildFindRequest(form({ provider: "ocean", kind: "companies", locations: "Germany" }))).toEqual({
      error: "Ocean.io takes countries as two-letter codes, like us, de or gb.",
    });
    // People searches ignore the field, even when it was filled before switching.
    expect(buildFindRequest(form({ provider: "apollo", kind: "people", titles: "CEO", similarTo: "attio.com" }))).toMatchObject({ filters: { titles: ["CEO"] } });
  });

  it("sends intent filters to Apollo: the tools a company uses, the jobs it posts, and how recently it raised", async () => {
    const now = Date.parse("2026-12-31T12:00:00Z");
    const { value, ms } = await fastest(() =>
      buildFindRequest(form({ kind: "companies", technologies: "Salesforce, HubSpot", hiring: "SDR\nAccount Executive", fundedWithin: "6" }), now),
    );
    expect(value).toEqual({
      provider: "apollo",
      kind: "companies",
      limit: 100,
      filters: { technologies: ["Salesforce", "HubSpot"], hiring: ["SDR", "Account Executive"], fundedSince: "2026-06-30" },
    });
    expect(ms).toBeLessThan(1);
    // People can be found by their company's tools; hiring and funding describe companies, so a people search drops them.
    expect(buildFindRequest(form({ titles: "CTO", technologies: "Snowflake", hiring: "SDR", fundedWithin: "12" }), now)).toEqual({
      provider: "apollo",
      kind: "people",
      limit: 100,
      filters: { titles: ["CTO"], technologies: ["Snowflake"] },
    });
    expect(buildFindRequest(form({ provider: "pdl", kind: "companies", technologies: "Stripe" }), now)).toEqual({
      error: "Only Apollo filters by technology, hiring or funding: pick it under Search with.",
    });
  });

  it("sends a G2 buyer intent search: your product, a minimum score and a window", async () => {
    const { value, ms } = await fastest(() =>
      buildFindRequest(form({ provider: "g2", kind: "companies", intentProduct: " https://www.g2.com/products/dust-crm/reviews ", minIntent: "70", activeDays: "14", domains: "acme.example" })),
    );
    expect(value).toEqual({ provider: "g2", kind: "companies", limit: 100, filters: { intentProduct: "dust-crm", minIntent: 70, activeDays: 14, domains: ["acme.example"] } });
    expect(ms).toBeLessThan(1);
    // Fields G2 can't filter on are left out, even when filled before switching.
    expect(buildFindRequest(form({ provider: "g2", kind: "companies", intentProduct: "dust-crm", keywords: "fintech", locations: "Texas" }))).toEqual({
      provider: "g2",
      kind: "companies",
      limit: 100,
      filters: { intentProduct: "dust-crm" },
    });
    expect(buildFindRequest(form({ provider: "g2", kind: "people", intentProduct: "dust-crm" }))).toEqual({ error: "G2 finds companies, not people." });
    expect(buildFindRequest(form({ provider: "g2", kind: "companies" }))).toEqual({ error: "Name your product on G2: its slug, as in g2.com/products/<slug>." });
    expect(buildFindRequest(form({ provider: "g2", kind: "companies", intentProduct: "dust-crm", minIntent: "150" }))).toEqual({ error: "The minimum intent score is from 0 to 100." });
  });

  it("shows fractional credits as Ocean.io charges them", () => {
    expect(findToast({ rows: 6, total: 900, skipped: 0, credits: 1.2 }, "companies", "Ocean.io")).toBe("Found 6 companies with Ocean.io (of 900 matches) · 1.2 credits.");
  });
});
