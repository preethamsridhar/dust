import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { WAREHOUSE_NAMES, refreshLine, type WarehouseRefresh } from "../src/lib/refresh.ts";

const now = new Date("2026-12-31T09:00:00Z");
const ref = (every: WarehouseRefresh["every"], minutes: number): WarehouseRefresh => ({
  source: "bigquery",
  query: "SELECT 1",
  key: "name",
  every,
  nextRunAt: every ? new Date(now.getTime() + minutes * 60_000).toISOString() : "",
});

describe("warehouse refresh", () => {
  it("says when the table refreshes next", async () => {
    const { value, ms } = await fastest(() => [ref("", 0), ref("daily", 300), ref("hourly", 59), ref("weekly", 3 * 24 * 60), ref("daily", -5)].map((r) => refreshLine(r, now)));
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      "Refreshes only when you ask.",
      "Refreshes daily: next in 5 hours.",
      "Refreshes every hour: next in 59 minutes.",
      "Refreshes weekly: next in 3 days.",
      "Refreshes daily: next in a minute or so.",
    ]);
  });

  it("knows every warehouse a table can be imported from, Databricks included", async () => {
    const dbx: WarehouseRefresh = { source: "databricks", query: "SELECT 1", key: "name", every: "", nextRunAt: "" };
    const { value, ms } = await fastest(() => [WAREHOUSE_NAMES[dbx.source], refreshLine(dbx, now), Object.keys(WAREHOUSE_NAMES)]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual(["Databricks", "Refreshes only when you ask.", ["postgres", "bigquery", "snowflake", "databricks"]]);
  });
});
