import { isRunnable, type Column, type SavedView, type TableCredits, type TableEvent } from "@dust/core";
import { Coins, Copy, Database, Download, Loader2, Megaphone, Pencil, Play, Plus, RefreshCw, Send, ShieldCheck, Table2, Trash2, Upload, Users, Wand2, Webhook, Zap } from "./components/icons.tsx";
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import { AgentPanel } from "./components/AgentPanel.tsx";
import { CellPanel } from "./components/CellPanel.tsx";
import { ColumnDialog } from "./components/ColumnDialog.tsx";
import { CrmDialog } from "./components/CrmDialog.tsx";
import { HookDialog } from "./components/HookDialog.tsx";
import { AutomationsDialog } from "./components/AutomationsDialog.tsx";
import { TasksDialog } from "./components/TasksDialog.tsx";
import { BudgetDialog } from "./components/BudgetDialog.tsx";
import { PromptHistoryDialog } from "./components/PromptHistoryDialog.tsx";
import { restoreToast } from "./lib/prompts.ts";
import { CreditsDialog } from "./components/CreditsDialog.tsx";
import { DedupeDialog } from "./components/DedupeDialog.tsx";
import { FindDialog } from "./components/FindDialog.tsx";
import { ImportCrmDialog } from "./components/ImportCrmDialog.tsx";
import { formatCredits, runToast } from "./lib/credits.ts";
import { CRM_SPECS, pushProgress } from "./lib/crm.ts";
import { Grid, type GridActions } from "./components/Grid.tsx";
import { SettingsDialog } from "./components/SettingsDialog.tsx";
import { SignalsDialog } from "./components/SignalsDialog.tsx";
import { describeChange, recentCount } from "./lib/signals.ts";
import { Sidebar } from "./components/Sidebar.tsx";
import { isSidebarShortcut, loadCollapsed, saveCollapsed } from "./lib/sidebar.ts";
import { applyTheme, loadTheme, prefersDarkQuery, resolveTheme, saveTheme, type ThemePref } from "./lib/theme.ts";
import { ThemeMenu } from "./components/ThemeMenu.tsx";
import { ViewBar } from "./components/ViewBar.tsx";
import { Button, Dialog, ErrorText, Field, inputClass, MenuButton } from "./components/ui.tsx";
import { api, ApiError, authHeaders, downloadCsv, type CrmId, type Meta, type Snapshot, type TeamUser } from "./lib/api.ts";
import { canAdmin, canEdit, SSO_ERROR_KEY, type Role } from "./lib/team.ts";
import { ShareDialog } from "./components/ShareDialog.tsx";
import { AccessGate, TeamDialog } from "./components/TeamDialog.tsx";
import { subscribeSse } from "./lib/sse.ts";
import { syncToast } from "./lib/crmsync.ts";
import type { WarehouseRefresh } from "./lib/refresh.ts";
import { applyEvents, LiveSnapshot } from "./lib/state.ts";
import { applyView, EMPTY_VIEW, isFiltered, loadView, normalizeView, parseHash, sameView, saveView, viewLink, visibleColumns, type View } from "./lib/view.ts";
import { SavedViews } from "./components/SavedViews.tsx";
import { PostgresDialog } from "./components/PostgresDialog.tsx";
import { BigQueryDialog } from "./components/BigQueryDialog.tsx";
import { FivetranDialog } from "./components/FivetranDialog.tsx";
import { SnowflakeDialog } from "./components/SnowflakeDialog.tsx";
import { DatabricksDialog } from "./components/DatabricksDialog.tsx";
import { AudienceDialog } from "./components/AudienceDialog.tsx";
import { audienceSummary } from "./lib/audience.ts";
import { countProposals, proposalsText } from "./lib/proposals.ts";
import { ProposalsDialog } from "./components/ProposalsDialog.tsx";
import { SheetsExportDialog } from "./components/SheetsExportDialog.tsx";
import { SendDialog } from "./components/SendDialog.tsx";
import { RefreshDialog } from "./components/RefreshDialog.tsx";
import { SyncDialog } from "./components/SyncDialog.tsx";
import { SheetsImportDialog } from "./components/SheetsImportDialog.tsx";
import { WarehouseImportDialog } from "./components/WarehouseImportDialog.tsx";
import { runStartToast } from "./lib/condition.ts";
import { OUTREACH_RETURN_KEY, outreachReturn } from "./lib/outreach.ts";

const tableFromHash = () => parseHash(location.hash).tableId;

interface Toast {
  id: number;
  text: string;
  tone: "info" | "error";
}

export function App() {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [needsToken, setNeedsToken] = useState(false);
  const [me, setMe] = useState<{ user: TeamUser | null; role: Role; askDust?: boolean } | null>(null);
  const [teamOpen, setTeamOpen] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  // With no accounts there is no role, and whoever reaches this Dust can do everything.
  const role = me?.user ? me.role : undefined;
  const edit = canEdit(role);
  const [tables, setTables] = useState<Awaited<ReturnType<typeof api.tables>>>([]);
  const [currentId, setCurrentId] = useState<string | null>(tableFromHash);
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [active, setActive] = useState<{ row: number; col: number } | null>(null);
  const [panel, setPanel] = useState<{ rowId: string; columnId: string } | null>(null);
  const [columnDialog, setColumnDialog] = useState<{ existing?: Column } | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [importCrmOpen, setImportCrmOpen] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [signalsOpen, setSignalsOpen] = useState(false);
  const [crmOpen, setCrmOpen] = useState<CrmId | null>(null);
  const [hookOpen, setHookOpen] = useState(false);
  const [automationsOpen, setAutomationsOpen] = useState(false);
  const [tasksOpen, setTasksOpen] = useState(false);
  const [pgOpen, setPgOpen] = useState(false);
  const [bqOpen, setBqOpen] = useState(false);
  const [fivetranOpen, setFivetranOpen] = useState(false);
  const [sfOpen, setSfOpen] = useState(false);
  const [dbxOpen, setDbxOpen] = useState(false);
  /** "new" to make an audience, "edit" to change the open one. */
  const [audienceOpen, setAudienceOpen] = useState<"new" | "edit" | null>(null);
  const [reviewOpen, setReviewOpen] = useState(false);
  const [sheetsOpen, setSheetsOpen] = useState(false);
  const [sendOpen, setSendOpen] = useState(false);
  const [syncOpen, setSyncOpen] = useState(false);
  const [importSheetOpen, setImportSheetOpen] = useState(false);
  const [importWarehouseOpen, setImportWarehouseOpen] = useState(false);
  const [agentOpen, setAgentOpen] = useState(false);
  // The open table's warehouse import (its query and schedule), or null.
  const [refreshInfo, setRefreshInfo] = useState<WarehouseRefresh | null>(null);
  const [refreshOpen, setRefreshOpen] = useState(false);
  // Once opened, Ask Dust stays mounted (hidden when closed), so the chat and a running answer survive.
  const [agentMounted, setAgentMounted] = useState(false);
  const [creditsOpen, setCreditsOpen] = useState(false);
  const [dedupeOpen, setDedupeOpen] = useState(false);
  const [budgetFor, setBudgetFor] = useState<Column | null>(null);
  const [promptFor, setPromptFor] = useState<Column | null>(null);
  /** What this table's columns have spent; refetched when a run ends. */
  const [tableCredits, setTableCredits] = useState<TableCredits | null>(null);
  const [signalCount, setSignalCount] = useState(0);
  const [themePref, setThemePref] = useState<ThemePref>(loadTheme);
  const [prefersDark, setPrefersDark] = useState(() => prefersDarkQuery().matches);
  const theme = resolveTheme(themePref, prefersDark);
  useEffect(() => applyTheme(theme), [theme]);
  useEffect(() => {
    const q = prefersDarkQuery();
    const on = () => setPrefersDark(q.matches);
    q.addEventListener("change", on);
    return () => q.removeEventListener("change", on);
  }, []);
  const changeTheme = useCallback((p: ThemePref) => {
    saveTheme(p);
    setThemePref(p);
  }, []);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(loadCollapsed);
  const toggleSidebar = useCallback(() => {
    setSidebarCollapsed((c) => {
      saveCollapsed(!c);
      return !c;
    });
  }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!isSidebarShortcut(e)) return;
      e.preventDefault();
      toggleSidebar();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [toggleSidebar]);
  /** A signal opened from the feed: show its cell once that table has loaded. */
  const pendingPanel = useRef<{ tableId: string; rowId: string; columnId: string } | null>(null);
  const onSignalsLoaded = useCallback((items: { at: string }[]) => setSignalCount(recentCount(items)), []);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [editingName, setEditingName] = useState(false);
  const [view, setViewState] = useState<View>(() => (currentId ? loadView(currentId) : EMPTY_VIEW));
  // The saved view the address names (#/t/<table>/v/<view>), and the one last applied from it.
  const [savedViewId, setSavedViewId] = useState<string | null>(() => parseHash(location.hash).viewId);
  const appliedView = useRef<string | null>(null);
  // Typing in search stays responsive on big tables: the grid catches up a frame later.
  const deferredView = useDeferredValue(view);
  const setView = useCallback(
    (v: View) => {
      setViewState(v);
      setActive(null);
      if (currentId) saveView(currentId, v);
    },
    [currentId],
  );

  const toast = useCallback((text: string, tone: Toast["tone"] = "info") => {
    const id = Date.now() + Math.random();
    setToasts((t) => [...t, { id, text, tone }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), tone === "error" ? 6000 : 3000);
  }, []);

  const handle = useCallback(
    (err: unknown) => {
      if (err instanceof ApiError && err.status === 401) return setNeedsToken(true);
      toast(err instanceof Error ? err.message : String(err), "error");
    },
    [toast],
  );

  const loadMeta = useCallback(
    () =>
      api
        .meta()
        .then((m) => {
          setMeta(m);
          // Single sign-on came back with a problem while no sign-in was needed: say so here.
          const ssoError = sessionStorage.getItem(SSO_ERROR_KEY);
          sessionStorage.removeItem(SSO_ERROR_KEY);
          if (ssoError) toast(ssoError, "error");
        })
        .catch(handle),
    [handle, toast],
  );
  const loadTables = useCallback(() => api.tables().then(setTables).catch(handle), [handle]);

  useEffect(() => {
    void loadMeta();
    void loadTables();
    api.signals().then(onSignalsLoaded).catch(() => undefined);
    api.me().then(setMe).catch(() => undefined);
  }, [loadMeta, loadTables, onSignalsLoaded]);

  useEffect(() => {
    const p = pendingPanel.current;
    if (p && snap?.table.id === p.tableId) {
      pendingPanel.current = null;
      setPanel({ rowId: p.rowId, columnId: p.columnId });
    }
  }, [snap]);

  // Back from Outreach's sign-in: say how it went and go back to the table.
  useEffect(() => {
    const back = outreachReturn(location.hash, sessionStorage.getItem(OUTREACH_RETURN_KEY));
    if (!back) return;
    sessionStorage.removeItem(OUTREACH_RETURN_KEY);
    history.replaceState(null, "", location.pathname + location.search + back.hash);
    const h = parseHash(back.hash);
    setCurrentId(h.tableId);
    setSavedViewId(h.viewId);
    toast(back.text, back.tone);
    if (back.tone === "error") setSettingsOpen(true);
  }, [toast]);

  useEffect(() => {
    const onHash = () => {
      const h = parseHash(location.hash);
      setCurrentId(h.tableId);
      setSavedViewId(h.viewId);
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  // Open the first table when none is chosen.
  useEffect(() => {
    if (!currentId && tables[0]) location.hash = `#/t/${tables[0].id}`;
  }, [currentId, tables]);

  /** Events that land while a snapshot is being fetched are replayed onto it (see LiveSnapshot). */
  const liveRef = useRef(new LiveSnapshot());
  const loadSnap = useCallback(
    (id: string) => {
      const live = liveRef.current;
      live.begin();
      return (
        api
          .table(id)
          // Ignore a slow response for a table the user has already left.
          .then((s) => {
            const fresh = live.end(s);
            if (tableFromHash() === id) setSnap(fresh);
          })
          .catch((e) => {
            live.fail();
            if (e instanceof ApiError && e.status === 404) location.hash = "";
            handle(e);
          })
      );
    },
    [handle],
  );

  // Load the table and follow live updates. Events are batched per animation frame.
  useEffect(() => {
    setSnap(null);
    setSelected(new Set());
    setActive(null);
    setPanel(null);
    setViewState(currentId ? loadView(currentId) : EMPTY_VIEW);
    if (!currentId) return;
    liveRef.current = new LiveSnapshot();
    const live = liveRef.current;
    setLoading(true);
    void loadSnap(currentId).finally(() => setLoading(false));
    setRefreshInfo(null);
    setRefreshOpen(false);
    void api
      .warehouseRefresh(currentId)
      .then((r) => tableFromHash() === currentId && setRefreshInfo(r))
      .catch(() => undefined);
    setTableCredits(null);
    const loadCredits = () =>
      api
        .credits(currentId)
        .then((c) => tableFromHash() === currentId && setTableCredits(c))
        .catch(() => undefined);
    void loadCredits();
    const ctrl = new AbortController();
    let pending: TableEvent[] = [];
    let frame = 0;
    const flush = () => {
      frame = 0;
      const batch = pending;
      pending = [];
      let runEnded = false;
      for (const e of batch) {
        if (e.type === "run" && !e.running && e.runId) {
          runEnded = true;
          const text = runToast(columnNameRef.current(e.columnId), e.credits, e.byProvider, providersRef.current, { budget: e.budget, stopped: e.stopped });
          if (text) toastRef.current(text);
          continue;
        }
        if (e.type === "push" && e.push.status !== "running") {
          toastRef.current(`${CRM_SPECS[e.push.crm].name} push: ${pushProgress(e.push)}`, e.push.status === "failed" ? "error" : undefined);
          continue;
        }
        // A scheduled sync says what it did; one run from the dialog shows there.
        if (e.type === "crm_sync") {
          const t = syncToast(e.crmSync);
          if (t) toastRef.current(t.text, t.error ? "error" : undefined);
          continue;
        }
        if (e.type === "send" && e.send.status !== "running") {
          toastRef.current(e.send.summary, e.send.status === "failed" ? "error" : undefined);
          continue;
        }
        if (e.type !== "signal") continue;
        setSignalCount((n) => n + 1);
        toastRef.current(`Signal: ${e.signal.rowLabel} · ${e.signal.columnName}: ${describeChange(e.signal.previous, e.signal.value)}`);
      }
      if (runEnded) void loadCredits();
      if (batch.some((e) => e.type === "reload")) {
        // Shape changed (another tab, the API, or this tab): refetch once for the whole batch.
        void loadSnap(currentId);
        void refreshTableList.current();
        return;
      }
      live.keep(batch);
      setSnap((s) => (s && s.table.id === currentId ? applyEvents(s, batch) : s));
    };
    void subscribeSse(
      `/api/tables/${currentId}/events`,
      authHeaders(),
      (m) => {
        if (m.event !== "events") return;
        pending.push(...(JSON.parse(m.data) as TableEvent[]));
        if (!frame) frame = requestAnimationFrame(flush);
      },
      ctrl.signal,
      () => void loadSnap(currentId),
    );
    return () => {
      ctrl.abort();
      if (frame) cancelAnimationFrame(frame);
    };
  }, [currentId, loadSnap]);

  const toastRef = useRef(toast);
  toastRef.current = toast;
  const refreshTableList = useRef(loadTables);
  refreshTableList.current = loadTables;
  const providersRef = useRef<{ id: string; name: string }[]>([]);
  providersRef.current = meta?.providers ?? [];
  const columnNameRef = useRef((id: string) => id);
  columnNameRef.current = (id) => snap?.columns.find((c) => c.id === id)?.name ?? "A column";

  const viewRows = useMemo(() => (snap ? applyView(snap.rows, snap.columns, deferredView) : []), [snap, deferredView]);
  const proposalCount = useMemo(() => (snap ? countProposals(snap.rows) : 0), [snap]);
  const filtered = isFiltered(deferredView);
  const shownColumns = useMemo(() => (snap ? visibleColumns(snap.columns, deferredView) : []), [snap, deferredView]);
  const activeSaved = (savedViewId && snap?.views?.find((v) => v.id === savedViewId)) || null;

  /** Puts a saved view (or none) in the address, without adding a history entry. */
  const openSaved = useCallback((tableId: string, viewId: string | null) => {
    history.replaceState(null, "", viewId ? `#/t/${tableId}/v/${viewId}` : `#/t/${tableId}`);
    appliedView.current = viewId ? `${tableId}:${viewId}` : null;
    setSavedViewId(viewId);
  }, []);
  const applySaved = useCallback(
    (v: SavedView) => {
      setView(normalizeView(v.view));
      openSaved(v.tableId, v.id);
    },
    [setView, openSaved],
  );

  // A link to a saved view: apply it once the table (and its views) has loaded.
  useEffect(() => {
    if (!snap || !savedViewId || snap.table.id !== currentId) return;
    const key = `${snap.table.id}:${savedViewId}`;
    if (appliedView.current === key) return;
    const saved = snap.views?.find((v) => v.id === savedViewId);
    if (saved) {
      applySaved(saved);
    } else {
      openSaved(snap.table.id, null);
      toast("That saved view no longer exists: showing the whole table.", "error");
    }
  }, [snap, savedViewId, currentId, applySaved, openSaved, toast]);
  const anyRunning = snap ? Object.values(snap.runs).some((r) => r.running) : false;

  const actions: GridActions = useMemo(
    () => ({
      onEdit: (rowId, columnId, value) => {
        if (!currentId) return;
        api.editCell(currentId, rowId, columnId, value).catch(handle);
      },
      onSelectCell: (rowId, columnId) => setPanel({ rowId, columnId }),
      onRun: (columnId, mode) => {
        if (!currentId) return;
        // With a search or filter on, a run only touches the rows you can see.
        const rowIds = filtered ? viewRows.map((r) => r.id) : undefined;
        if (rowIds && rowIds.length === 0) return toast("No rows match the current filters.");
        api
          .runColumn(currentId, columnId, { mode, rowIds })
          .then((r) => {
            const text = runStartToast(r, mode ?? "empty", rowIds?.length);
            if (text) toast(text);
          })
          .catch(handle);
      },
      onStop: (columnId) => currentId && api.stopColumn(currentId, columnId).catch(handle),
      onRefreshNow: (columnId) => {
        if (!currentId) return;
        api
          .refreshColumn(currentId, columnId)
          .then((r) => toast(r.queued ? `Checking ${r.queued} rows again. Changes are marked, and signals fire if the column has one.` : "No rows have this column's inputs yet."))
          .catch(handle);
      },
      onEditColumn: (column) => setColumnDialog({ existing: column }),
      onHideColumn: (column) => setView({ ...view, hidden: [...view.hidden.filter((h) => h !== column.id), column.id] }),
      onSaveColumn: (column) => {
        if (!currentId) return;
        api.saveColumn(currentId, column.id).then((s) => toast(`Saved “${s.name}”: add it to any table from Add column → Saved.`), handle);
      },
      onBudget: (column) => setBudgetFor(column),
      onPromptHistory: (column) => setPromptFor(column),
      onDeleteColumn: (column) => {
        if (!currentId || !confirm(`Delete the column “${column.name}” and its values?`)) return;
        api
          .deleteColumn(currentId, column.id)
          .then(() => loadSnap(currentId))
          .catch(handle);
      },
      onAddColumn: () => setColumnDialog({}),
      onAddRow: () => {
        if (!currentId) return;
        api
          .addRows(currentId, 1)
          .then((rows) => setSnap((s) => (s ? { ...s, rows: [...s.rows, ...rows] } : s)))
          .then(() => refreshTableList.current())
          .catch(handle);
      },
      onToggleRow: (rowId, on) =>
        setSelected((s) => {
          const next = new Set(s);
          if (on) next.add(rowId);
          else next.delete(rowId);
          return next;
        }),
      onToggleAll: (on) => setSelected(on ? new Set(viewRows.map((r) => r.id)) : new Set()),
      onSort: (columnId, dir) => setView({ ...view, sort: dir ? { columnId, dir } : null }),
    }),
    [currentId, handle, loadSnap, toast, filtered, viewRows, view, setView],
  );

  const createTable = async () => {
    try {
      const t = await api.createTable("Untitled table");
      await loadTables();
      location.hash = `#/t/${t.id}`;
    } catch (e) {
      handle(e);
    }
  };

  const importFile = async (file: File) => {
    if (file.size > 25 * 1024 * 1024) return toast("That file is over 25 MB.", "error");
    try {
      const t = await api.importCsv(file.name.replace(/\.(csv|tsv|txt)$/i, ""), await file.text());
      await loadTables();
      location.hash = `#/t/${t.id}`;
      toast(`Imported ${t.rowCount ?? 0} rows.`);
    } catch (e) {
      handle(e);
    }
  };

  const deleteSelected = async () => {
    if (!currentId || !selected.size || !confirm(`Delete ${selected.size} row(s)?`)) return;
    try {
      await api.deleteRows(currentId, [...selected]);
      setSelected(new Set());
      setPanel(null);
      setActive(null);
      await loadSnap(currentId);
      void loadTables();
    } catch (e) {
      handle(e);
    }
  };

  const deleteTable = async () => {
    if (!snap || !confirm(`Delete the table “${snap.table.name}”? This can't be undone.`)) return;
    try {
      await api.deleteTable(snap.table.id);
      location.hash = "";
      setCurrentId(null);
      await loadTables();
    } catch (e) {
      handle(e);
    }
  };

  const rename = async (name: string) => {
    setEditingName(false);
    if (!snap || !name.trim() || name.trim() === snap.table.name) return;
    try {
      const t = await api.renameTable(snap.table.id, name.trim());
      setSnap((s) => (s ? { ...s, table: { ...s.table, name: t.name } } : s));
      void loadTables();
    } catch (e) {
      handle(e);
    }
  };

  if (needsToken) return <AccessGate />;

  const panelColumn = panel && snap?.columns.find((c) => c.id === panel.columnId);
  const panelRow = panel && snap?.rows.find((r) => r.id === panel.rowId);
  const panelRowIndex = panelRow ? snap!.rows.indexOf(panelRow) : -1;

  return (
    // The sidebar sits on the page background; the table is a raised, rounded panel beside it.
    <div className="flex h-full bg-stone-100 dark:bg-stone-50">
      <Sidebar
        tables={tables}
        currentId={currentId}
        onSelect={(id) => (location.hash = `#/t/${id}`)}
        onCreate={createTable}
        onImport={importFile}
        onImportCrm={() => setImportCrmOpen(true)}
        onImportSheet={() => setImportSheetOpen(true)}
        onImportWarehouse={() => void loadMeta().then(() => setImportWarehouseOpen(true))}
        onAsk={me?.askDust === false ? undefined : () => {
          setAgentMounted(true);
          setAgentOpen((o) => !o);
        }}
        askOpen={agentOpen}
        onFind={() => setFindOpen(true)}
        onAudience={() => setAudienceOpen("new")}
        onSettings={() => setSettingsOpen(true)}
        onSignals={() => setSignalsOpen(true)}
        signalCount={signalCount}
        collapsed={sidebarCollapsed}
        onToggle={toggleSidebar}
        canEdit={edit}
        account={me?.user ? `${me.user.name} · ${me.user.role}` : undefined}
        onPeople={() => setTeamOpen(true)}
      />
      <main className="my-2 mr-2 flex min-w-0 flex-1 flex-col overflow-hidden rounded-xl border border-stone-200/80 bg-white shadow-[0_1px_3px_rgba(28,25,23,0.05)]">
        {snap ? (
          <>
            <header className="flex items-center gap-2 border-b border-stone-200 bg-white px-4 py-2">
              {editingName ? (
                <input
                  autoFocus
                  aria-label="Table name"
                  defaultValue={snap.table.name}
                  className={`${inputClass} w-64 font-semibold`}
                  onBlur={(e) => rename(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") void rename(e.currentTarget.value);
                    if (e.key === "Escape") setEditingName(false);
                  }}
                />
              ) : (
                <h1 className="cursor-text truncate text-[15px] font-semibold" title="Click to rename" onClick={() => setEditingName(true)}>
                  {snap.table.name}
                </h1>
              )}
              <span className="text-xs text-stone-500 tabular-nums">
                {snap.rows.length === 1 ? "1 row" : `${snap.rows.length} rows`} · {snap.columns.length === 1 ? "1 column" : `${snap.columns.length} columns`}
              </span>
              {snap.columns.some((c) => isRunnable(c.type)) && (
                <button
                  onClick={() => setCreditsOpen(true)}
                  title="Provider credits spent by this table, by column and by run"
                  className="flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-xs text-stone-500 tabular-nums hover:bg-stone-200/70 hover:text-stone-900"
                >
                  <Coins size={12} /> {formatCredits(tableCredits?.total ?? 0)} used
                </button>
              )}
              <div className="ml-auto flex shrink-0 items-center gap-1.5">
                {edit && selected.size > 0 && (
                  <Button variant="danger" size="sm" onClick={deleteSelected}>
                    <Trash2 size={13} /> Delete {selected.size}
                  </Button>
                )}
                {edit && (
                  <>
                <Button size="sm" onClick={() => setColumnDialog({})}>
                  <Plus size={13} /> Column
                </Button>
                {refreshInfo && (
                  <Button size="sm" onClick={() => setRefreshOpen(true)} title="Run the query this table came from again">
                    <RefreshCw size={13} /> Refresh
                  </Button>
                )}
                <Button size="sm" onClick={() => api.runAll(snap.table.id).then(() => toast("Running every enrichment column, left to right.")).catch(handle)} disabled={anyRunning}>
                  {anyRunning ? <Loader2 size={13} className="animate-spin" /> : <Play size={13} />} Run all
                </Button>
                  </>
                )}
                {edit && (
                  <Button size="sm" onClick={() => setAutomationsOpen(true)} title="Act on rows when they come to match: add to a campaign, push to a CRM, post to a webhook">
                    <Zap size={13} /> Automations
                  </Button>
                )}
                <MenuButton
                  label="Send"
                  icon={Send}
                  items={[
                    { label: "Export CSV", icon: Download, onSelect: () => void downloadCsv(snap.table.id, snap.table.name).catch(handle) },
                    ...(edit
                      ? [
                    { label: "Push to HubSpot", icon: Send, onSelect: () => setCrmOpen("hubspot") },
                    { label: "Push to Salesforce", icon: Send, onSelect: () => setCrmOpen("salesforce") },
                    { label: "Push to Pipedrive", icon: Send, onSelect: () => setCrmOpen("pipedrive") },
                    { label: "Push to Attio", icon: Send, onSelect: () => setCrmOpen("attio") },
                    { label: "Keep in sync with a CRM", icon: RefreshCw, onSelect: () => setSyncOpen(true) },
                    { label: "Add to a campaign", icon: Megaphone, onSelect: () => setSendOpen(true) },
                    { label: "Export to Postgres", icon: Database, onSelect: () => setPgOpen(true) },
                    { label: "Export to BigQuery", icon: Database, onSelect: () => setBqOpen(true) },
                    { label: "Export to Snowflake", icon: Database, onSelect: () => setSfOpen(true) },
                    { label: "Export to Databricks", icon: Database, onSelect: () => setDbxOpen(true) },
                    { label: "Send to Fivetran", icon: Database, onSelect: () => setFivetranOpen(true) },
                    { label: "Export to Google Sheets", icon: Table2, onSelect: () => setSheetsOpen(true) },
                    { label: "Inbound webhook", icon: Webhook, onSelect: () => setHookOpen(true) },
                        ]
                      : []),
                  ]}
                />
                {me?.user && (
                  <Button size="sm" variant="ghost" aria-label="Who can see this table" title="Who can see this table" onClick={() => setShareOpen(true)}>
                    <Users size={13} />
                  </Button>
                )}
                {edit && (
                  <>
                <Button size="sm" variant="ghost" aria-label="Find duplicates" title="Find and merge duplicate rows" onClick={() => setDedupeOpen(true)} disabled={anyRunning || snap.rows.length < 2}>
                  <Copy size={13} />
                </Button>
                <Button size="sm" variant="ghost" aria-label="Delete table" onClick={deleteTable}>
                  <Trash2 size={13} />
                </Button>
                  </>
                )}
                <span aria-hidden className="mx-0.5 h-5 w-px bg-stone-200" />
                <ThemeMenu pref={themePref} theme={theme} onChange={changeTheme} />
              </div>
            </header>
            {snap.columns.length > 0 && (
              <ViewBar
                view={view}
                onChange={setView}
                columns={snap.columns}
                shown={viewRows.length}
                total={snap.rows.length}
                views={
                  <SavedViews
                    views={snap.views ?? []}
                    activeId={activeSaved?.id ?? null}
                    modified={Boolean(activeSaved) && !sameView(view, normalizeView(activeSaved!.view))}
                    columns={snap.columns}
                    onApply={applySaved}
                    onSaveNew={async (name) => {
                      const saved = await api.createView(snap.table.id, name, view);
                      await loadSnap(snap.table.id);
                      openSaved(snap.table.id, saved.id);
                      toast(`View saved: ${name}. Copy its link from the Views menu to share it.`);
                    }}
                    onUpdate={async () => {
                      await api.updateView(snap.table.id, activeSaved!.id, { view });
                      await loadSnap(snap.table.id);
                      toast(`${activeSaved!.name} updated.`);
                    }}
                    onDelete={async () => {
                      await api.deleteView(snap.table.id, activeSaved!.id);
                      openSaved(snap.table.id, null);
                      await loadSnap(snap.table.id);
                      toast(`${activeSaved!.name} deleted.`);
                    }}
                    onCopyLink={() => {
                      const link = viewLink(location.href, snap.table.id, activeSaved!.id);
                      void navigator.clipboard?.writeText(link).then(
                        () => toast(`Link to ${activeSaved!.name} copied.`),
                        () => toast(link),
                      );
                    }}
                  />
                }
              />
            )}
            {snap.audience && (
              <div role="region" aria-label="Audience" className="flex items-center gap-2 border-b border-stone-200 bg-sky-50/60 px-4 py-1.5 text-xs text-stone-700">
                <Users size={13} className="shrink-0 text-sky-700" />
                <span className="font-medium text-stone-900">Audience</span>
                <span className="truncate" title="Rows come and go as the sources change; columns you add here keep their values.">
                  {audienceSummary(snap.audience)}
                </span>
                <span className="ml-auto flex shrink-0 gap-1">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      void api
                        .refreshAudience(snap.table.id)
                        .then((a) => {
                          toast(`Refreshed: ${a.added} added, ${a.updated} updated, ${a.removed} removed.`);
                          void loadSnap(snap.table.id);
                        })
                        .catch(handle)
                    }
                  >
                    <RefreshCw size={12} /> Refresh
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setAudienceOpen("edit")}>
                    <Pencil size={12} /> Edit
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      if (!confirm(`Stop keeping “${snap.table.name}” in step with its sources? Its rows stay as they are.`)) return;
                      void api
                        .stopAudience(snap.table.id)
                        .then(() => {
                          toast(`${snap.table.name} is a plain table now.`);
                          void loadSnap(snap.table.id);
                        })
                        .catch(handle);
                    }}
                  >
                    Stop
                  </Button>
                </span>
              </div>
            )}
            {proposalCount > 0 && (
              <div role="region" aria-label="Changes to review" className="flex items-center gap-2 border-b border-stone-200 bg-violet-50/60 px-4 py-1.5 text-xs text-stone-700">
                <ShieldCheck size={13} className="shrink-0 text-violet-700" />
                <span className="font-medium text-stone-900">{proposalsText(proposalCount)}</span>
                <span className="truncate text-stone-500">New answers wait here until you approve them.</span>
                <Button size="sm" variant="ghost" className="ml-auto shrink-0" onClick={() => setReviewOpen(true)}>
                  Review
                </Button>
              </div>
            )}
            <div className="flex min-h-0 flex-1">
              {snap.columns.length === 0 ? (
                <div className="flex flex-1 items-center justify-center text-sm text-stone-500">This table has no columns.</div>
              ) : (
                <Grid
                  readOnly={!edit}
                  columns={shownColumns}
                  allColumns={snap.columns}
                  rows={viewRows}
                  runs={snap.runs}
                  spent={tableCredits?.columns}
                  refresh={snap.refresh ?? {}}
                  selected={selected}
                  active={active}
                  setActive={setActive}
                  actions={actions}
                  sort={deferredView.sort}
                  emptyText={filtered && snap.rows.length > 0 ? "No rows match your search and filters." : undefined}
                />
              )}
              {panelColumn && panelRow && meta && (
                <CellPanel
                  column={panelColumn}
                  cell={panelRow.cells[panelColumn.id]}
                  rowLabel={`Row ${panelRowIndex + 1}`}
                  meta={meta}
                  onClose={() => setPanel(null)}
                  prompts={
                    panelColumn.type === "ai"
                      ? {
                          key: `${panelColumn.id}:${JSON.stringify(panelColumn.config)}`,
                          load: () => api.promptVersions(snap.table.id, panelColumn.id),
                          open: () => setPromptFor(panelColumn),
                        }
                      : undefined
                  }
                  history={
                    isRunnable(panelColumn.type)
                      ? {
                          key: `${panelRow.id}:${panelColumn.id}:${panelRow.cells[panelColumn.id]?.status}:${panelRow.cells[panelColumn.id]?.meta?.updatedAt}`,
                          load: () => api.cellHistory(snap.table.id, panelRow.id, panelColumn.id),
                        }
                      : undefined
                  }
                  onRerun={
                    isRunnable(panelColumn.type)
                      ? () => api.runColumn(snap.table.id, panelColumn.id, { mode: "all", rowIds: [panelRow.id] }).catch(handle)
                      : undefined
                  }
                />
              )}
            </div>
          </>
        ) : (
          <>
            <div className="flex justify-end px-4 py-2">
              <ThemeMenu pref={themePref} theme={theme} onChange={changeTheme} />
            </div>
            <EmptyState loading={loading || (Boolean(currentId) && !snap)} onCreate={createTable} onImport={importFile} />
          </>
        )}
      </main>
      {agentMounted && (
        <AgentPanel
          hidden={!agentOpen}
          tableId={currentId}
          tableNames={Object.fromEntries(tables.map((t) => [t.id, t.name]))}
          onClose={() => setAgentOpen(false)}
          onOpenTasks={canAdmin(role) ? () => setTasksOpen(true) : undefined}
          onChanged={() => {
            void loadTables();
            if (currentId) void loadSnap(currentId);
          }}
        />
      )}
      {tasksOpen && (
        <TasksDialog
          onClose={() => setTasksOpen(false)}
          onRan={() => {
            void loadTables();
            if (currentId) void loadSnap(currentId);
          }}
        />
      )}

      {columnDialog && snap && meta && (
        <ColumnDialog
          tableId={snap.table.id}
          columns={snap.columns}
          rowCount={snap.rows.length}
          tables={tables}
          meta={meta}
          existing={columnDialog.existing}
          onClose={() => setColumnDialog(null)}
          onOpenSettings={() => setSettingsOpen(true)}
          onSaved={async (col, runNow) => {
            setColumnDialog(null);
            await loadSnap(snap.table.id);
            if (runNow) actions.onRun(col.id, "empty");
          }}
        />
      )}
      {signalsOpen && (
        <SignalsDialog
          tableId={currentId}
          webhook={meta?.signalWebhook ?? null}
          onClose={() => setSignalsOpen(false)}
          onLoaded={onSignalsLoaded}
          onOpen={(s) => {
            setSignalsOpen(false);
            if (s.tableId === currentId) setPanel({ rowId: s.rowId, columnId: s.columnId });
            else {
              pendingPanel.current = { tableId: s.tableId, rowId: s.rowId, columnId: s.columnId };
              location.hash = `#/t/${s.tableId}`;
            }
          }}
        />
      )}
      {pgOpen && snap && (
        <PostgresDialog
          tableId={snap.table.id}
          onClose={() => setPgOpen(false)}
          onDone={(summary) => toast(summary)}
          onOpenSettings={() => {
            setPgOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {reviewOpen && snap && (
        <ProposalsDialog
          tableId={snap.table.id}
          onClose={() => setReviewOpen(false)}
          onDone={(message) => {
            toast(message);
            void loadSnap(snap.table.id);
          }}
        />
      )}
      {audienceOpen && (
        <AudienceDialog
          tables={tables}
          audience={audienceOpen === "edit" ? (snap?.audience ?? undefined) : undefined}
          tableId={audienceOpen === "edit" ? snap?.table.id : undefined}
          onClose={() => setAudienceOpen(null)}
          onDone={(id, summary) => {
            toast(summary);
            void loadTables();
            if (id === currentId) void loadSnap(id);
            else location.hash = `#/t/${id}`;
          }}
        />
      )}
      {sfOpen && snap && (
        <SnowflakeDialog
          tableId={snap.table.id}
          onClose={() => setSfOpen(false)}
          onDone={(summary) => toast(summary)}
          onOpenSettings={() => {
            setSfOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {dbxOpen && snap && (
        <DatabricksDialog
          tableId={snap.table.id}
          onClose={() => setDbxOpen(false)}
          onDone={(summary) => toast(summary)}
          onOpenSettings={() => {
            setDbxOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {bqOpen && snap && (
        <BigQueryDialog
          tableId={snap.table.id}
          onClose={() => setBqOpen(false)}
          onDone={(summary) => toast(summary)}
          onOpenSettings={() => {
            setBqOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {fivetranOpen && snap && <FivetranDialog tableId={snap.table.id} onClose={() => setFivetranOpen(false)} onDone={(summary) => toast(summary)} />}
      {hookOpen && snap && <HookDialog tableId={snap.table.id} columns={snap.columns} onClose={() => setHookOpen(false)} />}
      {automationsOpen && snap && <AutomationsDialog tableId={snap.table.id} columns={snap.columns} onClose={() => setAutomationsOpen(false)} />}
      {budgetFor && currentId && (
        <BudgetDialog
          column={budgetFor}
          spent={tableCredits?.columns[budgetFor.id]?.credits ?? 0}
          onClose={() => setBudgetFor(null)}
          onSave={async (budget) => {
            const { budget: _old, ...rest } = budgetFor.config as typeof budgetFor.config & { budget?: number };
            await api.updateColumn(currentId, budgetFor.id, { config: (budget === undefined ? rest : { ...rest, budget }) as typeof budgetFor.config });
            await loadSnap(currentId);
            setTableCredits(await api.credits(currentId));
            toast(budget === undefined ? `${budgetFor.name}: budget removed.` : `${budgetFor.name}: runs stop at ${formatCredits(budget)}.`);
          }}
        />
      )}
      {promptFor && currentId && (
        <PromptHistoryDialog
          column={promptFor}
          load={() => api.promptVersions(currentId, promptFor.id)}
          onClose={() => setPromptFor(null)}
          onRestore={async (version) => {
            await api.restorePrompt(currentId, promptFor.id, version);
            const after = await api.promptVersions(currentId, promptFor.id);
            await loadSnap(currentId);
            toast(restoreToast(promptFor.name, version, after.current));
          }}
        />
      )}
      {sheetsOpen && snap && (
        <SheetsExportDialog
          tableId={snap.table.id}
          onClose={() => setSheetsOpen(false)}
          onDone={(summary) => toast(summary)}
          onOpenSettings={() => {
            setSheetsOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {importSheetOpen && (
        <SheetsImportDialog
          hasKey={Boolean(meta?.google?.email)}
          onClose={() => setImportSheetOpen(false)}
          onImported={(t) => {
            setImportSheetOpen(false);
            void loadTables();
            location.hash = `#/t/${t.id}`;
            toast(`Imported ${(t.rowCount ?? 0).toLocaleString("en")} rows from Google Sheets.`);
          }}
        />
      )}
      {importWarehouseOpen && (
        <WarehouseImportDialog
          where={{ postgres: meta?.postgres?.target ?? null, bigquery: meta?.google?.email ?? null, snowflake: meta?.snowflake?.source && meta.snowflake.keySource ? (meta.snowflake.target ?? "Snowflake") : null, databricks: meta?.databricks?.source && meta.databricks.tokenSource ? (meta.databricks.target ?? "Databricks") : null }}
          onClose={() => setImportWarehouseOpen(false)}
          onSettings={() => {
            setImportWarehouseOpen(false);
            setSettingsOpen(true);
          }}
          onImported={(t, from) => {
            setImportWarehouseOpen(false);
            void loadTables();
            location.hash = `#/t/${t.id}`;
            toast(`Imported ${(t.rowCount ?? 0).toLocaleString("en")} ${t.rowCount === 1 ? "row" : "rows"} from ${from}.`);
          }}
        />
      )}
      {findOpen && (
        <FindDialog
          onClose={() => setFindOpen(false)}
          onOpenSettings={() => {
            setFindOpen(false);
            setSettingsOpen(true);
          }}
          onFound={(tableId, message) => {
            setFindOpen(false);
            void loadTables();
            location.hash = `#/t/${tableId}`;
            toast(message);
          }}
        />
      )}
      {importCrmOpen && (
        <ImportCrmDialog
          crmInfo={meta?.crm ?? []}
          onClose={() => setImportCrmOpen(false)}
          onOpenSettings={() => {
            setImportCrmOpen(false);
            setSettingsOpen(true);
          }}
          onImported={(tableId, rows, label) => {
            setImportCrmOpen(false);
            void loadTables();
            location.hash = `#/t/${tableId}`;
            toast(`Imported ${rows.toLocaleString("en")} ${label}.`);
          }}
        />
      )}
      {dedupeOpen && snap && (
        <DedupeDialog
          tableId={snap.table.id}
          columns={snap.columns}
          rows={snap.rows}
          onClose={() => setDedupeOpen(false)}
          onMerged={(message) => {
            setDedupeOpen(false);
            toast(message);
          }}
        />
      )}
      {creditsOpen && snap && <CreditsDialog credits={tableCredits} columns={snap.columns} providers={meta?.providers ?? []} onClose={() => setCreditsOpen(false)} />}
      {refreshOpen && snap && refreshInfo && (
        <RefreshDialog
          tableId={snap.table.id}
          columns={snap.columns}
          refresh={refreshInfo}
          onChanged={(r) => {
            setRefreshInfo(r);
            if (r.last?.status === "done" && (r.last.added || r.last.updated)) void loadSnap(snap.table.id);
          }}
          onClose={() => setRefreshOpen(false)}
        />
      )}
      {syncOpen && snap && meta && (
        <SyncDialog
          tableId={snap.table.id}
          columns={snap.columns}
          crms={meta.crm ?? []}
          onChanged={(m) => toast(m)}
          onClose={() => setSyncOpen(false)}
          onOpenSettings={() => {
            setSyncOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {sendOpen && snap && (
        <SendDialog
          tableId={snap.table.id}
          columns={snap.columns}
          {...(selected.size > 0
            ? { rowIds: [...selected], rowCount: selected.size, scopeLabel: `the ${selected.size} selected row${selected.size === 1 ? "" : "s"}` }
            : filtered
              ? { rowIds: viewRows.map((r) => r.id), rowCount: viewRows.length, scopeLabel: `the ${viewRows.length} row${viewRows.length === 1 ? "" : "s"} in view` }
              : { rowIds: undefined, rowCount: snap.rows.length, scopeLabel: `all ${snap.rows.length} row${snap.rows.length === 1 ? "" : "s"}` })}
          onStarted={(m) => toast(m)}
          onClose={() => setSendOpen(false)}
          onOpenSettings={() => {
            setSendOpen(false);
            setSettingsOpen(true);
          }}
        />
      )}
      {crmOpen && snap && (
        <CrmDialog
          tableId={snap.table.id}
          columns={snap.columns}
          {...(selected.size > 0
            ? { rowIds: [...selected], scopeLabel: `${selected.size} selected row${selected.size === 1 ? "" : "s"}` }
            : filtered
              ? { rowIds: viewRows.map((r) => r.id), scopeLabel: `${viewRows.length} row${viewRows.length === 1 ? "" : "s"} in view` }
              : { rowIds: undefined, scopeLabel: `all ${snap.rows.length} row${snap.rows.length === 1 ? "" : "s"}` })}
          crm={crmOpen}
          info={meta?.crm?.find((c) => c.id === crmOpen)}
          onClose={() => setCrmOpen(null)}
          onOpenSettings={() => {
            setCrmOpen(null);
            setSettingsOpen(true);
          }}
        />
      )}
      {shareOpen && snap && (
        <ShareDialog tableId={snap.table.id} tableName={snap.table.name} meId={me?.user?.id} onClose={() => setShareOpen(false)} />
      )}
      {teamOpen && (
        <TeamDialog
          me={me?.user ?? null}
          onClose={() => setTeamOpen(false)}
          onChanged={() => void api.me().then(setMe).then(loadMeta).catch(handle)}
        />
      )}
      {settingsOpen && meta && (
        <SettingsDialog
          meta={meta}
          readOnly={!canAdmin(role)}
          onClose={() => setSettingsOpen(false)}
          onSaved={() => {
            setSettingsOpen(false);
            void loadMeta();
            toast("Settings saved.");
          }}
        />
      )}

      <div className="pointer-events-none fixed right-4 bottom-4 z-50 flex flex-col gap-2" role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`pointer-events-auto max-w-sm rounded-lg px-3 py-2 text-sm shadow-lg ${t.tone === "error" ? "bg-red-700 text-white" : "bg-stone-900 text-white"}`}>
            {t.text}
          </div>
        ))}
      </div>
    </div>
  );
}

function EmptyState({ loading, onCreate, onImport }: { loading: boolean; onCreate: () => void; onImport: (f: File) => void }) {
  const ref = useRef<HTMLInputElement>(null);
  if (loading) {
    return (
      <div className="flex flex-1 items-center justify-center text-stone-400">
        <Loader2 className="animate-spin" />
      </div>
    );
  }
  return (
    <div className="flex flex-1 items-center justify-center p-8">
      <div className="max-w-md text-center">
        <Wand2 className="mx-auto mb-3 text-accent" size={28} />
        <h1 className="mb-2 text-xl font-semibold">Enrich a list of leads</h1>
        <p className="mb-5 text-sm text-stone-600">
          Import a CSV with names and company websites, then add columns that find work emails, job titles and company details. Free sources run first; paid providers only see the rows they couldn't answer.
        </p>
        <div className="flex justify-center gap-2">
          <Button variant="primary" onClick={() => ref.current?.click()}>
            <Upload size={14} /> Import CSV
          </Button>
          <Button onClick={onCreate}>
            <Plus size={14} /> Blank table
          </Button>
        </div>
        <input
          ref={ref}
          type="file"
          accept=".csv,text/csv"
          className="hidden"
          aria-label="CSV file to import"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) onImport(f);
            e.target.value = "";
          }}
        />
      </div>
    </div>
  );
}
