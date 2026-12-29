import type { Cell, Column, Row } from "@dust/core";

/** How one table is looked at: never changes the data, only which rows show and in what order. */
export interface View {
  search: string;
  filters: Filter[];
  sort: { columnId: string; dir: "asc" | "desc" } | null;
}

export type FilterOp =
  | "contains"
  | "not_contains"
  | "equals"
  | "is_empty"
  | "not_empty"
  | "has_error"
  | "low_confidence"
  | "changed_recently"
  | "greater_than"
  | "less_than";

export interface Filter {
  columnId: string;
  op: FilterOp;
  value: string;
}

export const EMPTY_VIEW: View = { search: "", filters: [], sort: null };

export const FILTER_OPS: { op: FilterOp; label: string; needsValue: boolean }[] = [
  { op: "contains", label: "contains", needsValue: true },
  { op: "not_contains", label: "doesn't contain", needsValue: true },
  { op: "equals", label: "is", needsValue: true },
  { op: "is_empty", label: "is empty", needsValue: false },
  { op: "not_empty", label: "is not empty", needsValue: false },
  { op: "greater_than", label: ">", needsValue: true },
  { op: "less_than", label: "<", needsValue: true },
  { op: "has_error", label: "has an error", needsValue: false },
  { op: "low_confidence", label: "is low confidence", needsValue: false },
  { op: "changed_recently", label: "changed in the last 7 days", needsValue: false },
];

const RECENT_MS = 7 * 24 * 60 * 60 * 1000;

/** A scheduled re-run changed this cell's value in the last 7 days. */
export function changedRecently(cell: Cell | undefined, now = Date.now()): boolean {
  const at = cell?.meta?.changedAt ? Date.parse(cell.meta.changedAt) : NaN;
  return Boolean(cell?.value) && now - at <= RECENT_MS;
}

const needsValue = (op: FilterOp) => FILTER_OPS.find((o) => o.op === op)?.needsValue ?? false;

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

const asNumber = (s: string): number | null => {
  const t = s.trim().replace(/,/g, "");
  if (!t || !/^-?\d*\.?\d+(e-?\d+)?$/i.test(t)) return null;
  return Number(t);
};

/** Filters that can actually narrow rows: complete, and on a column that still exists. */
function activeFilters(view: View, columnIds: Set<string>): Filter[] {
  return view.filters.filter((f) => {
    if (!columnIds.has(f.columnId)) return false;
    if (!needsValue(f.op)) return true;
    if (!f.value.trim()) return false;
    if (f.op === "greater_than" || f.op === "less_than") return asNumber(f.value) !== null;
    return true;
  });
}

export function isFiltered(view: View): boolean {
  return view.search.trim() !== "" || view.filters.length > 0;
}

function matches(row: Row, f: Filter, now: number): boolean {
  const cell = row.cells[f.columnId];
  const value = cell?.value ?? "";
  const needle = f.value.trim().toLowerCase();
  switch (f.op) {
    case "contains":
      return value.toLowerCase().includes(needle);
    case "not_contains":
      return !value.toLowerCase().includes(needle);
    case "equals":
      return value.trim().toLowerCase() === needle;
    case "is_empty":
      return value.trim() === "";
    case "not_empty":
      return value.trim() !== "";
    case "has_error":
      return cell?.status === "error";
    case "low_confidence":
      return Boolean(cell?.meta?.lowConfidence) && value !== "";
    case "changed_recently":
      return changedRecently(cell, now);
    case "greater_than":
    case "less_than": {
      const n = asNumber(value);
      const target = asNumber(f.value)!;
      if (n === null) return false;
      return f.op === "greater_than" ? n > target : n < target;
    }
  }
}

/**
 * Search, then filter (every filter must match), then sort. Returns the input
 * array itself when nothing applies, so React can skip work.
 */
export function applyView(rows: Row[], columns: Column[], view: View, now = Date.now()): Row[] {
  const columnIds = new Set(columns.map((c) => c.id));
  const filters = activeFilters(view, columnIds);
  const search = view.search.trim().toLowerCase();
  const sort = view.sort && columnIds.has(view.sort.columnId) ? view.sort : null;
  if (!search && !filters.length && !sort) return rows;

  let out = rows;
  if (search || filters.length) {
    const ids = columns.map((c) => c.id);
    out = rows.filter((r) => {
      if (search && !ids.some((id) => r.cells[id]?.value?.toLowerCase().includes(search))) return false;
      return filters.every((f) => matches(r, f, now));
    });
  }

  if (sort) {
    const sign = sort.dir === "asc" ? 1 : -1;
    // Precompute keys once: comparing 50k rows calls the comparator ~800k times.
    const keyed = out.map((row, i) => {
      const v = (row.cells[sort.columnId]?.value ?? "").trim();
      return { row, i, v, n: asNumber(v) };
    });
    keyed.sort((a, b) => {
      if (!a.v || !b.v) return a.v === b.v ? a.i - b.i : a.v ? -1 : 1; // empties last, either way
      const c = a.n !== null && b.n !== null ? a.n - b.n : collator.compare(a.v, b.v);
      return c !== 0 ? sign * c : a.i - b.i;
    });
    out = keyed.map((k) => k.row);
  }
  return out;
}

type Storage = Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">;

const key = (tableId: string) => `dust.view.${tableId}`;

export function loadView(tableId: string, storage: Storage = localStorage): View {
  try {
    const raw = storage.getItem(key(tableId));
    if (!raw) return EMPTY_VIEW;
    const v = JSON.parse(raw) as Partial<View>;
    return {
      search: typeof v.search === "string" ? v.search : "",
      filters: Array.isArray(v.filters) ? v.filters.filter((f) => f && typeof f.columnId === "string" && typeof f.op === "string") : [],
      sort: v.sort && typeof v.sort.columnId === "string" && (v.sort.dir === "asc" || v.sort.dir === "desc") ? v.sort : null,
    };
  } catch {
    return EMPTY_VIEW;
  }
}

export function saveView(tableId: string, view: View, storage: Storage = localStorage): void {
  try {
    if (!view.search && !view.filters.length && !view.sort) storage.removeItem(key(tableId));
    else storage.setItem(key(tableId), JSON.stringify(view));
  } catch {
    // Storage full or disabled: the view just won't persist.
  }
}
