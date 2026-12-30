import { describe, expect, it } from "vitest";
import type { Column } from "@dust/core";
import { fastest } from "../../../packages/core/test/timing.ts";
import { guessDupColumns, mergeToast, previewLine } from "../src/lib/dedupe.ts";

const col = (id: string, name: string): Column => ({ id, tableId: "t", name, type: "text", config: { type: "text" }, position: 0 });

describe("duplicates", () => {
  it("guesses what identifies a duplicate: an email, else a domain or website, else a name", () => {
    expect(guessDupColumns([col("a", "First name"), col("b", "Work email"), col("c", "Website")])).toEqual(["b"]);
    expect(guessDupColumns([col("a", "Company"), col("c", "Company domain")])).toEqual(["c"]);
    expect(guessDupColumns([col("a", "First name"), col("b", "Last name"), col("c", "Company")])).toEqual(["a", "b"]);
    expect(guessDupColumns([col("a", "Full name"), col("c", "Notes")])).toEqual(["a"]);
    expect(guessDupColumns([col("x", "Notes")])).toEqual([]);
  });

  it("says what a merge would do", () => {
    expect(previewLine({ duplicates: 0, groups: [] })).toBe("No duplicates: every row is different in these columns.");
    expect(previewLine({ duplicates: 1, groups: [{ rows: ["a", "b"], keep: "a", fills: 2, conflicts: [] }] })).toBe(
      "1 duplicate row in 1 group. Merging keeps the first row of each group, fills 2 of its empty cells from the others and deletes them.",
    );
    expect(
      previewLine({
        duplicates: 3,
        more: 10,
        groups: [{ rows: ["a", "b", "c"], keep: "a", fills: 0, conflicts: [{ rowId: "b", columnId: "x", kept: "1", dropped: "2" }] }],
      }),
    ).toBe("3 duplicate rows in 11 groups. Merging keeps the first row of each group and deletes the others; 1 value in conflict is dropped (shown below).");
  });

  it("sums up a merge", () => {
    expect(mergeToast({ groups: 2, removed: 3, filled: 4, conflicts: 0 })).toBe("Merged 2 groups: 3 rows removed, 4 cells filled.");
    expect(mergeToast({ groups: 1, removed: 1, filled: 0, conflicts: 2 })).toBe("Merged 1 group: 1 row removed, 2 values in conflict dropped.");
    expect(mergeToast({ groups: 0, removed: 0, filled: 0, conflicts: 0 })).toBe("Nothing to merge: the rows changed meanwhile.");
  });

  it("guesses among 200 columns in well under a millisecond", async () => {
    const cols = Array.from({ length: 200 }, (_, i) => col(`c${i}`, `Field ${i}`));
    const { ms } = await fastest(() => {
      for (let i = 0; i < 100; i++) guessDupColumns(cols);
    });
    expect(ms / 100).toBeLessThan(0.2);
  });
});
