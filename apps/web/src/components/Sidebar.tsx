import type { Table } from "@dust/core";
import { Bell, FileUp, Plus, Settings, Table2 } from "lucide-react";
import { useRef } from "react";
import { cx } from "./ui.tsx";

export function Sidebar({
  tables,
  currentId,
  onSelect,
  onCreate,
  onImport,
  onSettings,
  onSignals,
  signalCount,
}: {
  onSignals: () => void;
  /** Signals from the last 7 days. */
  signalCount: number;
  tables: Table[];
  currentId: string | null;
  onSelect: (id: string) => void;
  onCreate: () => void;
  onImport: (file: File) => void;
  onSettings: () => void;
}) {
  const fileRef = useRef<HTMLInputElement>(null);
  return (
    <nav className="flex w-60 shrink-0 flex-col border-r border-stone-200 bg-stone-100/70" aria-label="Tables">
      <div className="flex items-center gap-2 px-4 py-3.5">
        <img src="/favicon.svg" alt="" className="h-6 w-6" />
        <span className="text-[15px] font-semibold tracking-tight">Dust</span>
        <span className="ml-auto rounded bg-stone-200 px-1.5 py-0.5 text-[10px] font-medium text-stone-600">open source</span>
      </div>
      <div className="flex gap-1.5 px-3 pb-3">
        <button onClick={onCreate} className="flex flex-1 items-center justify-center gap-1 rounded-md bg-stone-900 px-2 py-1.5 text-xs font-medium text-white hover:bg-stone-700">
          <Plus size={13} /> New table
        </button>
        <button onClick={() => fileRef.current?.click()} className="flex flex-1 items-center justify-center gap-1 rounded-md border border-stone-300 bg-white px-2 py-1.5 text-xs font-medium hover:bg-stone-50">
          <FileUp size={13} /> Import CSV
        </button>
        <input
          ref={fileRef}
          type="file"
          accept=".csv,text/csv,.tsv,text/tab-separated-values"
          className="hidden"
          aria-label="CSV file"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) onImport(f);
            e.target.value = "";
          }}
        />
      </div>
      <div className="flex-1 overflow-y-auto px-2">
        {tables.length === 0 && <p className="px-2 py-4 text-xs text-stone-500">No tables yet. Import a CSV of leads to start.</p>}
        <ul className="space-y-0.5">
          {tables.map((t) => (
            <li key={t.id}>
              <button
                onClick={() => onSelect(t.id)}
                aria-current={t.id === currentId ? "page" : undefined}
                className={cx(
                  "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px]",
                  t.id === currentId ? "bg-white font-medium shadow-sm ring-1 ring-stone-200" : "text-stone-700 hover:bg-stone-200/60",
                )}
              >
                <Table2 size={14} className="shrink-0 text-stone-400" />
                <span className="truncate">{t.name}</span>
                {t.rowCount !== undefined && <span className="ml-auto text-[11px] tabular-nums text-stone-400">{t.rowCount}</span>}
              </button>
            </li>
          ))}
        </ul>
      </div>
      <button onClick={onSignals} className="mx-2 mt-2 flex items-center gap-2 rounded-md px-2 py-1.5 text-[13px] text-stone-600 hover:bg-stone-200/60 hover:text-stone-900">
        <Bell size={15} /> Signals
        {signalCount > 0 && (
          <span aria-label={`${signalCount} signals this week`} className="ml-auto rounded-full bg-sky-600 px-1.5 text-[11px] font-medium tabular-nums text-white">
            {signalCount}
          </span>
        )}
      </button>
      <button onClick={onSettings} className="mx-2 mb-2 flex items-center gap-2 rounded-md px-2 py-1.5 text-[13px] text-stone-600 hover:bg-stone-200/60 hover:text-stone-900">
        <Settings size={15} /> Settings &amp; API keys
      </button>
    </nav>
  );
}
