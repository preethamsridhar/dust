import { isRunnable, type Cell, type Column, type Row } from "@dust/core";
import {
  ArrowDown,
  ArrowDownAZ,
  ArrowUp,
  ArrowUpZA,
  Calculator,
  ChevronDown,
  Coins,
  EyeOff,
  Filter,
  LinkIcon,
  History,
  CircleAlert,
  Clock,
  Loader2,
  Pencil,
  Play,
  Plus,
  RotateCw,
  Sparkles,
  Square,
  Trash2,
  Type,
  Wand2,
  Webhook,
  Bell,
  RefreshCw,
  Zap,
  Bookmark,
} from "./icons.tsx";
import { memo, useEffect, useRef, useState, type KeyboardEvent } from "react";
import type { RefreshInfo, RunStatus } from "../lib/api.ts";
import { changedRecently } from "../lib/view.ts";
import { describeCondition } from "../lib/condition.ts";
import { scoreSummary } from "../lib/score.ts";
import { cx } from "./ui.tsx";
import { budgetLine, formatCredits } from "../lib/credits.ts";

const TYPE_ICON = { text: Type, formula: Calculator, enrich: Wand2, ai: Sparkles, http: Webhook, lookup: LinkIcon } as const;
const ROW_H = 30;

export interface GridActions {
  onEdit: (rowId: string, columnId: string, value: string | null) => void;
  onSelectCell: (rowId: string, columnId: string) => void;
  onRun: (columnId: string, mode: "empty" | "all" | "errors") => void;
  onStop: (columnId: string) => void;
  /** Re-run now as a scheduled run would: changes are tracked and signals fire. */
  onRefreshNow: (columnId: string) => void;
  onEditColumn: (column: Column) => void;
  onHideColumn: (column: Column) => void;
  onSaveColumn: (column: Column) => void;
  onBudget: (column: Column) => void;
  onPromptHistory: (column: Column) => void;
  onDeleteColumn: (column: Column) => void;
  onAddColumn: () => void;
  onAddRow: () => void;
  onToggleRow: (rowId: string, selected: boolean) => void;
  onToggleAll: (selected: boolean) => void;
  onSort: (columnId: string, dir: "asc" | "desc" | null) => void;
}

export type GridSort = { columnId: string; dir: "asc" | "desc" } | null;

function HeaderMenu({ column, run, spent, sort, actions, readOnly = false }: { column: Column; run?: RunStatus; spent: number; sort: GridSort; actions: GridActions; readOnly?: boolean }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    window.addEventListener("mousedown", close);
    return () => window.removeEventListener("mousedown", close);
  }, [open]);
  const runnable = isRunnable(column.type);
  const item = (label: string, icon: typeof Play, fn: () => void, danger = false) => {
    const Icon = icon;
    return (
      <button
        role="menuitem"
        className={cx("flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-stone-100", danger && "text-red-700")}
        onClick={() => {
          setOpen(false);
          fn();
        }}
      >
        <Icon size={14} /> {label}
      </button>
    );
  };
  return (
    <div ref={ref} className="relative">
      <button
        aria-label={`${column.name} column menu`}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="rounded p-0.5 text-stone-400 hover:bg-stone-200 hover:text-stone-800"
      >
        <ChevronDown size={14} />
      </button>
      {open && (
        <div role="menu" className="absolute top-6 right-0 z-30 w-52 overflow-hidden rounded-lg border border-stone-200 bg-white py-1 shadow-lg">
          {!readOnly && runnable && !run?.running && item("Run empty rows", Play, () => actions.onRun(column.id, "empty"))}
          {!readOnly && runnable && !run?.running && item("Retry errors", RotateCw, () => actions.onRun(column.id, "errors"))}
          {!readOnly && runnable && !run?.running && item("Re-run every row", RotateCw, () => actions.onRun(column.id, "all"))}
          {!readOnly && runnable && !run?.running && item("Refresh now", RefreshCw, () => actions.onRefreshNow(column.id))}
          {!readOnly && runnable && run?.running && item("Stop", Square, () => actions.onStop(column.id))}
          {item("Sort A → Z", ArrowDownAZ, () => actions.onSort(column.id, "asc"))}
          {item("Sort Z → A", ArrowUpZA, () => actions.onSort(column.id, "desc"))}
          {sort?.columnId === column.id && item("Clear sort", RotateCw, () => actions.onSort(column.id, null))}
          {!readOnly && (
            <>
          <div className="my-1 border-t border-stone-100" />
          {item("Edit column", Pencil, () => actions.onEditColumn(column))}
          {item("Hide column", EyeOff, () => actions.onHideColumn(column))}
          {column.type !== "text" && item("Save for other tables", Bookmark, () => actions.onSaveColumn(column))}
          {runnable && column.type !== "lookup" && item("Credit budget…", Coins, () => actions.onBudget(column))}
          {column.type === "ai" && item("Prompt history…", History, () => actions.onPromptHistory(column))}
          {item("Delete column", Trash2, () => actions.onDeleteColumn(column), true)}
            </>
          )}
          {runnable && (
            <p className="mt-1 border-t border-stone-100 px-3 pt-1.5 pb-0.5 text-[11px] text-stone-500 tabular-nums" title="Provider credits this column has spent, over all its runs">
              {budgetLine(spent, "budget" in column.config ? column.config.budget : undefined)}
            </p>
          )}
        </div>
      )}
    </div>
  );
}

function CellView({ cell, column }: { cell: Cell | undefined; column: Column }) {
  const s = cell?.status;
  if (s === "queued") return <span className="flex items-center gap-1 text-xs text-stone-400"><Clock size={12} /> queued</span>;
  if (s === "running") return <span className="flex items-center gap-1 text-xs text-accent"><Loader2 size={12} className="animate-spin" /> working</span>;
  if (s === "error") return <span className="flex items-center gap-1 text-xs text-red-600"><CircleAlert size={12} /> {cell?.meta?.error ?? "error"}</span>;
  if (!cell?.value && cell?.meta?.proposal) {
    return (
      <span className="flex items-center gap-1.5 text-xs text-violet-700" title={`Waiting for approval: “${cell.meta.proposal.value}”`}>
        <span role="img" aria-label="change to review" className="h-1.5 w-1.5 shrink-0 rounded-full bg-violet-500" /> to review
      </span>
    );
  }
  if (!cell?.value) {
    if (isRunnable(column.type)) {
      return <span className="text-xs text-stone-300">{s === "empty" ? (cell?.meta?.error?.startsWith("missing input") ? "missing input" : "no result") : "—"}</span>;
    }
    return null;
  }
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      {cell.meta?.lowConfidence && <span title="Low confidence" className="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500" />}
      {cell.meta?.proposal && (
        <span role="img" aria-label="change to review" title={`Waiting for approval: “${cell.meta.proposal.value}”`} className="h-1.5 w-1.5 shrink-0 rounded-full bg-violet-500" />
      )}
      {changedRecently(cell) && (
        <span role="img" aria-label="changed recently" title={`Changed from “${cell.meta?.previous}”`} className="h-1.5 w-1.5 shrink-0 rounded-full bg-sky-500" />
      )}
      <span className="truncate">{cell.value}</span>
    </span>
  );
}

interface CellProps {
  row: Row;
  column: Column;
  width: number;
  active: boolean;
  editing: boolean;
  onActivate: () => void;
  onStartEdit: () => void;
  onCommit: (value: string | null) => void;
  onCancel: () => void;
}

const GridCell = memo(function GridCell({ row, column, width, active, editing, onActivate, onStartEdit, onCommit, onCancel }: CellProps) {
  const cell = row.cells[column.id];
  const [draft, setDraft] = useState("");
  useEffect(() => {
    if (editing) setDraft(cell?.value ?? "");
  }, [editing, cell?.value]);
  return (
    <div
      role="gridcell"
      aria-selected={active}
      style={{ width, minWidth: width, height: ROW_H }}
      className={cx(
        "flex items-center border-r border-b border-stone-200 px-2 text-[13px]",
        cell?.status === "running" && "cell-running",
        active && "outline-2 -outline-offset-2 outline-stone-800",
        column.type === "formula" && "bg-stone-50/60 text-stone-600",
      )}
      onClick={onActivate}
      onDoubleClick={() => column.type !== "formula" && onStartEdit()}
    >
      {editing ? (
        <input
          autoFocus
          aria-label={`Edit ${column.name}`}
          className="h-full w-full bg-white text-[13px] outline-none"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={() => onCommit(draft)}
          onKeyDown={(e) => {
            if (e.key === "Enter") onCommit(draft);
            if (e.key === "Escape") onCancel();
            e.stopPropagation();
          }}
        />
      ) : (
        <CellView cell={cell} column={column} />
      )}
    </div>
  );
});

export function Grid({
  columns,
  allColumns,
  rows,
  runs,
  spent,
  refresh,
  selected,
  active,
  setActive,
  actions,
  sort = null,
  emptyText,
  readOnly = false,
}: {
  /** For a viewer: sorting still works, but nothing that changes the table is offered. */
  readOnly?: boolean;
  emptyText?: string;
  sort?: GridSort;
  columns: Column[];
  /** Every column, hidden ones too, to name the columns a run condition reads. */
  allColumns?: Column[];
  rows: Row[];
  runs: Record<string, RunStatus>;
  /** Provider credits each column has spent, over all its runs. */
  spent?: Record<string, { credits: number }>;
  refresh: Record<string, RefreshInfo>;
  selected: Set<string>;
  active: { row: number; col: number } | null;
  setActive: (a: { row: number; col: number } | null) => void;
  actions: GridActions;
}) {
  const [editing, setEditing] = useState<{ row: number; col: number } | null>(null);
  const [widths, setWidths] = useState<Record<string, number>>({});
  const [viewport, setViewport] = useState({ top: 0, height: 800 });
  const scrollRef = useRef<HTMLDivElement>(null);
  const width = (c: Column) => widths[c.id] ?? (c.type === "ai" ? 280 : 200);

  // Render only the rows in view so 10k-row tables stay smooth.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const update = () => setViewport({ top: el.scrollTop, height: el.clientHeight });
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    el.addEventListener("scroll", update, { passive: true });
    return () => {
      ro.disconnect();
      el.removeEventListener("scroll", update);
    };
  }, []);
  const overscan = 10;
  const first = Math.max(0, Math.floor(viewport.top / ROW_H) - overscan);
  const last = Math.min(rows.length, Math.ceil((viewport.top + viewport.height) / ROW_H) + overscan);

  const startResize = (col: Column, startX: number) => {
    const start = width(col);
    const move = (e: MouseEvent) => setWidths((w) => ({ ...w, [col.id]: Math.max(90, start + e.clientX - startX) }));
    const up = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", up);
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", up);
  };

  const commit = (r: number, c: number, value: string | null) => {
    const row = rows[r];
    const col = columns[c];
    setEditing(null);
    if (!row || !col) return;
    if ((row.cells[col.id]?.value ?? "") !== (value ?? "")) actions.onEdit(row.id, col.id, value);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (editing || !active) return;
    const { row, col } = active;
    const go = (r: number, c: number) => {
      e.preventDefault();
      const nr = Math.max(0, Math.min(rows.length - 1, r));
      const nc = Math.max(0, Math.min(columns.length - 1, c));
      setActive({ row: nr, col: nc });
      const el = scrollRef.current;
      if (el) {
        const y = nr * ROW_H;
        if (y < el.scrollTop) el.scrollTop = y;
        else if (y + ROW_H * 2 > el.scrollTop + el.clientHeight) el.scrollTop = y + ROW_H * 2 - el.clientHeight;
      }
      const rr = rows[nr];
      const cc = columns[nc];
      if (rr && cc) actions.onSelectCell(rr.id, cc.id);
    };
    const column = columns[col];
    const r = rows[row];
    switch (e.key) {
      case "ArrowDown":
        return go(row + 1, col);
      case "ArrowUp":
        return go(row - 1, col);
      case "ArrowRight":
        return go(row, col + 1);
      case "ArrowLeft":
        return go(row, col - 1);
      case "Tab":
        return go(row, col + (e.shiftKey ? -1 : 1));
      case "Enter":
      case "F2":
        if (!readOnly && column && column.type !== "formula") {
          e.preventDefault();
          setEditing({ row, col });
        }
        return;
      case "Backspace":
      case "Delete":
        if (!readOnly && column && column.type !== "formula" && r?.cells[column.id]?.value) {
          e.preventDefault();
          actions.onEdit(r.id, column.id, null);
        }
        return;
      case "Escape":
        return setActive(null);
    }
  };

  const allSelected = rows.length > 0 && selected.size === rows.length;
  const totalWidth = 48 + columns.reduce((s, c) => s + width(c), 0) + 140;

  return (
    <div ref={scrollRef} className="relative flex-1 overflow-auto bg-white focus:outline-none" tabIndex={0} onKeyDown={onKeyDown} role="grid" aria-rowcount={rows.length + 1}>
      <div style={{ width: totalWidth }}>
        {/* header */}
        <div role="row" className="sticky top-0 z-20 flex bg-stone-100/95 backdrop-blur">
          <div style={{ width: 48, minWidth: 48 }} className="sticky left-0 z-10 flex items-center justify-center border-r border-b border-stone-200 bg-stone-100">
            <input type="checkbox" aria-label="Select all rows" checked={allSelected} onChange={(e) => actions.onToggleAll(e.target.checked)} />
          </div>
          {columns.map((c) => {
            const Icon = TYPE_ICON[c.type];
            const run = runs[c.id];
            return (
              <div role="columnheader" aria-sort={sort?.columnId === c.id ? (sort.dir === "asc" ? "ascending" : "descending") : undefined} key={c.id} style={{ width: width(c), minWidth: width(c) }} className="relative flex h-9 items-center gap-1.5 border-r border-b border-stone-200 px-2 text-xs font-medium text-stone-700">
                <Icon size={13} className={cx("shrink-0", c.type === "text" ? "text-stone-400" : "text-accent")} />
                <span className="truncate" title={c.config.type === "formula" && c.config.op === "score" && c.config.rules ? `${c.name}: ${scoreSummary(c.config.rules, allColumns ?? columns)}` : c.name}>
                  {c.name}
                </span>
                {isRunnable(c.config.type) && "autoRun" in c.config && c.config.autoRun && (
                  <Zap size={11} aria-label="runs automatically" className="shrink-0 fill-amber-200 text-accent" title="Runs automatically on new and changed rows" />
                )}
                {"when" in c.config && c.config.when && (
                  <Filter size={11} aria-label="runs only on some rows" className="shrink-0 text-violet-600" title={`Runs only where ${describeCondition(c.config.when, allColumns ?? columns)}`} />
                )}
                {"signal" in c.config && c.config.signal && (
                  <Bell size={11} aria-label="signal" className="shrink-0 fill-sky-100 text-sky-600" title={`Signal when ${c.config.signal.when === "changed" ? "the value changes" : `it goes ${c.config.signal.when === "increased" ? "up" : "down"}${c.config.signal.minChangePct ? ` by ${c.config.signal.minChangePct}%+` : ""}`}${c.config.signal.champions ? "; adds people who move as new rows" : ""}`} />
                )}
                {refresh[c.id] && (
                  <RefreshCw size={11} aria-label={`re-runs ${refresh[c.id]!.every}`} className="shrink-0 text-sky-600" title={`Re-runs ${refresh[c.id]!.every}. Next: ${new Date(refresh[c.id]!.nextAt).toLocaleString()}`} />
                )}
                {sort?.columnId === c.id &&
                  (sort.dir === "asc" ? (
                    <ArrowDown size={12} aria-label="sorted ascending" className="shrink-0 text-accent" />
                  ) : (
                    <ArrowUp size={12} aria-label="sorted descending" className="shrink-0 text-accent" />
                  ))}
                <span className="ml-auto flex items-center gap-1">
                  {run?.running && (
                    <span className="text-[10px] tabular-nums text-stone-500" title={run.credits ? `This run has used ${formatCredits(run.credits)} so far` : undefined}>
                      {run.done}/{run.total}
                      {!!run.credits && <span aria-label={`${formatCredits(run.credits)} so far`}> · {Math.round(run.credits * 100) / 100} cr</span>}
                    </span>
                  )}
                  {isRunnable(c.type) && !run?.running && (
                    <button aria-label={`Run ${c.name}`} title="Run empty rows" onClick={() => actions.onRun(c.id, "empty")} className="rounded p-0.5 text-stone-400 hover:bg-stone-200 hover:text-stone-800">
                      <Play size={12} />
                    </button>
                  )}
                  <HeaderMenu column={c} run={run} spent={spent?.[c.id]?.credits ?? 0} sort={sort} actions={actions} readOnly={readOnly} />
                </span>
                {run?.running && (
                  <span className="absolute right-0 bottom-0 left-0 h-0.5 bg-stone-200">
                    <span className="block h-full bg-accent transition-all" style={{ width: `${run.total ? (run.done / run.total) * 100 : 0}%` }} />
                  </span>
                )}
                <span onMouseDown={(e) => startResize(c, e.clientX)} className="absolute top-0 right-0 h-full w-1.5 cursor-col-resize hover:bg-stone-300" aria-hidden />
              </div>
            );
          })}
          {!readOnly && (
          <button onClick={actions.onAddColumn} className="flex h-9 w-[140px] items-center gap-1 border-b border-stone-200 px-3 text-xs font-medium text-stone-500 hover:bg-stone-200/60 hover:text-stone-900">
            <Plus size={14} /> Add column
          </button>
          )}
        </div>

        {/* body */}
        <div style={{ height: rows.length * ROW_H, position: "relative" }}>
          {rows.slice(first, last).map((row, k) => {
            const r = first + k;
            return (
              <div role="row" key={row.id} className={cx("absolute left-0 flex", selected.has(row.id) && "bg-amber-50/60")} style={{ top: r * ROW_H }}>
                <div style={{ width: 48, minWidth: 48, height: ROW_H }} className="group sticky left-0 z-10 flex items-center justify-center border-r border-b border-stone-200 bg-stone-50 text-[11px] tabular-nums text-stone-400">
                  {/* The number shows until hover/focus; the checkbox stays in the DOM for keyboards and screen readers. */}
                  <span aria-hidden className={cx("absolute", selected.has(row.id) ? "opacity-0" : "group-focus-within:opacity-0 group-hover:opacity-0")}>
                    {r + 1}
                  </span>
                  <input
                    type="checkbox"
                    aria-label={`Select row ${r + 1}`}
                    className={cx("relative", !selected.has(row.id) && "opacity-0 group-hover:opacity-100 focus:opacity-100")}
                    checked={selected.has(row.id)}
                    onChange={(e) => actions.onToggleRow(row.id, e.target.checked)}
                  />
                </div>
                {columns.map((c, ci) => (
                  <GridCell
                    key={c.id}
                    row={row}
                    column={c}
                    width={width(c)}
                    active={active?.row === r && active.col === ci}
                    editing={editing?.row === r && editing.col === ci}
                    onActivate={() => {
                      setActive({ row: r, col: ci });
                      actions.onSelectCell(row.id, c.id);
                    }}
                    onStartEdit={() => !readOnly && setEditing({ row: r, col: ci })}
                    onCommit={(v) => commit(r, ci, v)}
                    onCancel={() => setEditing(null)}
                  />
                ))}
              </div>
            );
          })}
        </div>
        {rows.length === 0 && emptyText && <div className="sticky left-0 px-4 py-6 text-sm text-stone-500">{emptyText}</div>}
        {!readOnly && (
        <button onClick={actions.onAddRow} className="sticky left-0 flex h-9 items-center gap-1 px-3 text-xs font-medium text-stone-500 hover:text-stone-900">
          <Plus size={14} /> Add row
        </button>
        )}
      </div>
    </div>
  );
}
