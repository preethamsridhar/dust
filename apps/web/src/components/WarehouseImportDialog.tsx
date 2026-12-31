import { useRef, useState } from "react";
import { api } from "../lib/api.ts";
import type { Table } from "@dust/core";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

export type Warehouse = "postgres" | "bigquery" | "snowflake" | "databricks";

const WAREHOUSES: Record<Warehouse, { label: string; placeholder: string; setup: string; run: (body: { query: string; name?: string }) => Promise<Table> }> = {
  postgres: {
    label: "Postgres",
    placeholder: "SELECT name, domain FROM accounts WHERE customer",
    setup: "Add a Postgres connection URL in Settings (or set DUST_POSTGRES_URL on the server) to import from your database.",
    run: api.importPostgres,
  },
  bigquery: {
    label: "BigQuery",
    placeholder: "SELECT name, domain FROM `sales.accounts` WHERE customer",
    setup: "Add a Google service account key in Settings (the same key Google Sheets uses) to import from BigQuery.",
    run: api.importBigQuery,
  },
  snowflake: {
    label: "Snowflake",
    placeholder: "SELECT NAME, DOMAIN FROM SALES.ACCOUNTS WHERE CUSTOMER",
    setup: "Add a Snowflake connection and private key in Settings to import from Snowflake.",
    run: api.importSnowflake,
  },
  databricks: {
    label: "Databricks",
    placeholder: "SELECT name, domain FROM main.sales.accounts WHERE customer",
    setup: "Add a Databricks SQL warehouse and an access token in Settings to import from Databricks.",
    run: api.importDatabricks,
  },
};

/**
 * One read-only SQL query against a warehouse as a new table. `where` says where each connected
 * warehouse points (null when it isn't set up).
 */
export function WarehouseImportDialog({ where, onClose, onImported, onSettings }: { where: Record<Warehouse, string | null>; onClose: () => void; onImported: (t: Table, from: string) => void; onSettings: () => void }) {
  const [source, setSource] = useState<Warehouse>((Object.keys(WAREHOUSES) as Warehouse[]).find((k) => where[k]) ?? "postgres");
  const [query, setQuery] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // a double click sends one request
  const w = WAREHOUSES[source];
  const target = where[source];

  const submit = async () => {
    if (!query.trim()) return setError("Write a query, such as " + w.placeholder);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onImported(await w.run({ query, name: name.trim() || undefined }), w.label);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  };

  return (
    <Dialog
      title="Import from a warehouse"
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
      <Field label="Source">
        <select
          className={inputClass}
          value={source}
          onChange={(e) => {
            setSource(e.target.value as Warehouse);
            setError(null);
          }}
        >
          {(Object.keys(WAREHOUSES) as Warehouse[]).map((k) => (
            <option key={k} value={k}>
              {WAREHOUSES[k].label}
              {where[k] ? "" : " (not set up)"}
            </option>
          ))}
        </select>
      </Field>
      {target ? (
        <>
          <ErrorText>{error}</ErrorText>
          <p className="mb-3 text-sm text-stone-600">
            Runs one query {source === "bigquery" ? "as" : "on"} <span className="font-mono text-xs">{target}</span>, read-only, and makes a table of its rows: each result column becomes a column. Up to 50,000 rows.
            {source === "bigquery" && " BigQuery bills the service account's project for the bytes the query scans."}
            {source === "snowflake" && " Snowflake bills the warehouse time it takes."}
            {source === "databricks" && " Databricks bills the warehouse time it takes."}
          </p>
          <Field label="Query" hint="A SELECT. Ctrl+Enter imports.">
            <textarea
              className={`${inputClass} h-32 font-mono text-xs`}
              autoFocus
              spellCheck={false}
              value={query}
              placeholder={w.placeholder}
              onChange={(e) => {
                setQuery(e.target.value);
                setError(null);
              }}
              onKeyDown={(e) => (e.ctrlKey || e.metaKey) && e.key === "Enter" && void submit()}
            />
          </Field>
          <Field label="Table name" hint={`Optional: “${w.label} import” otherwise.`}>
            <input className={inputClass} value={name} maxLength={200} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && void submit()} />
          </Field>
        </>
      ) : (
        <p className="text-sm text-stone-600">
          {w.setup}{" "}
          <button className="underline" onClick={onSettings}>
            Open Settings
          </button>
        </p>
      )}
    </Dialog>
  );
}
