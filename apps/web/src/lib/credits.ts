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

/** The toast when a run ends: null when it spent nothing and finished normally. */
export function runToast(
  column: string,
  credits: number | undefined,
  byProvider: Record<string, number> | undefined,
  providers: Providers,
  end?: { budget?: number; stopped?: "budget" },
): string | null {
  const entries = Object.keys(byProvider ?? {}).filter((id) => byProvider?.[id]);
  // With one provider its count repeats the total, so name it alone.
  const by = entries.length === 1 ? sourceName(entries[0]!, providers) : spendLine(byProvider, providers);
  if (end?.stopped === "budget") {
    const used = credits ? ` (this run used ${formatCredits(credits)}${by ? `, ${by}` : ""})` : "";
    return `${column} stopped at its ${number.format(end.budget ?? 0)}-credit budget${used}. Raise the budget to fill the other rows.`;
  }
  if (!credits) return null;
  return `${column}: this run used ${formatCredits(credits)}${by ? ` (${by})` : ""}`;
}

/** A column's spend for its menu, against its budget when it has one. */
export function budgetLine(spent: number, budget: number | undefined): string {
  if (budget === undefined) return `${formatCredits(spent)} spent so far`;
  const of = `${number.format(Math.round(spent * 100) / 100)} of ${formatCredits(budget)} spent`;
  return spent >= budget ? `${of}: budget reached` : of;
}

export const MAX_BUDGET = 1_000_000;

/** Reads a budget typed in: empty means no budget. */
export function parseBudget(text: string): { budget: number | undefined } | { error: string } {
  const t = text.trim().replace(/,/g, "");
  if (t === "") return { budget: undefined };
  const n = Number(t);
  if (!Number.isFinite(n) || n <= 0 || n > MAX_BUDGET) return { error: "Enter a number of credits above 0, up to 1,000,000." };
  return { budget: n };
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
    r.status === "stopped"
      ? `stopped after ${r.done} of ${rowsText(r.rows)}`
      : r.status === "budget"
        ? `stopped at the budget after ${r.done} of ${rowsText(r.rows)}`
        : r.status === "running" ? `running, ${r.done} of ${rowsText(r.rows)}` : rowsText(r.rows);
  return {
    title: r.columnName ?? "Deleted column",
    kind: `${kind} · ${progress}`,
    spent: formatCredits(r.credits),
    by: spendLine(r.byProvider, providers),
    tone: r.status === "stopped" || r.status === "budget" ? "amber" : r.status === "running" ? "accent" : "stone",
  };
}
