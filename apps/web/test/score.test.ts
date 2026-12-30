import { describe, expect, it } from "vitest";
import type { Column } from "@dust/core";
import { fastest } from "../../../packages/core/test/timing.ts";
import { checkScore, scoreSummary, toScoreDraft } from "../src/lib/score.ts";

const col = (id: string, name: string): Column => ({ id, tableId: "t", name, type: "text", config: { type: "text" }, position: 0 });
const columns = [col("e", "Employees"), col("t", "Title"), col("m", "Email")];

describe("lead scores", () => {
  it("turns the form into rules, or says what to fix", () => {
    const draft = toScoreDraft([
      { columnId: "e", op: "greater_than", value: "1,000", points: 30 },
      { columnId: "m", op: "is_empty", points: -10 },
    ]);
    expect(draft).toEqual([
      { columnId: "e", op: "greater_than", value: "1,000", points: "30" },
      { columnId: "m", op: "is_empty", value: "", points: "-10" },
    ]);
    expect(checkScore(draft)).toEqual({
      rules: [
        { columnId: "e", op: "greater_than", value: "1,000", points: 30 },
        { columnId: "m", op: "is_empty", points: -10 },
      ],
    });
    expect(checkScore([])).toEqual({ error: "Add at least one rule to score rows by." });
    expect(checkScore([{ columnId: "", op: "equals", value: "x", points: "5" }])).toEqual({ error: "Rule 1 of the score: pick a column." });
    expect(checkScore([{ columnId: "t", op: "contains", value: " ", points: "5" }])).toEqual({ error: "Rule 1 of the score: fill in a value." });
    expect(checkScore([{ columnId: "e", op: "less_than", value: "many", points: "5" }])).toEqual({ error: "Rule 1 of the score: “many” isn't a number." });
    for (const points of ["", "0", "ten", "20000"])
      expect(checkScore([{ columnId: "t", op: "not_empty", value: "", points }])).toEqual({ error: "Rule 1 of the score: points are a number from -10,000 to 10,000, not 0." });
    expect(checkScore([{ columnId: "t", op: "not_empty", value: "", points: "0.001" }])).toEqual({ error: "Rule 1 of the score: points have 2 decimals at most, like 2.5 or -0.25." });
    expect(checkScore([{ columnId: "t", op: "not_empty", value: "", points: "-0.25" }])).toEqual({ rules: [{ columnId: "t", op: "not_empty", points: -0.25 }] });
  });

  it("sums the rules up in one line", () => {
    expect(
      scoreSummary(
        [
          { columnId: "e", op: "greater_than", value: "1000", points: 30 },
          { columnId: "t", op: "contains", value: "VP", points: 20 },
          { columnId: "gone", op: "is_empty", points: -10.5 },
        ],
        columns,
      ),
    ).toBe("+30 if Employees > 1000 · +20 if Title contains “VP” · -10.5 if (deleted column) is empty");
  });

  it("checks 30 rules in well under a millisecond", async () => {
    const draft = Array.from({ length: 30 }, (_, i) => ({ columnId: "e", op: "greater_than" as const, value: String(i), points: "1" }));
    const { ms } = await fastest(() => {
      for (let i = 0; i < 100; i++) checkScore(draft);
    });
    expect(ms / 100).toBeLessThan(0.2);
  });
});
