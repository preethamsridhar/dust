import { describe, expect, it } from "vitest";
import { evaluateFormula, extractDomain, renderTemplate, templateRefs } from "../src/template.ts";
import type { Column, Row } from "../src/types.ts";

const columns: Column[] = [
  { id: "c1", tableId: "t", name: "Full name", type: "text", config: { type: "text" }, position: 0 },
  { id: "c2", tableId: "t", name: "Website", type: "text", config: { type: "text" }, position: 1 },
];
const row: Row = {
  id: "r1",
  tableId: "t",
  position: 0,
  cells: { c1: { value: "  Ada  King Lovelace ", status: "idle" }, c2: { value: "https://www.Acme.io/about", status: "idle" } },
};

describe("renderTemplate", () => {
  it("fills placeholders case-insensitively and blanks unknown ones", () => {
    expect(renderTemplate("Hi {{ first }} at {{Company}} {{nope}}!", { First: "Ada", company: "Acme" })).toBe(
      "Hi Ada at Acme !",
    );
  });

  it("lists referenced columns once each", () => {
    expect(templateRefs("{{A}} {{ B }} {{A}}")).toEqual(["A", "B"]);
  });
});

describe("extractDomain", () => {
  it.each([
    ["https://www.acme.io/path?q=1", "acme.io"],
    ["ada@Mail.Acme.co.uk", "mail.acme.co.uk"],
    ["acme.com", "acme.com"],
    ["http://acme.com:8080", "acme.com"],
    ["not a domain", ""],
    ["", ""],
  ])("%s -> %s", (input, expected) => {
    expect(extractDomain(input)).toBe(expected);
  });
});

describe("evaluateFormula", () => {
  it("splits names and extracts domains from other columns", () => {
    expect(evaluateFormula({ op: "first_name", source: "c1" }, columns, row)).toBe("Ada");
    expect(evaluateFormula({ op: "last_name", source: "c1" }, columns, row)).toBe("Lovelace");
    expect(evaluateFormula({ op: "domain", source: "c2" }, columns, row)).toBe("acme.io");
    expect(evaluateFormula({ op: "template", template: "{{Full name}}|{{website}}" }, columns, row)).toBe(
      "Ada  King Lovelace |https://www.Acme.io/about",
    );
  });
});
