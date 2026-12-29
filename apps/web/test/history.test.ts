import type { CellRun } from "@dust/core";
import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { describeRun } from "../src/lib/history.ts";

const providers = [{ id: "hunter", name: "Hunter" }];
const run = (r: Partial<CellRun>): CellRun => ({ at: "2026-12-30T10:00:00.000Z", kind: "run", status: "done", value: "x", ...r });

describe("describeRun", () => {
  it("says what happened to the cell, by whom, how fast and at what cost", () => {
    expect(describeRun(run({ provider: "hunter", ms: 1234, credits: 1 }), providers)).toEqual({ title: "Run", by: "Hunter", detail: "1.2 s · 1 credit", tone: "green" });
    expect(describeRun(run({ kind: "refresh", provider: "claude", ms: 80 }), providers)).toEqual({ title: "Scheduled re-run", by: "Claude", detail: "80 ms", tone: "green" });
    expect(describeRun(run({ kind: "edit", provider: "manual" }), providers)).toEqual({ title: "Edited", by: "Typed by hand", detail: "", tone: "stone" });
    expect(describeRun(run({ status: "error", value: null, error: "rate limited", credits: 2 }), providers)).toEqual({ title: "Run failed", by: "", detail: "2 credits", tone: "red" });
    expect(describeRun(run({ status: "empty", value: null, ms: 5 }), providers)).toEqual({ title: "Run: nothing found", by: "", detail: "5 ms", tone: "stone" });
  });

  it("describes 20 runs in well under a millisecond each", async () => {
    const runs = Array.from({ length: 20 }, (_, i) => run({ provider: i % 2 ? "hunter" : "claude", ms: i * 100 }));
    const { ms } = await fastest(() => {
      for (let i = 0; i < 500; i++) runs.map((r) => describeRun(r, providers));
    });
    expect(ms / 500).toBeLessThan(0.5);
  });
});
