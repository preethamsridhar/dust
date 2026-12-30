import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { exportSummary, parseTarget, targetText } from "../src/lib/pgexport.ts";

const result = { name: "public.leads", rows: 250, inserted: 240, updated: 10, deleted: 0, columns: ["email"], ms: 412 };

describe("export to Postgres", () => {
  it("reads a target as table or schema.table, and says what is wrong with a bad one", () => {
    expect(parseTarget("leads")).toEqual({ schema: "public", table: "leads" });
    expect(parseTarget("  crm.leads_q3 ")).toEqual({ schema: "crm", table: "leads_q3" });
    expect(parseTarget("")).toEqual({ error: "Name the Postgres table, e.g. leads or crm.leads." });
    expect(parseTarget("Leads")).toEqual({ error: "Use lowercase letters, digits and _ (63 at most), starting with a letter: Leads won't do." });
    expect(parseTarget("a.b.c")).toEqual({ error: "Write a table, or schema.table." });
    expect(parseTarget("crm.1st")).toEqual({ error: "Use lowercase letters, digits and _ (63 at most), starting with a letter: 1st won't do." });
  });

  it("writes the target back the way it reads it", () => {
    expect(targetText({ schema: "public", table: "leads" })).toBe("leads");
    expect(targetText({ schema: "crm", table: "leads" })).toBe("crm.leads");
  });

  it("sums up an export", () => {
    expect(exportSummary(result)).toBe("Exported 250 rows to public.leads in 0.4 s: 240 new, 10 updated.");
    expect(exportSummary({ ...result, rows: 1, inserted: 0, updated: 1, deleted: 3, added: ["phone", "title"], ms: 1830 })).toBe(
      "Exported 1 row to public.leads in 1.8 s: 1 updated, 3 removed, new columns phone and title.",
    );
    expect(exportSummary({ ...result, rows: 0, inserted: 0, updated: 0, deleted: 2 })).toBe("Exported 0 rows to public.leads in 0.4 s: 2 removed.");
  });

  it("checks a target in a few microseconds (10,000 in under 25 ms)", async () => {
    const names = Array.from({ length: 10_000 }, (_, i) => (i % 2 ? `crm.table_${i}` : `Bad ${i}`));
    const { ms } = await fastest(() => names.forEach(parseTarget));
    expect(ms / 10_000, "ms per target checked").toBeLessThan(0.0025);
  });
});
