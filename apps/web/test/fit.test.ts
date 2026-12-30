import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { fitSize } from "../src/lib/fit.ts";

const rect = (left: number, top: number, right: number, bottom: number) => ({ left, top, right, bottom });

describe("fitSize", () => {
  it("limits a popover to the room left in the panel, never below a usable minimum", async () => {
    const panel = rect(248, 8, 1092, 692);
    const { value, ms } = await fastest(() => [
      fitSize(panel, rect(580, 114, 1124, 823)), // past the bottom and the right
      fitSize(panel, rect(300, 114, 600, 300)), // fits: room to the panel's edges
      fitSize(panel, rect(300, 660, 600, 900)), // opened near the bottom: still usable
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      { maxHeight: 570, maxWidth: 504 },
      { maxHeight: 570, maxWidth: 784 },
      { maxHeight: 160, maxWidth: 784 },
    ]);
  });
});
