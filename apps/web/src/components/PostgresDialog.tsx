import { useEffect, useRef, useState } from "react";
import { api, type PgExportInfo } from "../lib/api.ts";
import { exportSummary, parseTarget, targetText } from "../lib/pgexport.ts";
import { timeAgo } from "../lib/signals.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Copies a table into a Postgres table: rows by their Dust id, so exporting again updates it. */
export function PostgresDialog({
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
  const [info, setInfo] = useState<PgExportInfo | null>(null);
  const [target, setTarget] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends one export

  useEffect(() => {
    let live = true;
    api.pgExportInfo(tableId).then(
      (i) => {
        if (!live) return;
        setInfo(i);
        setTarget(i.last ? targetText(i.last) : i.defaultTable);
      },
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [tableId]);

  const submit = async () => {
    const t = parseTarget(target);
    if ("error" in t) return setError(t.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onDone(exportSummary(await api.exportToPostgres(tableId, t)));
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
      title="Export to Postgres"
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
        <p className="text-sm text-stone-600">Add a Postgres connection URL in Settings (or set DUST_POSTGRES_URL on the server) to export tables to your database.</p>
      )}
      {info && configured && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            Copies every row into a Postgres table on <strong className="font-medium text-stone-900">{info.target}</strong>, one text column per column, keyed by{" "}
            <code>dust_row_id</code>. Exporting again updates it: changed rows are updated, new ones added and deleted ones removed. Columns you add in Postgres are
            left alone.
          </p>
          <Field label="Postgres table" hint={info.last ? `Last exported ${timeAgo(info.last.at)}: ${info.last.rows} rows.` : "A table, or schema.table. Created if it doesn't exist."}>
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
