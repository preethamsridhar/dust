import type { Row, TableEvent } from "@dust/core";
import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import type { Snapshot } from "../src/lib/api.ts";
import { LiveSnapshot } from "../src/lib/state.ts";

const row = (id: string): Row => ({ id, tableId: "t", position: 0, cells: {} });
const snap = (rows: string[], cells: Record<string, string> = {}): Snapshot => ({
  table: { id: "t", name: "T", createdAt: "" },
  columns: [],
  rows: rows.map((id) => ({ ...row(id), cells: Object.fromEntries(Object.entries(cells).filter(([k]) => k.startsWith(id + ":")).map(([k, v]) => [k.split(":")[1]!, { value: v, status: "done" as const }])) })),
  runs: {},
});
const cell = (rowId: string, columnId: string, value: string): TableEvent => ({ type: "cell", rowId, columnId, cell: { value, status: "done" } });
const value = (s: Snapshot, rowId: string, columnId: string) => s.rows.find((r) => r.id === rowId)?.cells[columnId]?.value ?? null;

describe("LiveSnapshot", () => {
  it("keeps cells that arrive while a fresh snapshot is on its way", async () => {
    const { value: got, ms } = await fastest(() => {
      const live = new LiveSnapshot();
      // A column was added: the snapshot is fetched again...
      live.begin();
      // ...its values arrive before the response does (which the server made before they existed).
      let current = live.events(snap(["r1"]), [cell("r1", "new", "Team A")]);
      const fetched = snap(["r1"]);
      current = live.end(fetched);
      // Afterwards, events apply as usual and aren't kept.
      current = live.events(current, [cell("r1", "other", "x")]);
      return { current, kept: live.end(snap(["r1"])) };
    });
    expect(ms).toBeLessThan(2);
    expect(value(got.current, "r1", "new")).toBe("Team A");
    expect(value(got.current, "r1", "other")).toBe("x");
    // With no fetch in flight, end() has nothing to replay.
    expect(value(got.kept, "r1", "new")).toBe(null);
  });

  it("replays onto rows the old snapshot didn't have, in order, across overlapping fetches", () => {
    const live = new LiveSnapshot();
    live.begin();
    live.begin();
    // r2 is new: the old snapshot can't hold its cell, the fetched one can.
    live.events(snap(["r1"]), [cell("r2", "c", "first"), cell("r2", "c", "second")]);
    const one = live.end(snap(["r1", "r2"]));
    expect(value(one, "r2", "c")).toBe("second");
    const two = live.end(snap(["r1", "r2"]));
    expect(value(two, "r2", "c")).toBe("second");
    // A failed fetch lets go too.
    live.begin();
    live.fail();
    expect(value(live.end(snap(["r2"])), "r2", "c")).toBe(null);
  });
});
