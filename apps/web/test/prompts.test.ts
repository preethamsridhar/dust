import type { PromptVersion } from "@dust/core";
import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { cellPromptNote, promptChanges, restoreToast, versionSettings } from "../src/lib/prompts.ts";

const v = (p: Partial<PromptVersion>): PromptVersion => ({
  version: 1,
  prompt: "Funding of {{Company}}",
  webSearch: false,
  createdAt: "2026-12-30T10:00:00.000Z",
  ...p,
});

describe("prompt versions", () => {
  it("says which prompt filled a cell, and whether the column has moved on", () => {
    expect(cellPromptNote(undefined, 3)).toBeNull();
    expect(cellPromptNote(3, 3)).toEqual({ text: "Filled with the current prompt (v3)", stale: false });
    expect(cellPromptNote(2, 3)).toEqual({ text: "Filled with prompt v2; the column is on v3 now. Run it again to use the new prompt.", stale: true });
    // The versions haven't loaded yet: just the version.
    expect(cellPromptNote(2, undefined)).toEqual({ text: "Filled with prompt v2", stale: false });
  });

  it("names what changed from one version to the one before it", () => {
    const old = v({ version: 1 });
    expect(promptChanges(v({ version: 2, prompt: "Latest round of {{Company}}" }), old)).toBe("prompt changed");
    expect(promptChanges(v({ version: 2, webSearch: true, effort: "low" }), old)).toBe("web search on, effort low");
    expect(promptChanges(v({ version: 2, model: "claude-sonnet-5-5", prompt: "x" }), old)).toBe("prompt changed, model claude-sonnet-5-5");
    expect(promptChanges(old, v({ version: 0, model: "claude-sonnet-5-5", webSearch: true, effort: "high" }))).toBe("web search off, default model, default effort");
    expect(promptChanges(old, undefined)).toBe("first version");
    expect(promptChanges(v({ version: 4, restoredFrom: 1 }), v({ version: 3, prompt: "y" }))).toBe("restored from v1");
  });

  it("lists a version's settings", () => {
    expect(versionSettings(v({}))).toEqual(["default model", "no web search"]);
    expect(versionSettings(v({ model: "claude-sonnet-5-5", webSearch: true, effort: "high" }))).toEqual(["claude-sonnet-5-5", "web search", "high effort"]);
  });

  it("tells what a restore did", () => {
    expect(restoreToast("Funding", 1, 4)).toBe("Funding: prompt v1 restored as v4. Run the column again to fill cells with it.");
    expect(restoreToast("Funding", 4, 4)).toBe("Funding already uses that prompt.");
  });

  it("describes 100 versions in well under a millisecond each", async () => {
    const versions = Array.from({ length: 100 }, (_, i) => v({ version: 100 - i, prompt: `Prompt ${i % 3}`, webSearch: i % 2 === 0 }));
    const { ms } = await fastest(() => {
      for (let n = 0; n < 20; n++) versions.forEach((x, i) => promptChanges(x, versions[i + 1]));
    });
    expect(ms / (20 * 100)).toBeLessThan(0.02);
  });
});
