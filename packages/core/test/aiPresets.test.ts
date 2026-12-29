import { describe, expect, it } from "vitest";
import { AI_PRESETS, fillAiPreset } from "../src/aiPresets.ts";
import { templateRefs as promptPlaceholders } from "../src/template.ts";
import { fastest } from "./timing.ts";

const cols = (...names: string[]) => names.map((name, i) => ({ id: `c${i}`, name }));

describe("AI prompt presets", () => {
  it("cover categorise, summarise, personalise and more, each described", () => {
    expect(AI_PRESETS.map((p) => p.id)).toEqual(["summarise", "categorise", "personalise", "fit_score", "seniority", "extract"]);
    for (const p of AI_PRESETS) {
      expect(p.label.length, p.id).toBeGreaterThan(3);
      expect(p.description.length, p.id).toBeGreaterThan(20);
      expect(p.name.length, p.id).toBeGreaterThan(2);
    }
  });

  it("fills the table's own column names into the prompt", () => {
    const columns = cols("First name", "Job title", "Company name", "Website");
    const opener = AI_PRESETS.find((p) => p.id === "personalise")!;
    const prompt = fillAiPreset(opener, columns);
    expect(prompt).toContain("{{First name}}");
    expect(prompt).toContain("{{Job title}}");
    expect(prompt).toContain("{{Company name}}");
    expect(prompt).not.toMatch(/\{\{@/);
    // Every placeholder left is a real column, so the column validates as is.
    expect(promptPlaceholders(prompt).every((n) => columns.some((c) => c.name === n))).toBe(true);
  });

  it("uses the website when there's no company name, and a clear stand-in when nothing fits", () => {
    const summary = AI_PRESETS.find((p) => p.id === "summarise")!;
    expect(fillAiPreset(summary, cols("Email", "Company website"))).toContain("{{Company website}}");
    const seniority = AI_PRESETS.find((p) => p.id === "seniority")!;
    expect(fillAiPreset(seniority, cols("Email"))).toContain("{{Job title}}");
  });

  it("never takes Company name or Last name for a first name, nor a LinkedIn URL for a company", () => {
    const opener = AI_PRESETS.find((p) => p.id === "personalise")!;
    const prompt = fillAiPreset(opener, cols("Last name", "Company name", "LinkedIn URL"));
    expect(prompt).toContain("{{First name}}, {{Job title}} at {{Company name}}");
    const summary = AI_PRESETS.find((p) => p.id === "summarise")!;
    expect(fillAiPreset(summary, cols("LinkedIn URL"))).toContain("{{Company}}");
  });

  it("leaves what the user has to decide in <angle brackets>", () => {
    for (const id of ["categorise", "fit_score", "extract"]) {
      expect(fillAiPreset(AI_PRESETS.find((p) => p.id === id)!, cols("Company")), id).toMatch(/<[^>]+>/);
    }
  });

  it("fills every preset for a 200-column table quickly", async () => {
    const columns = cols(...Array.from({ length: 200 }, (_, i) => `Column ${i}`), "Company", "First name", "Title", "Description");
    const { value, ms } = await fastest(() => AI_PRESETS.map((p) => fillAiPreset(p, columns)));
    expect(value).toHaveLength(AI_PRESETS.length);
    expect(ms).toBeLessThan(10);
  });
});
