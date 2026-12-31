import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { dbxTargetText, parseDBXTarget } from "../src/lib/dbxexport.ts";

describe("Databricks export targets", () => {
  it("reads table, schema.table and catalog.schema.table, lower-casing names", async () => {
    const { value, ms } = await fastest(() => [parseDBXTarget("Leads"), parseDBXTarget("sales.leads"), parseDBXTarget(" Main.Sales.Leads_Q1 ")]);
    expect(value).toEqual([
      { schema: "dust", table: "leads" },
      { schema: "sales", table: "leads" },
      { catalog: "main", schema: "sales", table: "leads_q1" },
    ]);
    expect(ms).toBeLessThan(5);
  });

  it("says what's wrong with a name", () => {
    expect(parseDBXTarget("")).toEqual({ error: "Name the Databricks table, e.g. sales.leads." });
    expect(parseDBXTarget("a.b.c.d")).toEqual({ error: "Write schema.table, or catalog.schema.table." });
    expect(parseDBXTarget("sales.my-leads")).toEqual({ error: "Use letters, digits and _ in Databricks names, starting with a letter or _: my-leads won't do." });
    expect(parseDBXTarget("sales.le$ds")).toHaveProperty("error");
  });

  it("writes a target back as it would be typed", () => {
    expect(dbxTargetText({ schema: "sales", table: "leads" })).toBe("sales.leads");
    expect(dbxTargetText({ catalog: "main", schema: "sales", table: "leads" })).toBe("main.sales.leads");
  });
});
