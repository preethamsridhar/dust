// Lead score columns: the form's rules, checked, and summed up in words.
import type { Column, CondOp, ScoreRule } from "@dust/core";
import { COND_OPS, describeCondition } from "./condition.ts";

export const MAX_SCORE_RULES = 30;
export const MAX_POINTS = 10_000;

/** A rule as the form holds it: text inputs, checked on save. */
export interface ScoreRuleDraft {
  columnId: string;
  op: CondOp;
  value: string;
  points: string;
}

const NUMBER = /^-?\d+(\.\d+)?$/;
const isNumber = (s: string) => NUMBER.test(s.trim().replaceAll(",", ""));

export function toScoreDraft(rules: ScoreRule[] | undefined): ScoreRuleDraft[] {
  return (rules ?? []).map((r) => ({ columnId: r.columnId, op: r.op, value: r.value ?? "", points: String(r.points) }));
}

/** The rules to save, or what to fix first. */
export function checkScore(draft: ScoreRuleDraft[]): { rules: ScoreRule[] } | { error: string } {
  if (draft.length === 0) return { error: "Add at least one rule to score rows by." };
  const rules: ScoreRule[] = [];
  for (const [i, r] of draft.entries()) {
    const where = `Rule ${i + 1} of the score`;
    if (!r.columnId) return { error: `${where}: pick a column.` };
    const points = r.points.trim() === "" ? NaN : Number(r.points.trim());
    const needsValue = COND_OPS.find((o) => o.op === r.op)?.needsValue ?? false;
    const value = r.value.trim();
    if (needsValue && !value) return { error: `${where}: fill in a value.` };
    if (needsValue && (r.op === "greater_than" || r.op === "less_than") && !isNumber(value)) return { error: `${where}: “${value}” isn't a number.` };
    if (!Number.isFinite(points) || points === 0 || Math.abs(points) > MAX_POINTS)
      return { error: `${where}: points are a number from -10,000 to 10,000, not 0.` };
    if (Math.abs(points * 100 - Math.round(points * 100)) > 1e-6) return { error: `${where}: points have 2 decimals at most, like 2.5 or -0.25.` };
    rules.push(needsValue ? { columnId: r.columnId, op: r.op, value, points } : { columnId: r.columnId, op: r.op, points });
  }
  return { rules };
}

const signed = (n: number) => (n > 0 ? `+${n}` : String(n));

/** "+30 if Employees > 1000 · -10 if Email is empty". */
export function scoreSummary(rules: ScoreRule[], columns: Column[]): string {
  return rules.map((r) => `${signed(r.points)} if ${describeCondition({ match: "all", rules: [r] }, columns)}`).join(" · ");
}
