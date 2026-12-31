import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { runLine, taskBody, untilNext, type TaskDraft } from "../src/lib/tasks.ts";

const draft = (over: Partial<TaskDraft> = {}): TaskDraft => ({
  name: "Morning triage",
  instruction: "Qualify the new rows in Inbound.",
  every: "weekday",
  at: "09:00",
  day: 1,
  allowed: [],
  enabled: true,
  ...over,
});

describe("Scheduled agent tasks", () => {
  it("builds the request the server takes", async () => {
    const { value, ms } = await fastest(() => taskBody(draft({ name: "  Triage ", allowed: ["run_column"] })));
    expect(value).toEqual({
      name: "Triage",
      instruction: "Qualify the new rows in Inbound.",
      schedule: { every: "weekday", at: "09:00" },
      allowed: ["run_column"],
      enabled: true,
    });
    expect(ms).toBeLessThan(1);
    expect(taskBody(draft({ every: "week", day: 5 }))).toMatchObject({ schedule: { every: "week", at: "09:00", day: 5 } });
    // Every hour runs at a minute past: the hour typed is dropped.
    expect(taskBody(draft({ every: "hour", at: "14:15" }))).toMatchObject({ schedule: { every: "hour", at: "00:15" } });
  });

  it("says what to fix before saving", () => {
    expect(taskBody(draft({ name: " " }))).toEqual({ error: "Name the task." });
    expect(taskBody(draft({ instruction: "" }))).toEqual({ error: "Say what the task should do." });
    expect(taskBody(draft({ at: "" }))).toEqual({ error: "Pick a time." });
  });

  it("says when the next run is, and how the last one went", async () => {
    const now = Date.parse("2026-12-31T09:00:00Z");
    const { value, ms } = await fastest(() => [
      untilNext(now + 30 * 60_000, now),
      untilNext(now + 3 * 3600_000 + 60_000, now),
      untilNext(now + 50 * 3600_000, now),
      untilNext(now - 1000, now),
      untilNext(0, now),
    ]);
    expect(value).toEqual(["in 30 min", "in 3 h", "in 2 days", "due now", "paused"]);
    expect(ms).toBeLessThan(1);
    expect(runLine({ status: "done", summary: "Qualified 4 new rows.", startedAt: 0, finishedAt: 42_000 })).toBe("Qualified 4 new rows. (took 42 s)");
    expect(runLine({ status: "error", summary: "Add an Anthropic API key in Settings.", startedAt: 0, finishedAt: 100 })).toBe("Failed: Add an Anthropic API key in Settings.");
    expect(runLine({ status: "done", summary: "", startedAt: 0, finishedAt: 2_000 })).toBe("Finished without a report. (took 2 s)");
  });
});
