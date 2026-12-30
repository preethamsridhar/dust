import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { checkSheetLink, sheetExportToast } from "../src/lib/sheets.ts";

describe("Google Sheets", () => {
  it("checks a link before sending it, as the server would", () => {
    expect(checkSheetLink("https://docs.google.com/spreadsheets/d/1AbC_d-9/edit#gid=0")).toBeNull();
    expect(checkSheetLink("  https://docs.google.com/spreadsheets/u/1/d/1AbC/ ")).toBeNull();
    expect(checkSheetLink("1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789")).toBeNull();
    for (const bad of ["", "hello", "https://example.com/spreadsheets/d/x", "https://docs.google.com/document/d/abc/edit"]) {
      expect(checkSheetLink(bad)).toMatch(/Paste the Google Sheet's link/);
    }
  });

  it("says what an export did", () => {
    expect(sheetExportToast({ tab: "Leads", rows: 1, created: true })).toBe("Wrote 1 row to a new tab, Leads.");
    expect(sheetExportToast({ tab: "Leads", rows: 1200, created: false })).toBe("Wrote 1,200 rows to the tab Leads, replacing what was there.");
  });

  it("is instant", async () => {
    const { ms } = await fastest(() => {
      for (let i = 0; i < 1000; i++) checkSheetLink("https://docs.google.com/spreadsheets/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789/edit#gid=0");
    });
    expect(ms / 1000).toBeLessThan(0.05);
  });
});
