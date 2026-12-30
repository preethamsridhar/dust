import { describe, expect, it } from "vitest";
import { WEBHOOK_MAX_ROWS, webhookRows } from "../src/webhook.ts";
import { fastest } from "./timing.ts";

describe("webhookRows", () => {
  it("takes one object, an array, or { rows: [...] }", () => {
    expect(webhookRows({ Name: "Ada" })).toEqual([{ Name: "Ada" }]);
    expect(webhookRows([{ Name: "Ada" }, { Name: "Grace" }])).toEqual([{ Name: "Ada" }, { Name: "Grace" }]);
    expect(webhookRows({ rows: [{ Name: "Ada" }] })).toEqual([{ Name: "Ada" }]);
  });

  it("flattens nested objects into dotted names and turns values into text", () => {
    expect(
      webhookRows({
        email: "ada@acme.example",
        company: { name: "Acme", domain: "acme.example", size: { min: 51, max: 200 } },
        score: 87.5,
        vip: true,
        tags: ["a", "b"],
        empty: null,
      }),
    ).toEqual([
      {
        email: "ada@acme.example",
        "company.name": "Acme",
        "company.domain": "acme.example",
        "company.size.min": "51",
        "company.size.max": "200",
        score: "87.5",
        vip: "true",
        tags: '["a","b"]',
        empty: "",
      },
    ]);
  });

  it("stops flattening three levels down and keeps the rest as JSON", () => {
    expect(webhookRows({ a: { b: { c: { d: { e: 1 } } } } })).toEqual([{ "a.b.c": '{"d":{"e":1}}' }]);
  });

  it("refuses what it can't turn into rows", () => {
    expect(() => webhookRows("hello")).toThrow(/JSON object/);
    expect(() => webhookRows([1, 2])).toThrow(/row 1/);
    expect(() => webhookRows([])).toThrow(/no rows/);
    expect(() => webhookRows(Array.from({ length: WEBHOOK_MAX_ROWS + 1 }, () => ({ a: 1 })))).toThrow(/1,000/);
    expect(() => webhookRows({ ["x".repeat(101)]: 1 })).toThrow(/too long/);
  });

  // 20,000 nested fields: a few ms locally, up to ~32 ms on a shared 2-core CI runner. Anything
  // worse than linear would take seconds, which this still catches.
  it("turns 1,000 rows of 20 fields into rows in under 60 ms", async () => {
    const rows = Array.from({ length: 1000 }, (_, i) => Object.fromEntries(Array.from({ length: 20 }, (_, j) => [`f${j}`, { v: `${i}-${j}` }])));
    const { value, ms } = await fastest(() => webhookRows(rows), 7);
    expect(value).toHaveLength(1000);
    expect(ms).toBeLessThan(60);
  });
});
