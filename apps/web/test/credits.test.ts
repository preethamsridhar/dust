import type { ColumnRunCredits } from "@dust/core";
import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { budgetLine, describeColumnRun, formatCredits, parseBudget, runToast, spendLine } from "../src/lib/credits.ts";

const providers = [
  { id: "hunter", name: "Hunter" },
  { id: "apollo", name: "Apollo" },
];

const run = (r: Partial<ColumnRunCredits>): ColumnRunCredits => ({
  id: "run_1",
  tableId: "tbl_1",
  columnId: "col_1",
  columnName: "Work email",
  kind: "run",
  status: "done",
  rows: 20,
  done: 20,
  credits: 14,
  byProvider: { hunter: 12, apollo: 2 },
  startedAt: "2026-12-30T10:00:00.000Z",
  finishedAt: "2026-12-30T10:00:04.200Z",
  ...r,
});

describe("credits", () => {
  it("counts credits in words, and lists providers biggest first", () => {
    expect(formatCredits(0)).toBe("0 credits");
    expect(formatCredits(1)).toBe("1 credit");
    expect(formatCredits(14)).toBe("14 credits");
    expect(formatCredits(0.1 + 0.2)).toBe("0.3 credits");
    expect(formatCredits(1234)).toBe("1,234 credits");
    expect(spendLine({ apollo: 2, hunter: 12, pdl: 2 }, providers)).toBe("Hunter 12, Apollo 2, pdl 2");
    expect(spendLine({}, providers)).toBe("");
  });

  it("says what a run spent when it ends, and nothing when it spent nothing", () => {
    expect(runToast("Work email", 14, { hunter: 12, apollo: 2 }, providers)).toBe("Work email: this run used 14 credits (Hunter 12, Apollo 2)");
    expect(runToast("Work email", 1, { hunter: 1 }, providers)).toBe("Work email: this run used 1 credit (Hunter)");
    expect(runToast("Work email", 0, undefined, providers)).toBeNull();
    // A run that reached the column's budget says so, even when this run itself spent little.
    expect(runToast("Work email", 2, { hunter: 2 }, providers, { budget: 50, stopped: "budget" })).toBe(
      "Work email stopped at its 50-credit budget (this run used 2 credits, Hunter). Raise the budget to fill the other rows.",
    );
    expect(runToast("Work email", 0, undefined, providers, { budget: 50, stopped: "budget" })).toBe("Work email stopped at its 50-credit budget. Raise the budget to fill the other rows.");
  });

  it("describes a run for the credits list", () => {
    expect(describeColumnRun(run({}), providers)).toEqual({ title: "Work email", kind: "Run · 20 rows", spent: "14 credits", by: "Hunter 12, Apollo 2", tone: "stone" });
    expect(describeColumnRun(run({ kind: "refresh", rows: 1, credits: 0, byProvider: {} }), providers)).toEqual({ title: "Work email", kind: "Scheduled re-run · 1 row", spent: "0 credits", by: "", tone: "stone" });
    expect(describeColumnRun(run({ status: "stopped", done: 7 }), providers)).toMatchObject({ kind: "Run · stopped after 7 of 20 rows", tone: "amber" });
    expect(describeColumnRun(run({ status: "running", done: 3, finishedAt: undefined }), providers)).toMatchObject({ kind: "Run · running, 3 of 20 rows", tone: "accent" });
    expect(describeColumnRun(run({ status: "budget", done: 9 }), providers)).toMatchObject({ kind: "Run · stopped at the budget after 9 of 20 rows", tone: "amber" });
  });

  it("shows a column's spend against its budget, and reads a budget typed in", () => {
    expect(budgetLine(12, 50)).toBe("12 of 50 credits spent");
    expect(budgetLine(50, 50)).toBe("50 of 50 credits spent: budget reached");
    expect(budgetLine(3, undefined)).toBe("3 credits spent so far");
    expect(parseBudget("50")).toEqual({ budget: 50 });
    expect(parseBudget(" 1,500 ")).toEqual({ budget: 1500 });
    expect(parseBudget("")).toEqual({ budget: undefined });
    expect(parseBudget("0")).toEqual({ error: "Enter a number of credits above 0, up to 1,000,000." });
    expect(parseBudget("lots")).toEqual({ error: "Enter a number of credits above 0, up to 1,000,000." });
    expect(parseBudget("2000000")).toEqual({ error: "Enter a number of credits above 0, up to 1,000,000." });
  });

  it("describes 200 runs in well under a millisecond each", async () => {
    const runs = Array.from({ length: 200 }, (_, i) => run({ id: `run_${i}`, credits: i, byProvider: { hunter: i } }));
    const { ms } = await fastest(() => {
      for (let i = 0; i < 20; i++) runs.map((r) => describeColumnRun(r, providers));
    });
    expect(ms / (20 * 200)).toBeLessThan(0.05);
  });
});
