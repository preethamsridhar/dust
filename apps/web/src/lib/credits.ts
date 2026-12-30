// Provider credits spent by runs and columns, in words.
import type { ColumnRunCredits } from "@dust/core";
import { sourceName } from "./source.ts";

type Providers = { id: string; name: string }[];

const number = new Intl.NumberFormat("en", { maximumFractionDigits: 2 });

/** "1 credit", "14 credits", "0.3 credits". */
export function formatCredits(n: number): string {
  const rounded = Math.round(n * 100) / 100;
  return `${number.format(rounded)} credit${rounded === 1 ? "" : "s"}`;
}

/** "Hunter 12, Apollo 2": biggest first, ties by name. */
export function spendLine(byProvider: Record<string, number> | undefined, providers: Providers): string {
  return Object.entries(byProvider ?? {})
    .filter(([, n]) => n)
    .sort(([a, x], [b, y]) => y - x || a.localeCompare(b))
    .map(([id, n]) => `${sourceName(id, providers)} ${number.format(Math.round(n * 100) / 100)}`)
    .join(", ");
}

/** The toast when a run ends: null when it spent nothing. */
export function runToast(column: string, credits: number | undefined, byProvider: Record<string, number> | undefined, providers: Providers): string | null {
  if (!credits) return null;
  const entries = Object.keys(byProvider ?? {}).filter((id) => byProvider?.[id]);
  // With one provider its count repeats the total, so name it alone.
  const by = entries.length === 1 ? sourceName(entries[0]!, providers) : spendLine(byProvider, providers);
  return `${column}: this run used ${formatCredits(credits)}${by ? ` (${by})` : ""}`;
}

export interface RunCreditLine {
  title: string;
  /** What kind of run, and how far it got. */
  kind: string;
  spent: string;
  by: string;
  tone: "stone" | "amber" | "accent";
}

const KIND = { run: "Run", refresh: "Scheduled re-run" } as const;
const rowsText = (n: number) => `${number.format(n)} row${n === 1 ? "" : "s"}`;

export function describeColumnRun(r: ColumnRunCredits, providers: Providers): RunCreditLine {
  const kind = KIND[r.kind] ?? r.kind;
  const progress =
    r.status === "stopped" ? `stopped after ${r.done} of ${rowsText(r.rows)}` : r.status === "running" ? `running, ${r.done} of ${rowsText(r.rows)}` : rowsText(r.rows);
  return {
    title: r.columnName ?? "Deleted column",
    kind: `${kind} · ${progress}`,
    spent: formatCredits(r.credits),
    by: spendLine(r.byProvider, providers),
    tone: r.status === "stopped" ? "amber" : r.status === "running" ? "accent" : "stone",
  };
}
