import { useRef, useState } from "react";
import { api } from "../lib/api.ts";
import type { Table } from "@dust/core";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** One read-only SQL query against the Postgres connection in Settings, as a new table. */
export function PostgresImportDialog({ target, onClose, onImported, onSettings }: { target: string | null; onClose: () => void; onImported: (t: Table) => void; onSettings: () => void }) {
  const [query, setQuery] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // a double click sends one request

  const submit = async () => {
    if (!query.trim()) return setError("Write a query, such as SELECT name, domain FROM accounts");
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onImported(await api.importPostgres({ query, name: name.trim() || undefined }));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  };

  return (
    <Dialog
      title="Import from Postgres"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {target && (
            <Button variant="primary" onClick={() => void submit()} disabled={busy}>
              {busy ? "Importing…" : "Import"}
            </Button>
          )}
        </>
      }
    >
      {target ? (
        <>
          <ErrorText>{error}</ErrorText>
          <p className="mb-3 text-sm text-stone-600">
            Runs one query on <span className="font-mono text-xs">{target}</span>, read-only, and makes a table of its rows: each result column becomes a column. Up to 50,000 rows.
          </p>
          <Field label="Query" hint="A SELECT. Ctrl+Enter imports.">
            <textarea
              className={`${inputClass} h-32 font-mono text-xs`}
              autoFocus
              spellCheck={false}
              value={query}
              placeholder="SELECT name, domain FROM accounts WHERE customer"
              onChange={(e) => {
                setQuery(e.target.value);
                setError(null);
              }}
              onKeyDown={(e) => (e.ctrlKey || e.metaKey) && e.key === "Enter" && void submit()}
            />
          </Field>
          <Field label="Table name" hint="Optional: “Postgres import” otherwise.">
            <input className={inputClass} value={name} maxLength={200} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && void submit()} />
          </Field>
        </>
      ) : (
        <p className="text-sm text-stone-600">
          Add a Postgres connection URL in{" "}
          <button className="underline" onClick={onSettings}>
            Settings
          </button>{" "}
          (or set DUST_POSTGRES_URL on the server) to import from your database.
        </p>
      )}
    </Dialog>
  );
}
