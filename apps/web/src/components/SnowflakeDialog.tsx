import { useEffect, useRef, useState } from "react";
import { api, type SFExportInfo } from "../lib/api.ts";
import { exportSummary } from "../lib/pgexport.ts";
import { parseSFTarget, sfTargetText } from "../lib/sfexport.ts";
import { timeAgo } from "../lib/signals.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Copies a table into a Snowflake table, signed in with a key pair: rows by their Dust id, so exporting again updates it. */
export function SnowflakeDialog({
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
  const [info, setInfo] = useState<SFExportInfo | null>(null);
  const [target, setTarget] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends one export

  useEffect(() => {
    let live = true;
    api.sfExportInfo(tableId).then(
      (i) => {
        if (!live) return;
        setInfo(i);
        setTarget(sfTargetText(i.last ?? { schema: i.defaultSchema, table: i.defaultTable }));
      },
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [tableId]);

  const submit = async () => {
    const t = parseSFTarget(target);
    if ("error" in t) return setError(t.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onDone(exportSummary(await api.exportToSnowflake(tableId, t)));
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
      title="Export to Snowflake"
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
          Add a Snowflake connection and a private key in Settings to export tables to Snowflake. Dust signs in with the key, never a password; Settings shows the
          statement that gives its public half to the user.
        </p>
      )}
      {info && configured && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            Copies every row into a table in <strong className="font-medium text-stone-900">{info.database}</strong> as{" "}
            <strong className="font-medium text-stone-900">{info.user}</strong>, one VARCHAR column per column, keyed by <code>DUST_ROW_ID</code>. Exporting again
            updates it in one transaction: changed rows are updated, new ones added and deleted ones removed. Columns you add in Snowflake are left alone.
          </p>
          <Field
            label="Snowflake table"
            hint={
              info.last ? `Last exported ${timeAgo(info.last.at)}: ${info.last.rows} rows.` : "SCHEMA.TABLE, or DATABASE.SCHEMA.TABLE. The schema and table are created if they don't exist."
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
