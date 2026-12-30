import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import type { Row } from "@dust/core";
import { countProposals, proposalsText } from "../src/lib/proposals.ts";

const row = (id: string, cells: Row["cells"]): Row =>
  ({ id, tableId: "t", position: 0, cells }) as Row;

describe("proposed changes", () => {
  it("counts the cells waiting for approval, fast on a big table", async () => {
    const rows = Array.from({ length: 20000 }, (_, i) =>
      row(`r${i}`, {
        news: {
          value: "old",
          status: "done",
          meta:
            i % 4 === 0
              ? { proposal: { value: "new", at: "2026-12-30T00:00:00Z" } }
              : {},
        },
        plain: { value: "x", status: "done" },
      }),
    );
    const { value, ms } = await fastest(() => countProposals(rows));
    expect(value).toBe(5000);
    expect(ms).toBeLessThan(10);
  });

  it("says how many there are", () => {
    expect(proposalsText(0)).toBe("");
    expect(proposalsText(1)).toBe("1 change to review");
    expect(proposalsText(1234)).toBe("1,234 changes to review");
  });
});
