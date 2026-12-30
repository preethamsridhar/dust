import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { parseSFTarget, sfTargetText, snowflakeGrantSQL, snowflakeUser } from "../src/lib/sfexport.ts";

describe("Snowflake export targets", () => {
  it("reads table, schema.table and database.schema.table, upper-casing names", async () => {
    const { value, ms } = await fastest(() => [parseSFTarget("leads"), parseSFTarget("sales.leads"), parseSFTarget(" analytics.sales.leads_q1 ")]);
    expect(value).toEqual([
      { schema: "DUST", table: "LEADS" },
      { schema: "SALES", table: "LEADS" },
      { database: "ANALYTICS", schema: "SALES", table: "LEADS_Q1" },
    ]);
    expect(ms).toBeLessThan(5);
  });

  it("says what's wrong with a name", () => {
    expect(parseSFTarget("")).toEqual({ error: "Name the Snowflake table, e.g. SALES.LEADS." });
    expect(parseSFTarget("a.b.c.d")).toEqual({ error: "Write schema.table, or database.schema.table." });
    expect(parseSFTarget("sales.my-leads")).toEqual({ error: "Use letters, digits and _ in Snowflake names, starting with a letter or _: my-leads won't do." });
    expect(parseSFTarget("sales.1leads")).toHaveProperty("error");
  });

  it("writes a target back as it would be typed", () => {
    expect(sfTargetText({ schema: "SALES", table: "LEADS" })).toBe("SALES.LEADS");
    expect(sfTargetText({ database: "ANALYTICS", schema: "SALES", table: "LEADS" })).toBe("ANALYTICS.SALES.LEADS");
  });

  it("writes the statement that lets the user sign in with the key", () => {
    expect(snowflakeGrantSQL("dust_export", "MIIBIjAN")).toBe("ALTER USER DUST_EXPORT SET RSA_PUBLIC_KEY='MIIBIjAN';");
    expect(snowflakeGrantSQL("dust@acme.example", "MIIB")).toBe(`ALTER USER "dust@acme.example" SET RSA_PUBLIC_KEY='MIIB';`);
    expect(snowflakeUser("dust@acme.example@acme-analytics/ANALYTICS")).toBe("dust@acme.example");
    expect(snowflakeUser(undefined)).toBe("USER");
  });
});
