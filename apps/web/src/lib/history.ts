// A cell's run history, in words, for the cell panel.
import type { CellRun } from "@dust/core";
import { sourceName } from "./source.ts";

const KIND = { run: "Run", refresh: "Scheduled re-run", edit: "Edited" } as const;

export interface RunLine {
  title: string;
  /** Who answered, in words; empty when nobody did. */
  by: string;
  /** Time taken and credits spent, e.g. "1.2 s · 1 credit". */
  detail: string;
  tone: "green" | "red" | "stone";
}

const duration = (ms: number) => (ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`);

export function describeRun(r: CellRun, providers: { id: string; name: string }[]): RunLine {
  const kind = KIND[r.kind] ?? r.kind;
  const title = r.status === "error" ? `${kind} failed` : r.status === "empty" ? `${kind}: nothing found` : kind;
  const by = r.status === "done" && r.provider ? sourceName(r.provider, providers) : "";
  const detail = [r.kind !== "edit" && r.ms !== undefined ? duration(r.ms) : "", r.credits ? `${r.credits} credit${r.credits === 1 ? "" : "s"}` : ""].filter(Boolean).join(" · ");
  const tone = r.status === "error" ? "red" : r.status === "done" && r.kind !== "edit" ? "green" : "stone";
  return { title, by, detail, tone };
}
