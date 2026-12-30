import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { bqTargetText, parseBQTarget } from "../src/lib/bqexport.ts";

describe("export to BigQuery", () => {
  it("reads a target as table, dataset.table or project.dataset.table, and says what is wrong with a bad one", () => {
    expect(parseBQTarget("leads")).toEqual({ dataset: "dust", table: "leads" });
    expect(parseBQTarget(" sales.Leads_Q3 ")).toEqual({ dataset: "sales", table: "Leads_Q3" });
    expect(parseBQTarget("my-proj-1.sales.leads")).toEqual({ project: "my-proj-1", dataset: "sales", table: "leads" });
    expect(parseBQTarget("")).toEqual({ error: "Name the BigQuery table, e.g. sales.leads." });
    expect(parseBQTarget("a.b.c.d")).toEqual({ error: "Write dataset.table, or project.dataset.table." });
    expect(parseBQTarget("sales.my leads")).toEqual({ error: "Use letters, digits and _ in dataset and table names: my leads won't do." });
    expect(parseBQTarget("My_Proj.sales.leads")).toEqual({ error: "A project ID is 6 to 30 lowercase letters, digits and hyphens, starting with a letter: My_Proj won't do." });
  });

  it("writes the target back the way it reads it", () => {
    expect(bqTargetText({ dataset: "sales", table: "leads" })).toBe("sales.leads");
    expect(bqTargetText({ project: "my-proj-1", dataset: "sales", table: "leads" })).toBe("my-proj-1.sales.leads");
  });

  it("checks a target in a few microseconds (10,000 in under 25 ms)", async () => {
    const names = Array.from({ length: 10_000 }, (_, i) => (i % 2 ? `sales.table_${i}` : `bad name ${i}`));
    const { ms } = await fastest(() => names.forEach(parseBQTarget));
    expect(ms / 10_000, "ms per target checked").toBeLessThan(0.0025);
  });
});
