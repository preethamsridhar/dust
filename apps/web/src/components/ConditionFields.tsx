import type { Column, CondOp } from "@dust/core";
import { COND_OPS, MAX_COND_RULES, type ConditionDraft } from "../lib/condition.ts";
import { Filter, Plus, X } from "./icons.tsx";
import { Button, cx, inputClass, Select } from "./ui.tsx";

/** "Only run on rows where …": rules on other columns' values, all or any of them. */
export function ConditionFields({
  columns,
  value,
  onChange,
  title = "Only run on rows where",
  hint = "Rows that don't match are skipped by every run (by hand, automatic or scheduled) and cost nothing. Numbers like 1,200 compare as numbers.",
}: {
  columns: Column[];
  value: ConditionDraft;
  onChange: (d: ConditionDraft) => void;
  title?: string;
  hint?: string;
}) {
  const set = (i: number, patch: Partial<ConditionDraft["rules"][number]>) =>
    onChange({ ...value, rules: value.rules.map((r, j) => (j === i ? { ...r, ...patch } : r)) });
  const add = () => onChange({ ...value, rules: [...value.rules, { columnId: columns[0]?.id ?? "", op: "not_empty", value: "" }] });
  const remove = (i: number) => onChange({ ...value, rules: value.rules.filter((_, j) => j !== i) });
  const columnOptions = [{ value: "", label: "Pick a column" }, ...columns.map((c) => ({ value: c.id, label: c.name }))];

  return (
    <div className="mt-2 flex items-start gap-3 rounded-md border border-stone-200 bg-stone-50 px-3 py-2.5 text-sm" role="group" aria-label="Run condition">
      <Filter size={13} className="mt-1 shrink-0 text-violet-600" />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium text-stone-800">{title}</span>
          {value.rules.length > 1 && (
            <div className="w-40">
              <Select
                aria-label="Match"
                value={value.match}
                onChange={(m) => onChange({ ...value, match: m as "all" | "any" })}
                options={[
                  { value: "all", label: "all rules match" },
                  { value: "any", label: "any rule matches" },
                ]}
              />
            </div>
          )}
          {value.rules.length === 0 && title === "Only run on rows where" && <span className="text-stone-500">every row (no condition)</span>}
        </div>
        {value.rules.map((r, i) => {
          const needsValue = COND_OPS.find((o) => o.op === r.op)?.needsValue ?? false;
          return (
            <div key={i} className="mt-2 flex items-center gap-2">
              <div className="w-40 shrink-0">
                <Select aria-label={`Rule ${i + 1} column`} value={r.columnId} onChange={(v) => set(i, { columnId: v })} options={columnOptions} />
              </div>
              <div className="w-36 shrink-0">
                <Select aria-label={`Rule ${i + 1} test`} value={r.op} onChange={(v) => set(i, { op: v as CondOp })} options={COND_OPS.map((o) => ({ value: o.op, label: o.label }))} />
              </div>
              {needsValue ? (
                <input
                  aria-label={`Rule ${i + 1} value`}
                  className={cx(inputClass, "min-w-0 flex-1")}
                  value={r.value}
                  inputMode={r.op === "greater_than" || r.op === "less_than" ? "decimal" : undefined}
                  placeholder={r.op === "greater_than" || r.op === "less_than" ? "a number" : "a value"}
                  onChange={(e) => set(i, { value: e.target.value })}
                />
              ) : (
                <span className="flex-1" />
              )}
              <Button size="sm" variant="ghost" aria-label={`Remove rule ${i + 1}`} onClick={() => remove(i)}>
                <X size={12} />
              </Button>
            </div>
          );
        })}
        <div className="mt-2 flex items-center gap-2">
          {value.rules.length < MAX_COND_RULES && (
            <Button size="sm" variant="ghost" onClick={add} disabled={columns.length === 0}>
              <Plus size={12} /> {value.rules.length ? "Add a rule" : "Add a condition"}
            </Button>
          )}
          <span className="text-xs text-stone-500">{hint}</span>
        </div>
      </div>
    </div>
  );
}
