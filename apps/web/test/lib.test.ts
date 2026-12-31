import type { Row } from "@dust/core";
import { describe, expect, it } from "vitest";
import type { Snapshot } from "../src/lib/api.ts";
import { createSseParser } from "../src/lib/sse.ts";
import { applyEvents, guessColumn } from "../src/lib/state.ts";

describe("createSseParser", () => {
  it("handles messages split across chunks, CRLF, comments and multi-line data", () => {
    const parse = createSseParser();
    expect(parse("event: events\ndata: [1")).toEqual([]);
    expect(parse(",2]\n\n: keep-alive\n\nevent: ping\r\ndata: a\r\ndata: b\r\n\r\n")).toEqual([
      { event: "events", data: "[1,2]" },
      { event: "ping", data: "a\nb" },
    ]);
  });
});

const row = (id: string): Row => ({ id, tableId: "t", position: 0, cells: {} });
const snap = (): Snapshot => ({
  table: { id: "t", name: "T", createdAt: "" },
  columns: [],
  rows: [row("r1"), row("r2")],
  runs: {},
});

describe("applyEvents", () => {
  it("applies cell and run events without mutating the old snapshot", () => {
    const before = snap();
    const after = applyEvents(before, [
      { type: "cell", rowId: "r2", columnId: "c", cell: { value: "x", status: "done" } },
      { type: "cell", rowId: "gone", columnId: "c", cell: { value: "y", status: "done" } },
      { type: "run", columnId: "c", done: 1, total: 2, running: true },
    ]);
    expect(after.rows[1]!.cells.c?.value).toBe("x");
    expect(after.rows[0]).toBe(before.rows[0]); // untouched rows keep identity, so they don't re-render
    expect(before.rows[1]!.cells.c).toBeUndefined();
    expect(after.runs.c).toEqual({ running: true, done: 1, total: 2 });
  });

  it("keeps what a run has spent so far, and drops it when a run spends nothing", () => {
    const s = applyEvents(snap(), [{ type: "run", columnId: "c", done: 3, total: 9, running: true, runId: "run_1", credits: 2, byProvider: { hunter: 2 } }]);
    expect(s.runs.c).toEqual({ running: true, done: 3, total: 9, credits: 2, byProvider: { hunter: 2 } });
    const free = applyEvents(snap(), [{ type: "run", columnId: "c", done: 1, total: 9, running: true, runId: "run_2", credits: 0 }]);
    expect(free.runs.c).toEqual({ running: true, done: 1, total: 9 });
  });

  it("ignores reload events (the app refetches instead)", () => {
    const s = snap();
    const out = applyEvents(s, [{ type: "reload", reason: "column added" }]);
    expect(out.runs).toEqual({});
    expect(out.rows).toBe(s.rows);
  });

  it("returns the same object when there's nothing to apply", () => {
    const s = snap();
    expect(applyEvents(s, [])).toBe(s);
  });

  it("applies 2,000 cell updates in a few milliseconds", () => {
    const s: Snapshot = { ...snap(), rows: Array.from({ length: 2000 }, (_, i) => row(`r${i}`)) };
    const events = s.rows.map((r) => ({ type: "cell" as const, rowId: r.id, columnId: "c", cell: { value: "v", status: "done" as const } }));
    const t0 = performance.now();
    const out = applyEvents(s, events);
    expect(performance.now() - t0).toBeLessThan(50);
    expect(out.rows.every((r) => r.cells.c?.value === "v")).toBe(true);
  });
});

describe("guessColumn", () => {
  const cols = [
    { id: "1", name: "First Name" },
    { id: "2", name: "Surname" },
    { id: "3", name: "Company Website" },
    { id: "4", name: "Domain" },
  ];
  it("maps common header names to recipe inputs", () => {
    expect(guessColumn("first_name", cols)).toBe("1");
    expect(guessColumn("last_name", cols)).toBe("2");
    expect(guessColumn("domain", cols)).toBe("4"); // an exact "Domain" beats "Company Website"
    expect(guessColumn("email", cols)).toBeUndefined();
  });
  it("finds a company name and a Companies House number, never the company domain", async () => {
    const { fastest } = await import("../../../packages/core/test/timing.ts");
    const pick = (input: string, ...names: string[]) => guessColumn(input, names.map((name, i) => ({ id: String(i), name })));
    const { value, ms } = await fastest(() => [
      pick("company_name", "Company domain", "Company"),
      pick("company_name", "Company domain", "Organisation"),
      pick("company_name", "Company domain"),
      pick("company_name", "Company Name (legal)"),
      pick("company_number", "Company", "Companies House number"),
      pick("company_number", "Company", "CRN"),
      pick("company_number", "Company", "Registration number"),
    ]);
    expect(value).toEqual(["1", "1", undefined, "0", "1", "1", "1"]);
    expect(ms).toBeLessThan(2);
  });
  it("finds an email hash column, never the plain email", async () => {
    const { fastest } = await import("../../../packages/core/test/timing.ts");
    const pick = (...names: string[]) => guessColumn("email_hash", names.map((name, i) => ({ id: String(i), name })));
    const { value, ms } = await fastest(() => [pick("Email", "Email hash"), pick("Email", "hashed_email"), pick("email_sha256"), pick("Email", "SHA256 hash"), pick("Email", "Company")]);
    expect(value).toEqual(["1", "1", "0", "1", undefined]);
    expect(ms).toBeLessThan(2);
  });
});
