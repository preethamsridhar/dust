import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { describeSaved, matchInputs, savedRequest, type SavedColumn } from "../src/lib/savedColumns.ts";

const columns = [
  { id: "c1", name: "first name" },
  { id: "c2", name: "Job title" },
  { id: "c3", name: "Website" },
];
const saved: SavedColumn = { id: "scol_1", name: "Opener", type: "ai", config: { type: "ai" }, needs: ["First name", "Title", "Website"], savedAt: "2026-12-30T10:00:00Z" };

describe("adding a saved column", () => {
  it("finds the columns it needs by name, case ignored", async () => {
    const { value, ms } = await fastest(() => matchInputs(saved.needs, columns));
    expect(ms).toBeLessThan(2);
    expect(value).toEqual({ "First name": "c1", Title: "", Website: "c3" });
  });

  it("asks for the ones it can't find, then sends what was picked", () => {
    expect(savedRequest(saved, { "First name": "c1", Title: "", Website: "c3" }, "")).toEqual({ ok: false, error: "Pick a column for Title." });
    expect(savedRequest(saved, { "First name": "c1", Title: "c2", Website: "c3" }, "  ")).toEqual({
      ok: true,
      name: "Opener",
      inputs: { "First name": "c1", Title: "c2", Website: "c3" },
    });
    expect(savedRequest(saved, { "First name": "c1", Title: "c2", Website: "c3" }, " My opener ")).toMatchObject({ ok: true, name: "My opener" });
  });

  it("says what it is and what it reads", () => {
    expect(describeSaved(saved)).toBe("AI · reads First name, Title, Website");
    expect(describeSaved({ ...saved, type: "enrich", needs: [] })).toBe("Enrichment");
  });
});
