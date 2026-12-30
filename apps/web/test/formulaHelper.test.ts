import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { formFromSuggestion, previewLine } from "../src/lib/formulaHelper.ts";

describe("the formula helper", () => {
  it("turns a suggested formula into the dialog's fields", () => {
    expect(formFromSuggestion({ type: "formula", op: "domain", source: "c1" })).toEqual({ op: "domain", source: "c1", template: "", rules: [] });
    expect(formFromSuggestion({ type: "formula", op: "template", template: "{{A}} {{B}}" })).toEqual({ op: "template", source: "", template: "{{A}} {{B}}", rules: [] });
    expect(formFromSuggestion({ type: "formula", op: "score", rules: [{ columnId: "c2", op: "is_empty", points: -5 }] })).toEqual({
      op: "score",
      source: "",
      template: "",
      rules: [{ columnId: "c2", op: "is_empty", value: "", points: "-5" }],
    });
  });

  it("says what it gives on the first rows", () => {
    expect(previewLine([{ rowId: "a", value: "acme.io" }, { rowId: "b", value: "" }, { rowId: "c", value: "beta.dev" }])).toBe("acme.io · (empty) · beta.dev");
    expect(previewLine([])).toBe("No rows yet to try it on.");
  });

  it("is instant", async () => {
    const { ms } = await fastest(() => {
      for (let i = 0; i < 1000; i++) formFromSuggestion({ type: "formula", op: "score", rules: [{ columnId: "c", op: "equals", value: "x", points: 1 }] });
    });
    expect(ms / 1000).toBeLessThan(0.05);
  });
});
