import { describe, expect, it } from "vitest";
import type { Column, RunCondition } from "@dust/core";
import { fastest } from "../../../packages/core/test/timing.ts";
import { checkCondition, describeCondition, runStartToast, toDraft } from "../src/lib/condition.ts";

const col = (id: string, name: string): Column => ({ id, tableId: "t", name, type: "text", config: { type: "text" }, position: 0 });
const columns = [col("c1", "Employees"), col("c2", "Country"), col("c3", "Email")];

describe("run conditions", () => {
  it("says a condition the way a person would", () => {
    expect(
      describeCondition(
        { match: "all", rules: [{ columnId: "c1", op: "greater_than", value: "50" }, { columnId: "c3", op: "is_empty" }] },
        columns,
      ),
    ).toBe("Employees > 50 and Email is empty");
    expect(describeCondition({ match: "any", rules: [{ columnId: "c2", op: "equals", value: "France" }, { columnId: "gone", op: "not_empty" }] }, columns)).toBe(
      "Country is “France” or (deleted column) is not empty",
    );
  });

  it("turns the rules someone filled in into a condition, or says what's missing", () => {
    expect(checkCondition({ match: "all", rules: [] })).toEqual({ condition: undefined });
    expect(checkCondition({ match: "any", rules: [{ columnId: "c1", op: "greater_than", value: " 1,000 " }, { columnId: "c3", op: "is_empty", value: "leftover" }] })).toEqual({
      condition: { match: "any", rules: [{ columnId: "c1", op: "greater_than", value: "1,000" }, { columnId: "c3", op: "is_empty" }] },
    });
    expect(checkCondition({ match: "all", rules: [{ columnId: "", op: "equals", value: "x" }] })).toEqual({ error: "Rule 1 of the run condition: pick a column." });
    expect(checkCondition({ match: "all", rules: [{ columnId: "c2", op: "equals", value: "  " }] })).toEqual({ error: "Rule 1 of the run condition: fill in a value." });
    expect(checkCondition({ match: "all", rules: [{ columnId: "c2", op: "not_empty", value: "" }, { columnId: "c1", op: "less_than", value: "ten" }] })).toEqual({
      error: "Rule 2 of the run condition: “ten” isn't a number.",
    });
  });

  it("says what a run started, counting rows its condition skipped", () => {
    expect(runStartToast({ queued: 0, skipped: 0 }, "empty")).toBe("Nothing to run: every row already has a value.");
    expect(runStartToast({ queued: 0, skipped: 0 }, "errors")).toBe("No errors to retry.");
    expect(runStartToast({ queued: 0, skipped: 3 }, "all")).toBe("Nothing to run: no row matches the column's run condition (3 skipped).");
    expect(runStartToast({ queued: 0, skipped: 1 }, "empty")).toBe("Nothing to run: the rows left either have a value or don't match the run condition (1 skipped).");
    expect(runStartToast({ queued: 5, skipped: 0 }, "empty")).toBeNull();
    expect(runStartToast({ queued: 5, skipped: 2 }, "empty")).toBe("Running on 5 rows; 2 skipped by the run condition.");
    expect(runStartToast({ queued: 1, skipped: 0 }, "all", 8)).toBe("Running on 1 of the 8 visible rows.");
    expect(runStartToast({ queued: 1, skipped: 1 }, "all", 8)).toBe("Running on 1 of the 8 visible rows; 1 skipped by the run condition.");
  });

  it("reads a saved condition back into the form", () => {
    expect(toDraft(undefined)).toEqual({ match: "all", rules: [] });
    expect(toDraft({ match: "any", rules: [{ columnId: "c3", op: "is_empty" }] })).toEqual({ match: "any", rules: [{ columnId: "c3", op: "is_empty", value: "" }] });
  });

  it("describes and checks a full 10-rule condition in well under a millisecond", async () => {
    const draft = { match: "all" as const, rules: Array.from({ length: 10 }, (_, i) => ({ columnId: "c1", op: "greater_than" as const, value: String(i * 100) })) };
    const { ms } = await fastest(() => {
      for (let i = 0; i < 100; i++) describeCondition((checkCondition(draft) as { condition: RunCondition }).condition, columns);
    });
    expect(ms / 100, "ms per check + description").toBeLessThan(0.1);
  });
});
