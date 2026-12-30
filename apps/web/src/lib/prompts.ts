import type { PromptVersion } from "@dust/core";

/** Which prompt version filled an AI cell, and whether the column has moved on since. */
export function cellPromptNote(version: number | undefined, current: number | undefined): { text: string; stale: boolean } | null {
  if (!version) return null;
  if (current === undefined) return { text: `Filled with prompt v${version}`, stale: false };
  if (version === current) return { text: `Filled with the current prompt (v${version})`, stale: false };
  return { text: `Filled with prompt v${version}; the column is on v${current} now. Run it again to use the new prompt.`, stale: true };
}

/** What a version changed from the one before it, in a few words. */
export function promptChanges(v: PromptVersion, before: PromptVersion | undefined): string {
  if (!before) return "first version";
  if (v.restoredFrom) return `restored from v${v.restoredFrom}`;
  const parts: string[] = [];
  if (v.prompt !== before.prompt) parts.push("prompt changed");
  if (v.webSearch !== before.webSearch) parts.push(v.webSearch ? "web search on" : "web search off");
  if ((v.model ?? "") !== (before.model ?? "")) parts.push(v.model ? `model ${v.model}` : "default model");
  if ((v.effort ?? "") !== (before.effort ?? "")) parts.push(v.effort ? `effort ${v.effort}` : "default effort");
  return parts.join(", ");
}

/** A version's settings besides the prompt, as short labels. */
export function versionSettings(v: PromptVersion): string[] {
  const out = [v.model ?? "default model", v.webSearch ? "web search" : "no web search"];
  if (v.effort) out.push(`${v.effort} effort`);
  return out;
}

/** The toast after restoring version `from`, which is now version `now`. */
export function restoreToast(column: string, from: number, now: number): string {
  if (from === now) return `${column} already uses that prompt.`;
  return `${column}: prompt v${from} restored as v${now}. Run the column again to fill cells with it.`;
}
