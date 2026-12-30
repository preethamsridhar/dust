import type { Column } from "@dust/core";
import { useState } from "react";
import { budgetLine, parseBudget } from "../lib/credits.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Sets or removes a column's credit budget: the most provider credits it may spend over all its runs. */
export function BudgetDialog({
  column,
  spent,
  onSave,
  onClose,
}: {
  column: Column;
  spent: number;
  onSave: (budget: number | undefined) => Promise<void>;
  onClose: () => void;
}) {
  const current = "budget" in column.config ? column.config.budget : undefined;
  const [text, setText] = useState(current === undefined ? "" : String(current));
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const save = async (budget: number | undefined) => {
    setSaving(true);
    try {
      await onSave(budget);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setSaving(false);
    }
  };
  const submit = () => {
    const parsed = parseBudget(text);
    if ("error" in parsed) setError(parsed.error);
    else void save(parsed.budget);
  };

  return (
    <Dialog
      title={`Credit budget for ${column.name}`}
      onClose={onClose}
      footer={
        <>
          {current !== undefined && (
            <Button className="mr-auto" onClick={() => void save(undefined)} disabled={saving}>
              Remove budget
            </Button>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={submit} disabled={saving}>
            Save
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        A run stops once this column has spent its budget, counting every run, scheduled re-runs and auto-runs included. Rows it didn't reach stay as
        they were. The rows already in flight can take it a little over.
      </p>
      <Field label="Most credits this column may spend" hint={budgetLine(spent, current)}>
        <input
          className={inputClass}
          inputMode="decimal"
          placeholder="No budget"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setError(null);
          }}
          onKeyDown={(e) => e.key === "Enter" && submit()}
        />
      </Field>
    </Dialog>
  );
}
