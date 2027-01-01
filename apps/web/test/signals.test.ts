import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { buildSignal, championChoice, describeChange, recentCount, timeAgo, tracksChampions } from "../src/lib/signals.ts";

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
    // Server times, and one in another format, still count.
    expect(recentCount([{ at: "2026-12-31T00:00:00+00:00" }, { at: ago(8 * 24 * 60 * MIN) }], NOW)).toBe(1);
    expect(ms).toBeLessThan(5);
  });
});

describe("champion tracking", () => {
  it("is offered only on a job-change column", async () => {
    const { value, ms } = await fastest(() => [
      tracksChampions({ kind: "enrich", recipe: "person_profile", output: "company_name" }),
      tracksChampions({ kind: "enrich", recipe: "person_profile", output: "title" }),
      tracksChampions({ kind: "ai" }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([true, false, false]);
  });

  it("shows a deleted target table as this table, where the server then adds them", async () => {
    const { value, ms } = await fastest(() => [
      championChoice(undefined, "t1", ["t1", "t2"]),
      championChoice({}, "t1", ["t1", "t2"]),
      championChoice({ table: "t2" }, "t1", ["t1", "t2"]),
      championChoice({ table: "gone" }, "t1", ["t1", "t2"]),
      championChoice({ table: "t1" }, "t1", ["t1"]),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual(["", "same", "t2", "same", "same"]);
  });

  it("builds the signal rule with the champion target, or without it", async () => {
    const { value, ms } = await fastest(() => [
      buildSignal({ when: "changed", pct: "", champions: "same" }),
      buildSignal({ when: "changed", pct: "", champions: "tbl_2" }),
      buildSignal({ when: "changed", pct: "", champions: "" }),
      buildSignal({ when: "increased", pct: "10", champions: "same" }),
      buildSignal({ when: "", pct: "", champions: "same" }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      { when: "changed", champions: {} },
      { when: "changed", champions: { table: "tbl_2" } },
      { when: "changed" },
      // A number going up is not a move: no champions.
      { when: "increased", minChangePct: 10 },
      undefined,
    ]);
  });
});
