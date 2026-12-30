import type { Column } from "@dust/core";
import { describeSaved, type SavedColumn } from "../lib/savedColumns.ts";
import { Trash2 } from "./icons.tsx";
import { cx, Field, Select } from "./ui.tsx";

/** Pick a saved column, and the columns of this table it reads. */
export function SavedColumnFields({
  saved,
  columns,
  choice,
  picks,
  onChoose,
  onPick,
  onDelete,
}: {
  saved: SavedColumn[] | null;
  columns: Column[];
  choice: SavedColumn | null;
  picks: Record<string, string>;
  onChoose: (s: SavedColumn) => void;
  onPick: (need: string, columnId: string) => void;
  onDelete: (s: SavedColumn) => void;
}) {
  if (!saved) return <p className="text-sm text-stone-500">Loading…</p>;
  if (saved.length === 0)
    return (
      <p className="text-sm text-stone-600">
        No saved columns yet. Set a column up once (a waterfall, an AI prompt, an HTTP call, a score), then use <b>Save for other tables</b> in its menu to add it to any
        table from here.
      </p>
    );
  return (
    <div>
      <div className="mb-3 grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Saved columns">
        {saved.map((s) => (
          <label
            key={s.id}
            className={cx(
              "flex cursor-pointer items-start gap-2 rounded-lg border p-2.5",
              choice?.id === s.id ? "border-stone-900 bg-stone-50 ring-1 ring-stone-900" : "border-stone-200 hover:border-stone-400",
            )}
          >
            <input type="radio" name="saved-column" className="mt-1" checked={choice?.id === s.id} onChange={() => onChoose(s)} aria-label={s.name} />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm font-medium">{s.name}</span>
              <span className="block text-xs leading-snug text-stone-500">{describeSaved(s)}</span>
            </span>
            <button
              type="button"
              aria-label={`Delete saved column ${s.name}`}
              title="Delete this saved column (columns already added stay)"
              className="rounded p-0.5 text-stone-400 hover:bg-stone-200 hover:text-red-700"
              onClick={(e) => {
                e.preventDefault();
                onDelete(s);
              }}
            >
              <Trash2 size={13} />
            </button>
          </label>
        ))}
      </div>
      {choice && choice.needs.length > 0 && (
        <>
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-stone-500">Columns it reads</h3>
          <p className="mb-2 text-xs text-stone-500">Found by name where this table has them; pick the rest.</p>
          <div className="grid grid-cols-2 gap-x-3">
            {choice.needs.map((n) => (
              <Field key={n} label={n}>
                <Select
                  aria-label={`Column for ${n}`}
                  value={picks[n] ?? ""}
                  placeholder="Pick a column"
                  onChange={(v) => onPick(n, v)}
                  options={columns.map((c) => ({ value: c.id, label: c.name }))}
                />
              </Field>
            ))}
          </div>
        </>
      )}
    </div>
  );
}
