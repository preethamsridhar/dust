import { useEffect, useRef, useState } from "react";
import { api, type FivetranLastSend } from "../lib/api.ts";
import { fivetranBody, fivetranSummary } from "../lib/fivetran.ts";
import { timeAgo } from "../lib/signals.ts";
import { Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** Sends every row to a Fivetran Webhooks connection, which loads them into the warehouse it writes to. */
export function FivetranDialog({ tableId, onDone, onClose }: { tableId: string; onDone: (summary: string) => void; onClose: () => void }) {
  const [last, setLast] = useState<FivetranLastSend | null | undefined>(undefined);
  const [form, setForm] = useState({ url: "", header: "", secret: "" });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false); // Enter pressed twice sends once

  useEffect(() => {
    let live = true;
    api.fivetranInfo(tableId).then(
      (i) => {
        if (!live) return;
        setLast(i.last);
        if (i.last) setForm({ url: i.last.url, header: i.last.header, secret: "" });
      },
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [tableId]);

  const set = (k: keyof typeof form) => (e: { target: { value: string } }) => {
    setForm((f) => ({ ...f, [k]: e.target.value }));
    setError(null);
  };

  const submit = async () => {
    const body = fivetranBody(form, last);
    if ("error" in body) return setError(body.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      onDone(fivetranSummary(await api.exportToFivetran(tableId, body)));
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      inFlight.current = false;
      setBusy(false);
    }
  };

  const enter = (e: { key: string }) => e.key === "Enter" && void submit();
  const savedSecret = !!last?.hasSecret && last.header === form.header.trim() && last.url === form.url.trim();
  return (
    <Dialog
      title="Send to Fivetran"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={last === undefined || busy}>
            {busy ? "Sending…" : "Send"}
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        Sends every row to a Fivetran <strong className="font-medium text-stone-900">Webhooks</strong> connection, which loads them into the warehouse it writes to
        (Redshift, Snowflake, BigQuery, Databricks and the rest) on its next sync. Each row is one JSON object with your column names, plus{" "}
        <code>_dust_row_id</code> and <code>_dust_exported_at</code>: Fivetran only appends, so keep the latest copy of each row.
      </p>
      <Field label="Webhook URL" hint={last ? `Last sent ${timeAgo(last.at)}: ${last.rows} rows.` : "From the connection's setup form in Fivetran: https://webhooks.fivetran.com/webhooks/…"}>
        <input className={inputClass} value={form.url} onChange={set("url")} onKeyDown={enter} placeholder="https://webhooks.fivetran.com/webhooks/…" />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Secret header" hint="Only if the connection uses Token Based authentication.">
          <input className={inputClass} value={form.header} onChange={set("header")} onKeyDown={enter} placeholder="X-Dust-Secret" />
        </Field>
        <Field label="Secret" hint={savedSecret ? "Saved: leave empty to keep it." : undefined}>
          <input className={inputClass} type="password" value={form.secret} onChange={set("secret")} onKeyDown={enter} autoComplete="off" />
        </Field>
      </div>
    </Dialog>
  );
}
