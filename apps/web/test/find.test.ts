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

  it("is instant", async () => {
    const big = Array.from({ length: 1000 }, (_, i) => `Title ${i}`).join(", ");
    const { ms } = await fastest(() => buildFindRequest(form({ titles: big })));
    expect(ms).toBeLessThan(5);
  });
});
