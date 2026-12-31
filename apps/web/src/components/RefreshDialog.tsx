import type { Column } from "@dust/core";
import { useState } from "react";
import { api } from "../lib/api.ts";
import { SYNC_EVERY } from "../lib/crmsync.ts";
import { refreshLine, WAREHOUSE_NAMES, type WarehouseRefresh } from "../lib/refresh.ts";
import { Loader2, RefreshCw } from "./icons.tsx";
import { Button, Dialog, ErrorText, Field, Select } from "./ui.tsx";

/** Refreshes a table imported from a warehouse: its query runs again, now or on a schedule. */
export function RefreshDialog({
  tableId,
  columns,
  refresh,
  onChanged,
  onClose,
}: {
  tableId: string;
  columns: Column[];
  refresh: WarehouseRefresh;
  onChanged: (r: WarehouseRefresh) => void;
  onClose: () => void;
}) {
  const [key, setKey] = useState(refresh.key);
  const [every, setEvery] = useState<string>(refresh.every);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"save" | "run" | null>(null);
  const name = WAREHOUSE_NAMES[refresh.source];
  const dirty = key !== refresh.key || every !== refresh.every;
  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e));

  const save = async () => {
    setBusy("save");
    setError(null);
    try {
      onChanged(await api.setWarehouseRefresh(tableId, { key, every }));
    } catch (e) {
      fail(e);
    } finally {
      setBusy(null);
    }
  };
  const run = async () => {
    setBusy("run");
    setError(null);
    try {
      if (dirty) await api.setWarehouseRefresh(tableId, { key, every });
      onChanged(await api.runWarehouseRefresh(tableId));
    } catch (e) {
      fail(e);
    } finally {
      setBusy(null);
    }
  };

  return (
    <Dialog
      title={`Refresh from ${name}`}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Done</Button>
          <Button onClick={() => void save()} disabled={!dirty || busy !== null}>
            {busy === "save" && <Loader2 size={13} className="animate-spin" />} Save
          </Button>
          <Button variant="primary" onClick={() => void run()} disabled={!key || busy !== null}>
            {busy === "run" ? <Loader2 size={13} className="animate-spin" /> : <RefreshCw size={13} />} Refresh now
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-2 text-sm text-stone-600">
        Runs the query this table came from again. New rows are added (auto-run columns then enrich them), changed values are updated and new columns added. Rows the query no longer returns stay, and a blank never clears a cell.
      </p>
      <pre aria-label="Query" className="mb-3 max-h-32 overflow-auto rounded-md border border-stone-200 bg-stone-50 px-2.5 py-2 text-xs whitespace-pre-wrap text-stone-700">
        {refresh.query}
      </pre>
      <Field label="Match rows on" hint="The column whose values tell rows apart.">
        <Select aria-label="Match rows on" value={key} onChange={setKey} placeholder="Pick a column" options={columns.filter((c) => c.config.type !== "formula").map((c) => ({ value: c.name, label: c.name }))} />
      </Field>
      <Field label="Schedule" hint={`${name} bills the warehouse time each refresh takes.`}>
        <Select aria-label="Schedule" value={every} onChange={setEvery} options={[{ value: "", label: "Off: only when I refresh" }, ...SYNC_EVERY.map((e) => ({ value: e.value, label: e.label }))]} />
      </Field>
      <p className="text-xs text-stone-500">{refreshLine(refresh)}</p>
      {refresh.last && (
        <p role="status" className={refresh.last.status === "failed" ? "mt-1 text-xs text-red-700" : "mt-1 text-xs text-stone-700"}>
          {refresh.last.summary}
        </p>
      )}
    </Dialog>
  );
}
