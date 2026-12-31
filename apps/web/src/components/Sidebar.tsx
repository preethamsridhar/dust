import type { Table } from "@dust/core";
import { Bell, CircleUser, Database, Download, FileUp, PanelLeft, Plus, Settings, Sparkles, Table2, UserSearch, Users } from "./icons.tsx";
import { useRef } from "react";
import { cx } from "./ui.tsx";

export function Sidebar({
  tables,
  currentId,
  onSelect,
  onCreate,
  onImport,
  onImportCrm,
  onImportSheet,
  onImportWarehouse,
  onAsk,
  askOpen,
  onFind,
  onAudience,
  onSettings,
  onSignals,
  signalCount,
  collapsed,
  onToggle,
  canEdit = true,
  account,
  onPeople,
}: {
  /** False for a viewer: the buttons that make or import tables are hidden. */
  canEdit?: boolean;
  /** Who is signed in ("Ada · viewer"), or undefined when this Dust has no accounts. */
  account?: string;
  onPeople: () => void;
  onSignals: () => void;
  /** Signals from the last 7 days. */
  signalCount: number;
  tables: Table[];
  currentId: string | null;
  onSelect: (id: string) => void;
  onCreate: () => void;
  onImport: (file: File) => void;
  onImportCrm: () => void;
  onImportSheet: () => void;
  onImportWarehouse: () => void;
  /** Leave out to hide Ask Dust (it's off for someone some tables are kept from). */
  onAsk?: () => void;
  askOpen: boolean;
  onFind: () => void;
  onAudience: () => void;
  onSettings: () => void;
  /** Shrunk to an icon rail, so the table gets the width. */
  collapsed: boolean;
  onToggle: () => void;
}) {
  const fileRef = useRef<HTMLInputElement>(null);
  const toggle = (
    <button
      onClick={onToggle}
      aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
      aria-expanded={!collapsed}
      title={`${collapsed ? "Expand" : "Collapse"} sidebar (Ctrl+B)`}
      className="grid h-7 w-7 shrink-0 place-items-center rounded-md text-stone-500 hover:bg-stone-200/70 hover:text-stone-900"
    >
      <PanelLeft size={17} />
    </button>
  );
  // In the rail every button keeps its name (aria-label) and shows it on hover (title).
  const named = (name: string) => (collapsed ? { "aria-label": name, title: name } : {});
  const signalsName = signalCount > 0 ? `Signals, ${signalCount} this week` : "Signals";

  return (
    <nav
      aria-label="Tables"
      className={cx(
        "flex shrink-0 flex-col overflow-hidden transition-[width] duration-150 ease-out motion-reduce:transition-none",
        collapsed ? "w-[52px]" : "w-60",
      )}
    >
      {collapsed ? (
        <div className="flex flex-col items-center gap-2 py-3">
          <img src="/favicon.svg" alt="Dust" className="h-6 w-6" />
          {toggle}
        </div>
      ) : (
        <div className="flex items-center gap-2 py-3 pr-2.5 pl-4">
          <img src="/favicon.svg" alt="" className="h-6 w-6" />
          <span className="text-[15px] font-semibold tracking-tight">Dust</span>
          <span className="rounded bg-stone-200 px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-stone-600">open source</span>
          <span className="ml-auto" />
          {toggle}
        </div>
      )}

      {canEdit ? (
      <div className={cx("flex gap-1.5 pb-3", collapsed ? "flex-col items-center" : "flex-wrap px-3")}>
        <button
          onClick={onCreate}
          {...named("New table")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md bg-stone-900 text-xs font-medium whitespace-nowrap text-white hover:bg-stone-700",
            collapsed ? "h-8 w-8" : "flex-1 px-2 py-1.5",
          )}
        >
          <Plus size={collapsed ? 16 : 13} />
          {!collapsed && "New table"}
        </button>
        <button
          onClick={() => fileRef.current?.click()}
          {...named("Import CSV")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border border-stone-300 bg-white text-xs font-medium whitespace-nowrap hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "flex-1 px-2 py-1.5",
          )}
        >
          <FileUp size={collapsed ? 16 : 13} />
          {!collapsed && "Import CSV"}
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
        {onAsk && (
        <button
          onClick={onAsk}
          {...named("Ask Dust")}
          aria-pressed={askOpen}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border text-xs font-medium whitespace-nowrap",
            askOpen ? "border-stone-400 bg-stone-200/70" : "border-stone-300 bg-white hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "basis-full px-2 py-1.5",
          )}
        >
          <Sparkles size={collapsed ? 16 : 13} />
          {!collapsed && "Ask Dust"}
        </button>
        )}
        <button
          onClick={onFind}
          {...named("Find people or companies")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border border-stone-300 bg-white text-xs font-medium whitespace-nowrap hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "basis-full px-2 py-1.5",
          )}
        >
          <UserSearch size={collapsed ? 16 : 13} />
          {!collapsed && "Find people or companies"}
        </button>
        <button
          onClick={onImportCrm}
          {...named("Import from CRM")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border border-stone-300 bg-white text-xs font-medium whitespace-nowrap hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "basis-full px-2 py-1.5",
          )}
        >
          <Download size={collapsed ? 16 : 13} />
          {!collapsed && "Import from CRM"}
        </button>
        <button
          onClick={onImportSheet}
          {...named("Import from Google Sheets")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border border-stone-300 bg-white text-xs font-medium whitespace-nowrap hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "basis-full px-2 py-1.5",
          )}
        >
          <Table2 size={collapsed ? 16 : 13} />
          {!collapsed && "Import from Google Sheets"}
        </button>
        <button
          onClick={onImportWarehouse}
          {...named("Import from a warehouse")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border border-stone-300 bg-white text-xs font-medium whitespace-nowrap hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "basis-full px-2 py-1.5",
          )}
        >
          <Database size={collapsed ? 16 : 13} />
          {!collapsed && "Import from a warehouse"}
        </button>
        <button
          onClick={onAudience}
          {...named("New audience")}
          className={cx(
            "flex items-center justify-center gap-1 rounded-md border border-stone-300 bg-white text-xs font-medium whitespace-nowrap hover:bg-stone-50",
            collapsed ? "h-8 w-8" : "basis-full px-2 py-1.5",
          )}
        >
          <Users size={collapsed ? 16 : 13} />
          {!collapsed && "New audience"}
        </button>
      </div>
      ) : (
        <p className={cx("pb-3 text-xs text-stone-500", collapsed ? "text-center" : "px-4")} title="You can view this Dust but not change it">
          {collapsed ? "View" : "View only: ask an admin to make you an editor."}
        </p>
      )}

      <div className={cx("flex-1 overflow-x-hidden overflow-y-auto", collapsed ? "px-1.5" : "px-2")}>
        {tables.length === 0 && !collapsed && <p className="px-2 py-4 text-xs text-stone-500">No tables yet. Import a CSV of leads to start.</p>}
        <ul className={cx("space-y-0.5", collapsed && "flex flex-col items-center")}>
          {tables.map((t) => (
            <li key={t.id}>
              <button
                onClick={() => onSelect(t.id)}
                aria-current={t.id === currentId ? "page" : undefined}
                {...named(t.rowCount !== undefined ? `${t.name}, ${t.rowCount} rows` : t.name)}
                className={cx(
                  "flex items-center rounded-md text-left text-[13px]",
                  collapsed ? "h-8 w-8 justify-center" : "w-full gap-2 px-2 py-1.5",
                  t.id === currentId ? "bg-white font-medium text-stone-900 shadow-sm ring-1 ring-stone-200" : "text-stone-700 hover:bg-stone-200/60",
                )}
              >
                <Table2 size={collapsed ? 16 : 14} className={cx("shrink-0", t.id === currentId && collapsed ? "text-accent" : "text-stone-400")} />
                {!collapsed && (
                  <>
                    <span className="truncate">{t.name}</span>
                    {t.rowCount !== undefined && <span className="ml-auto text-[11px] tabular-nums text-stone-400">{t.rowCount}</span>}
                  </>
                )}
              </button>
            </li>
          ))}
        </ul>
      </div>

      <div className={cx("mt-2 mb-2 flex flex-col gap-0.5", collapsed ? "items-center" : "mx-2")}>
        <button
          onClick={onSignals}
          {...named(signalsName)}
          className={cx(
            "relative flex items-center rounded-md text-[13px] whitespace-nowrap text-stone-600 hover:bg-stone-200/60 hover:text-stone-900",
            collapsed ? "h-8 w-8 justify-center" : "gap-2 px-2 py-1.5",
          )}
        >
          <Bell size={16} />
          {!collapsed && "Signals"}
          {signalCount > 0 &&
            (collapsed ? (
              <span aria-hidden className="absolute -top-0.5 -right-0.5 min-w-4 rounded-full bg-sky-600 px-1 text-center text-[10px] leading-4 font-medium tabular-nums text-white">
                {signalCount > 99 ? "99+" : signalCount}
              </span>
            ) : (
              <span aria-label={`${signalCount} signals this week`} className="ml-auto rounded-full bg-sky-600 px-1.5 text-[11px] font-medium tabular-nums text-white">
                {signalCount}
              </span>
            ))}
        </button>
        <button
          onClick={onSettings}
          {...named("Settings & API keys")}
          className={cx(
            "flex items-center rounded-md text-[13px] whitespace-nowrap text-stone-600 hover:bg-stone-200/60 hover:text-stone-900",
            collapsed ? "h-8 w-8 justify-center" : "gap-2 px-2 py-1.5",
          )}
        >
          <Settings size={16} />
          {!collapsed && "Settings & API keys"}
        </button>
        <button
          onClick={onPeople}
          {...named(account ?? "People")}
          className={cx(
            "flex items-center rounded-md text-[13px] whitespace-nowrap text-stone-600 hover:bg-stone-200/60 hover:text-stone-900",
            collapsed ? "h-8 w-8 justify-center" : "gap-2 px-2 py-1.5",
          )}
        >
          <CircleUser size={16} />
          {!collapsed && <span className="truncate">{account ?? "People"}</span>}
        </button>
      </div>
    </nav>
  );
}
