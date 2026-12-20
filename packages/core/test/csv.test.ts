import { describe, expect, it } from "vitest";
import { parseCsv, sniffDelimiter, toCsv } from "../src/csv.ts";

describe("parseCsv", () => {
  it("parses quoted fields with commas, quotes and newlines", () => {
    const text = 'name,note\r\n"Acme, Inc","said ""hi""\nthere"\r\nBeta,plain\r\n';
    expect(parseCsv(text)).toEqual([
      ["name", "note"],
      ["Acme, Inc", 'said "hi"\nthere'],
      ["Beta", "plain"],
    ]);
  });

  it("strips a BOM, accepts LF and skips blank lines", () => {
    expect(parseCsv("﻿a,b\n1,2\n\n")).toEqual([
      ["a", "b"],
      ["1", "2"],
    ]);
  });

  it("keeps empty trailing fields", () => {
    expect(parseCsv("a,b,c\n1,,\n")).toEqual([
      ["a", "b", "c"],
      ["1", "", ""],
    ]);
  });

  it("uses a custom delimiter", () => {
    expect(parseCsv("a;b\n1;2", ";")).toEqual([
      ["a", "b"],
      ["1", "2"],
    ]);
  });
});

describe("sniffDelimiter", () => {
  it("picks the most frequent separator on the first line", () => {
    expect(sniffDelimiter("a;b;c\n1;2;3")).toBe(";");
    expect(sniffDelimiter("a\tb\n")).toBe("\t");
    expect(sniffDelimiter("single")).toBe(",");
  });
});

describe("toCsv", () => {
  it("round-trips through parseCsv", () => {
    const rows = [
      ["name", "note"],
      ["Acme, Inc", 'a "quote"\nnewline'],
    ];
    expect(parseCsv(toCsv(rows))).toEqual(rows);
  });

  it("neutralises spreadsheet formulas and writes nulls as empty", () => {
    expect(toCsv([["=HYPERLINK(1)", null, "-5"]])).toBe("'=HYPERLINK(1),,'-5\r\n");
  });
});
