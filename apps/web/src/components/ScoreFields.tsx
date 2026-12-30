import type { Column, CondOp } from "@dust/core";
import { COND_OPS } from "../lib/condition.ts";
import { MAX_SCORE_RULES, type ScoreRuleDraft } from "../lib/score.ts";
import { Plus, X } from "./icons.tsx";
import { Button, cx, inputClass, Select } from "./ui.tsx";

/** A lead score's rules: a test on a column and the points a row gets when it passes. */
export function ScoreFields({ columns, value, onChange }: { columns: Column[]; value: ScoreRuleDraft[]; onChange: (rules: ScoreRuleDraft[]) => void }) {
  const set = (i: number, patch: Partial<ScoreRuleDraft>) => onChange(value.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const add = () => onChange([...value, { columnId: columns[0]?.id ?? "", op: "not_empty", value: "", points: "10" }]);
  const remove = (i: number) => onChange(value.filter((_, j) => j !== i));
  const columnOptions = [{ value: "", label: "Pick a column" }, ...columns.map((c) => ({ value: c.id, label: c.name }))];

  return (
    <div className="mb-3 rounded-md border border-stone-200 bg-stone-50 px-3 py-2.5 text-sm" role="group" aria-label="Score rules">
      <p className="font-medium text-stone-800">Points for each rule a row passes</p>
      {value.map((r, i) => {
        const needsValue = COND_OPS.find((o) => o.op === r.op)?.needsValue ?? false;
        const numeric = r.op === "greater_than" || r.op === "less_than";
        return (
          <div key={i} className="mt-2 flex items-center gap-2">
            <div className="w-36 shrink-0">
              <Select aria-label={`Rule ${i + 1} column`} value={r.columnId} onChange={(v) => set(i, { columnId: v })} options={columnOptions} />
            </div>
            <div className="w-32 shrink-0">
              <Select aria-label={`Rule ${i + 1} test`} value={r.op} onChange={(v) => set(i, { op: v as CondOp })} options={COND_OPS.map((o) => ({ value: o.op, label: o.label }))} />
            </div>
            {needsValue ? (
              <input
                aria-label={`Rule ${i + 1} value`}
                className={cx(inputClass, "min-w-0 flex-1")}
                value={r.value}
                inputMode={numeric ? "decimal" : undefined}
                placeholder={numeric ? "a number" : "a value"}
                onChange={(e) => set(i, { value: e.target.value })}
              />
            ) : (
              <span className="flex-1" />
            )}
            <input
              aria-label={`Rule ${i + 1} points`}
              className={cx(inputClass, "w-20! shrink-0 text-right tabular-nums")}
              inputMode="decimal"
              value={r.points}
              onChange={(e) => set(i, { points: e.target.value })}
            />
            <span className="shrink-0 text-xs text-stone-500">pts</span>
            <Button size="sm" variant="ghost" aria-label={`Remove rule ${i + 1}`} onClick={() => remove(i)}>
              <X size={12} />
            </Button>
          </div>
        );
      })}
      <div className="mt-2 flex items-center gap-2">
        {value.length < MAX_SCORE_RULES && (
          <Button size="sm" variant="ghost" onClick={add} disabled={columns.length === 0}>
            <Plus size={12} /> Add a rule
          </Button>
        )}
        <span className="text-xs text-stone-500">A row's score is the sum of the points of the rules it passes; use negative points to count against. It updates as soon as a cell changes.</span>
      </div>
    </div>
  );
}
