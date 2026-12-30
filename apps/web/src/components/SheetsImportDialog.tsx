import { useRef, useState } from "react";
import { api } from "../lib/api.ts";
import { checkSheetLink } from "../lib/sheets.ts";
import type { Table } from "@dust/core";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** A Google Sheet's tab, as a new table. */
export function SheetsImportDialog({ hasKey, onClose, onImported }: { hasKey: boolean; onClose: () => void; onImported: (t: Table) => void }) {
  const [link, setLink] = useState("");
  const [tab, setTab] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends one request

  const submit = async () => {
    const bad = checkSheetLink(link);
    if (bad) return setError(bad);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onImported(await api.importSheet({ url: link.trim(), tab: tab.trim() || undefined, name: name.trim() || undefined }));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      inFlight.current = false;
      setBusy(false);
    }
  };
  const enter = (e: React.KeyboardEvent) => e.key === "Enter" && void submit();

  return (
    <Dialog
      title="Import from Google Sheets"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy}>
            {busy ? "Importing…" : "Import"}
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        The tab&apos;s first row becomes the column names.{" "}
        {hasKey
          ? "Share the sheet with the service account in Settings, or with anyone with the link."
          : "The sheet must be shared with anyone with the link (or add a Google service account in Settings to read private sheets)."}
      </p>
      <Field label="Google Sheet link" hint="Open the tab you want and copy the link from the address bar.">
        <input
          className={inputClass}
          autoFocus
          value={link}
          placeholder="https://docs.google.com/spreadsheets/d/…/edit#gid=0"
          onChange={(e) => {
            setLink(e.target.value);
            setError(null);
          }}
          onKeyDown={enter}
        />
      </Field>
      {hasKey && (
        <Field label="Tab" hint="Optional: a tab's name, instead of the one in the link.">
          <input className={inputClass} value={tab} onChange={(e) => setTab(e.target.value)} onKeyDown={enter} />
        </Field>
      )}
      <Field label="Table name" hint="Optional: the tab's name, else “Google Sheet”.">
        <input className={inputClass} value={name} maxLength={200} onChange={(e) => setName(e.target.value)} onKeyDown={enter} />
      </Field>
    </Dialog>
  );
}
