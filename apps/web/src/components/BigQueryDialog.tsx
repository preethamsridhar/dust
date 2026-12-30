import { useEffect, useRef, useState } from "react";
import { api, type BQExportInfo } from "../lib/api.ts";
import { bqTargetText, parseBQTarget } from "../lib/bqexport.ts";
import { exportSummary } from "../lib/pgexport.ts";
import { timeAgo } from "../lib/signals.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Copies a table into a BigQuery table with the Google service account: rows by their Dust id, so exporting again updates it. */
export function BigQueryDialog({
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
  const [info, setInfo] = useState<BQExportInfo | null>(null);
  const [target, setTarget] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends one export

  useEffect(() => {
    let live = true;
    api.bqExportInfo(tableId).then(
      (i) => {
        if (!live) return;
        setInfo(i);
        setTarget(bqTargetText(i.last ?? { dataset: i.defaultDataset, table: i.defaultTable }));
      },
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [tableId]);

  const submit = async () => {
    const t = parseBQTarget(target);
    if ("error" in t) return setError(t.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onDone(exportSummary(await api.exportToBigQuery(tableId, t)));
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
      title="Export to BigQuery"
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
      <ErrorText>{error}</ErrorText>
      {info && !configured && (
        <p className="text-sm text-stone-600">
          Add a Google service account key in Settings (the same one Google Sheets uses) to export tables to BigQuery. Give it the BigQuery Data Editor and BigQuery
          Job User roles on your project.
        </p>
      )}
      {info && configured && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            Copies every row into a BigQuery table{info.project ? (
              <>
                {" "}
                in <strong className="font-medium text-stone-900">{info.project}</strong>
              </>
            ) : null}{" "}
            as <strong className="font-medium text-stone-900">{info.email}</strong>, one STRING column per column, keyed by <code>dust_row_id</code>. Exporting again
            updates it with one MERGE: changed rows are updated, new ones added and deleted ones removed. Columns you add in BigQuery are left alone.
          </p>
          <Field
            label="BigQuery table"
            hint={info.last ? `Last exported ${timeAgo(info.last.at)}: ${info.last.rows} rows.` : "dataset.table, or project.dataset.table. Both are created if they don't exist."}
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
