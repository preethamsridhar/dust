import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { describeChange, recentCount, timeAgo } from "../src/lib/signals.ts";

const NOW = Date.parse("2026-12-29T12:00:00.000Z");
const ago = (ms: number) => new Date(NOW - ms).toISOString();
const MIN = 60_000;

describe("signal formatting", () => {
  it("shows a change, or a value that appeared", () => {
    expect(describeChange("42", "58")).toBe("42 → 58");
    expect(describeChange("", "2026-10-01")).toBe("now 2026-10-01");
    expect(describeChange("a".repeat(200), "b")).toMatch(/^a{59}… → b$/);
  });

  it("says how long ago, in words", () => {
    expect(timeAgo(ago(20_000), NOW)).toBe("just now");
    expect(timeAgo(ago(5 * MIN), NOW)).toBe("5 min ago");
    expect(timeAgo(ago(3 * 60 * MIN), NOW)).toBe("3 h ago");
    expect(timeAgo(ago(2 * 24 * 60 * MIN), NOW)).toBe("2 days ago");
  });

  it("counts the last 7 days quickly", async () => {
    const items = Array.from({ length: 10_000 }, (_, i) => ({ at: ago(i * 2 * 60 * MIN) }));
    const { value, ms } = await fastest(() => recentCount(items, NOW));
    expect(value).toBe(84); // every 2 h for 7 days: 0..83
    expect(ms).toBeLessThan(20);
  });
});
