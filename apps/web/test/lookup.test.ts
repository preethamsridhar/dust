import { describe, expect, it } from "vitest";
import type { Column } from "@dust/core";
import { fastest } from "../../../packages/core/test/timing.ts";
import { guessMatch, lookupSummary } from "../src/lib/lookup.ts";

const col = (id: string, name: string): Column => ({ id, tableId: "t", name, type: "text", config: { type: "text" }, position: 0 });

describe("lookup columns", () => {
  it("guesses the other table's column to match: same name, then a near one", () => {
    const other = [col("o1", "Company"), col("o2", "Website domain"), col("o3", "Employees")];
    expect(guessMatch("Company", other)).toBe("o1");
    expect(guessMatch("company ", other)).toBe("o1");
    expect(guessMatch("Domain", other)).toBe("o2");
    expect(guessMatch("Phone", other)).toBe("");
  });

  it("sums up what a lookup shows", () => {
    const other = [col("o1", "Domain"), col("o2", "Employees")];
    const base = { table: "t2", key: "k", match: "o1", return: "o2" };
    expect(lookupSummary({ ...base, output: "first" }, "Companies", other)).toBe("Employees from Companies, matching Domain");
    expect(lookupSummary({ ...base, output: "all" }, "Companies", other)).toBe("Every Employees from Companies, matching Domain");
    expect(lookupSummary({ ...base, output: "count" }, "Companies", other)).toBe("How many rows of Companies match on Domain");
    expect(lookupSummary({ ...base, output: "first" }, undefined, [])).toBe("Looks up a deleted table");
  });

  it("guesses a match among 500 columns in well under a millisecond", async () => {
    const other = Array.from({ length: 500 }, (_, i) => col(`o${i}`, `Field ${i}`));
    const { ms } = await fastest(() => {
      for (let i = 0; i < 100; i++) guessMatch("Field 499", other);
    });
    expect(ms / 100, "ms per guess").toBeLessThan(0.2);
  });
});
