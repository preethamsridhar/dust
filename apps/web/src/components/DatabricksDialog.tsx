import { useEffect, useRef, useState } from "react";
import { api, type DBXExportInfo } from "../lib/api.ts";
import { exportSummary } from "../lib/pgexport.ts";
import { dbxTargetText, parseDBXTarget } from "../lib/dbxexport.ts";
import { timeAgo } from "../lib/signals.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Copies a table into a Databricks Delta table through a SQL warehouse: rows by their Dust id, so exporting again updates it. */
export function DatabricksDialog({
  tableId,
  onDone,
  onOpenSettings,
  onClose,
}: {
  tableId: string;
  onDone: (summary: string) => void;
  onOpenSettings: () => void;
  onClose: () => void;
}) {
  const [info, setInfo] = useState<DBXExportInfo | null>(null);
  const [target, setTarget] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends one export

  useEffect(() => {
    let live = true;
    api.dbxExportInfo(tableId).then(
      (i) => {
        if (!live) return;
        setInfo(i);
        setTarget(dbxTargetText(i.last ?? { schema: i.defaultSchema, table: i.defaultTable }));
      },
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [tableId]);

  const submit = async () => {
    const t = parseDBXTarget(target);
    if ("error" in t) return setError(t.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onDone(exportSummary(await api.exportToDatabricks(tableId, t)));
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      inFlight.current = false;
      setBusy(false);
    }
  };

  const configured = info?.configured ?? false;
  return (
    <Dialog
      title="Export to Databricks"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {info && !configured ? (
            <Button variant="primary" onClick={onOpenSettings}>
              Open Settings
            </Button>
          ) : (
            <Button variant="primary" onClick={() => void submit()} disabled={!info || busy}>
              {busy ? "Exporting…" : "Export"}
            </Button>
          )}
        </>
      }
    >
      <ErrorText>{error ?? info?.problem ?? null}</ErrorText>
      {info && !configured && (
        <p className="text-sm text-stone-600">
          Add a Databricks SQL warehouse and an access token in Settings to export tables to Databricks.
        </p>
      )}
      {info && configured && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            Copies every row into a Delta table in the <strong className="font-medium text-stone-900">{info.catalog}</strong> catalog on{" "}
            <strong className="font-medium text-stone-900">{info.host}</strong>, one STRING column per column, keyed by <code>dust_row_id</code>. Exporting again
            updates it in one MERGE: changed rows are updated, new ones added and deleted ones removed. Columns you add in Databricks are left alone.
          </p>
          <Field
            label="Databricks table"
            hint={
              info.last ? `Last exported ${timeAgo(info.last.at)}: ${info.last.rows} rows.` : "schema.table, or catalog.schema.table. The schema and table are created if they don't exist."
            }
          >
            <input
              className={inputClass}
              value={target}
              onChange={(e) => {
                setTarget(e.target.value);
                setError(null);
              }}
              onKeyDown={(e) => e.key === "Enter" && void submit()}
            />
          </Field>
        </>
      )}
    </Dialog>
  );
}
