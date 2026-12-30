import type { Column } from "@dust/core";
import { ArrowDownAZ, ArrowUpZA, EyeOff, Filter as FilterIcon, Plus, Search, X } from "./icons.tsx";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useFitInPanel } from "../lib/fit.ts";
import { EMPTY_VIEW, FILTER_OPS, type Filter, type FilterOp, type View } from "../lib/view.ts";
import { Button, cx, inputClass } from "./ui.tsx";

const selectClass = `${inputClass} h-7 py-0 text-xs`;

/** Search box, filter builder and the current sort, above the grid. */
export function ViewBar({
  view,
  onChange,
  columns,
  shown,
  total,
  views,
}: {
  view: View;
  onChange: (v: View) => void;
  columns: Column[];
  shown: number;
  total: number;
  /** The saved views menu, shown first. */
  views?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const filtersRef = useFitInPanel<HTMLDivElement>(open);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    window.addEventListener("mousedown", close);
    window.addEventListener("keydown", esc);
    return () => {
      window.removeEventListener("mousedown", close);
      window.removeEventListener("keydown", esc);
    };
  }, [open]);

  const setFilter = (i: number, patch: Partial<Filter>) =>
    onChange({ ...view, filters: view.filters.map((f, k) => (k === i ? { ...f, ...patch } : f)) });
  const addFilter = () => {
    const first = columns[0];
    if (first) onChange({ ...view, filters: [...view.filters, { columnId: first.id, op: "contains", value: "" }] });
  };
  const sortColumn = view.sort && columns.find((c) => c.id === view.sort!.columnId);
  const hiddenCount = view.hidden.filter((id) => columns.some((c) => c.id === id)).length;
  const dirty = view.search !== "" || view.filters.length > 0 || view.sort !== null || hiddenCount > 0;

  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-stone-200 bg-white px-4 py-1.5">
      {views}
      <label className="relative">
        <Search size={13} className="pointer-events-none absolute top-1/2 left-2 -translate-y-1/2 text-stone-400" />
        <input
          type="search"
          aria-label="Search rows"
          placeholder="Search"
          value={view.search}
          onChange={(e) => onChange({ ...view, search: e.target.value })}
          className={`${inputClass} h-7 w-56 py-0 pl-7 text-xs`}
        />
      </label>

      <div ref={ref} className="relative">
        <Button
          size="sm"
          variant={view.filters.length ? "secondary" : "ghost"}
          aria-haspopup="dialog"
          aria-expanded={open}
          onClick={() => {
            if (!open && view.filters.length === 0) addFilter();
            setOpen(!open);
          }}
          className={cx(view.filters.length > 0 && "border-amber-300 bg-accent-soft")}
        >
          <FilterIcon size={13} /> Filter{view.filters.length > 0 && ` · ${view.filters.length}`}
        </Button>
        {open && (
          <div ref={filtersRef} role="dialog" aria-label="Filters" className="absolute top-8 left-0 z-30 w-[34rem] overflow-y-auto rounded-lg border border-stone-200 bg-white p-3 shadow-lg">
            {view.filters.length === 0 && <p className="mb-2 text-xs text-stone-500">No filters. Rows that match every filter are shown.</p>}
            <ul className="space-y-2">
              {view.filters.map((f, i) => {
                const op = FILTER_OPS.find((o) => o.op === f.op);
                return (
                  <li key={i} className="flex items-center gap-2">
                    <span className="w-10 shrink-0 text-right text-xs text-stone-500">{i === 0 ? "Where" : "and"}</span>
                    <select aria-label={`Filter ${i + 1} column`} className={`${selectClass} w-40! shrink-0`} value={f.columnId} onChange={(e) => setFilter(i, { columnId: e.target.value })}>
                      {columns.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.name}
                        </option>
                      ))}
                    </select>
                    <select aria-label={`Filter ${i + 1} condition`} className={`${selectClass} w-36! shrink-0`} value={f.op} onChange={(e) => setFilter(i, { op: e.target.value as FilterOp })}>
                      {FILTER_OPS.map((o) => (
                        <option key={o.op} value={o.op}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                    {op?.needsValue ? (
                      <input
                        aria-label={`Filter ${i + 1} value`}
                        className={`${selectClass} min-w-0 flex-1`}
                        inputMode={f.op === "greater_than" || f.op === "less_than" ? "decimal" : undefined}
                        placeholder={f.op === "greater_than" || f.op === "less_than" ? "number" : "value"}
                        value={f.value}
                        autoFocus={i === view.filters.length - 1 && !f.value}
                        onChange={(e) => setFilter(i, { value: e.target.value })}
                      />
                    ) : (
                      <span className="flex-1" />
                    )}
                    <button
                      aria-label={`Remove filter ${i + 1}`}
                      className="rounded p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-800"
                      onClick={() => onChange({ ...view, filters: view.filters.filter((_, k) => k !== i) })}
                    >
                      <X size={13} />
                    </button>
                  </li>
                );
              })}
            </ul>
            <button onClick={addFilter} className="mt-2 flex items-center gap-1 text-xs font-medium text-stone-600 hover:text-stone-900">
              <Plus size={13} /> Add filter
            </button>
          </div>
        )}
      </div>

      {sortColumn && view.sort && (
        <span className="inline-flex h-7 items-center gap-1 rounded-md border border-amber-300 bg-accent-soft pr-1 pl-2 text-xs text-stone-800">
          {view.sort.dir === "asc" ? <ArrowDownAZ size={13} /> : <ArrowUpZA size={13} />}
          Sorted by {sortColumn.name}
          <button aria-label="Clear sort" className="rounded p-0.5 text-stone-500 hover:bg-amber-100 hover:text-stone-900" onClick={() => onChange({ ...view, sort: null })}>
            <X size={12} />
          </button>
        </span>
      )}

      {hiddenCount > 0 && (
        <span className="inline-flex h-7 items-center gap-1 rounded-md border border-stone-200 bg-stone-50 pr-1 pl-2 text-xs text-stone-700">
          <EyeOff size={13} />
          {hiddenCount} hidden column{hiddenCount === 1 ? "" : "s"}
          <button aria-label="Show all columns" className="rounded px-1 py-0.5 text-stone-500 hover:bg-stone-200 hover:text-stone-900" onClick={() => onChange({ ...view, hidden: [] })}>
            Show all
          </button>
        </span>
      )}

      <span className="ml-auto text-xs text-stone-500 tabular-nums" aria-live="polite">
        {shown !== total && `Showing ${shown} of ${total} rows`}
      </span>
      {dirty && (
        <Button size="sm" variant="ghost" onClick={() => onChange(EMPTY_VIEW)}>
          Reset view
        </Button>
      )}
    </div>
  );
}
