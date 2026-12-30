import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api.ts";
import { checkSheetLink, sheetExportToast, type SheetsInfo } from "../lib/sheets.ts";
import { timeAgo } from "../lib/signals.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Writes a table into a Google Sheet's tab, replacing what's there; remembers where. */
export function SheetsExportDialog({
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
  const [info, setInfo] = useState<SheetsInfo | null>(null);
  const [link, setLink] = useState("");
  const [tab, setTab] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends one request

  useEffect(() => {
    let live = true;
    api.sheetsInfo(tableId).then(
      (i) => {
        if (!live) return;
        setInfo(i);
        setLink(i.last?.url ?? "");
        setTab(i.last?.tab ?? i.defaultTab);
      },
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [tableId]);

  const submit = async () => {
    const bad = checkSheetLink(link);
    if (bad) return setError(bad);
    if (inFlight.current) return;
    if (!tab.trim()) return setError("Name the tab to write to.");
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onDone(sheetExportToast(await api.exportToSheets(tableId, { url: link.trim(), tab: tab.trim() })));
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      inFlight.current = false;
      setBusy(false);
    }
  };
  const enter = (e: React.KeyboardEvent) => e.key === "Enter" && void submit();

  const configured = info?.configured ?? false;
  return (
    <Dialog
      title="Export to Google Sheets"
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
          Writing to Google Sheets needs a Google service account: create one in Google Cloud, add a JSON key, and paste it in Settings (or set DUST_GOOGLE_SERVICE_ACCOUNT on the server).
        </p>
      )}
      {info && configured && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            Share the sheet with <strong className="font-medium break-words text-stone-900">{info.email}</strong> as an editor. Every row goes into the tab, with the column names
            first; the tab is created if it doesn&apos;t exist and replaced if it does. Values stay as text, so nothing turns into a formula.
          </p>
          <Field label="Google Sheet link">
            <input
              className={inputClass}
              value={link}
              placeholder="https://docs.google.com/spreadsheets/d/…/edit"
              onChange={(e) => {
                setLink(e.target.value);
                setError(null);
              }}
              onKeyDown={enter}
            />
          </Field>
          <Field label="Tab" hint={info.last ? `Last exported ${timeAgo(info.last.at)}: ${info.last.rows} rows to ${info.last.tab}.` : "Created if it doesn't exist."}>
            <input className={inputClass} value={tab} maxLength={100} onChange={(e) => setTab(e.target.value)} onKeyDown={enter} />
          </Field>
        </>
      )}
    </Dialog>
  );
}
