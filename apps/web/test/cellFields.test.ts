import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { alsoFound } from "../src/lib/cellFields.ts";

const outputs = [
  { name: "first_name", label: "First name" },
  { name: "last_name", label: "Last name" },
  { name: "email", label: "Work email" },
  { name: "company_name", label: "Company name" },
];

describe("the rest of a provider's answer", () => {
  it("lists it in the recipe's order, without the value the column shows, fast", async () => {
    const fields = { company_name: "Acme", email: "jordan@acme.example", first_name: "Jordan", last_name: "Ellis", extra: "kept last" };
    const { value, ms } = await fastest(() => alsoFound(fields, outputs, "email"));
    expect(value).toEqual([
      { label: "First name", value: "Jordan" },
      { label: "Last name", value: "Ellis" },
      { label: "Company name", value: "Acme" },
      { label: "extra", value: "kept last" },
    ]);
    expect(ms).toBeLessThan(2);
    expect(alsoFound(undefined, outputs, "email")).toEqual([]);
  });
});
