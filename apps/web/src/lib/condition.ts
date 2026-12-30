import type { Column, CondOp, CondRule, RunCondition } from "@dust/core";

/** The tests a rule can use, as the column dialog offers them. */
export const COND_OPS: { op: CondOp; label: string; needsValue: boolean }[] = [
  { op: "equals", label: "is", needsValue: true },
  { op: "not_equals", label: "is not", needsValue: true },
  { op: "contains", label: "contains", needsValue: true },
  { op: "not_contains", label: "doesn't contain", needsValue: true },
  { op: "is_empty", label: "is empty", needsValue: false },
  { op: "not_empty", label: "is not empty", needsValue: false },
  { op: "greater_than", label: ">", needsValue: true },
  { op: "less_than", label: "<", needsValue: true },
];

const OPS = new Map(COND_OPS.map((o) => [o.op, o]));

export const MAX_COND_RULES = 10;

/** A condition as the form holds it: every rule has a value, possibly unused. */
export interface ConditionDraft {
  match: "all" | "any";
  rules: { columnId: string; op: CondOp; value: string }[];
}

const NUMBER = /^-?\d+(\.\d+)?$/;
const isNumber = (s: string) => NUMBER.test(s.trim().replaceAll(",", ""));

export function toDraft(c: RunCondition | undefined): ConditionDraft {
  return { match: c?.match ?? "all", rules: (c?.rules ?? []).map((r) => ({ columnId: r.columnId, op: r.op, value: r.value ?? "" })) };
}

/** The condition to save (undefined when there are no rules), or what to fix first. */
export function checkCondition(d: ConditionDraft): { condition: RunCondition | undefined } | { error: string } {
  if (d.rules.length === 0) return { condition: undefined };
  const rules: CondRule[] = [];
  for (const [i, r] of d.rules.entries()) {
    const where = `Rule ${i + 1} of the run condition`;
    if (!r.columnId) return { error: `${where}: pick a column.` };
    const value = r.value.trim();
    if (!OPS.get(r.op)?.needsValue) {
      rules.push({ columnId: r.columnId, op: r.op });
      continue;
    }
    if (!value) return { error: `${where}: fill in a value.` };
    if ((r.op === "greater_than" || r.op === "less_than") && !isNumber(value)) return { error: `${where}: “${value}” isn't a number.` };
    rules.push({ columnId: r.columnId, op: r.op, value });
  }
  return { condition: { match: d.match, rules } };
}

/** "Employees > 50 and Email is empty". */
export function describeCondition(c: RunCondition, columns: Column[]): string {
  const names = new Map(columns.map((col) => [col.id, col.name]));
  return c.rules
    .map((r) => {
      const name = names.get(r.columnId) ?? "(deleted column)";
      const op = OPS.get(r.op);
      if (!op) return name;
      if (!op.needsValue) return `${name} ${op.label}`;
      const numeric = r.op === "greater_than" || r.op === "less_than";
      return `${name} ${op.label} ${numeric ? r.value : `“${r.value}”`}`;
    })
    .join(c.match === "any" ? " or " : " and ");
}

const rows = (n: number) => `${n} row${n === 1 ? "" : "s"}`;

/** The toast after starting a run, or null when the run's own progress says enough. */
export function runStartToast(r: { queued: number; skipped?: number }, mode: "empty" | "all" | "errors", visible?: number): string | null {
  const skipped = r.skipped ?? 0;
  if (r.queued === 0) {
    if (skipped === 0) return mode === "errors" ? "No errors to retry." : "Nothing to run: every row already has a value.";
    if (mode === "all") return `Nothing to run: no row matches the column's run condition (${skipped} skipped).`;
    return `Nothing to run: the rows left either have a value or don't match the run condition (${skipped} skipped).`;
  }
  const note = skipped ? `; ${skipped} skipped by the run condition` : "";
  if (visible !== undefined) return `Running on ${r.queued} of the ${visible} visible rows${note}.`;
  return skipped ? `Running on ${rows(r.queued)}${note}.` : null;
}
