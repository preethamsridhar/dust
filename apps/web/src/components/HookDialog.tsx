import type { Column } from "@dust/core";
import { Check, Copy, KeyRound, Loader2, Webhook } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { api, type HookInfo } from "../lib/api.ts";
import { deliveryLine, hookUrl, secretCurl, signingSnippet } from "../lib/hook.ts";
import { Badge, Button, Dialog, ErrorText, Select } from "./ui.tsx";

function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <Button
      size="sm"
      aria-label={label}
      onClick={() => {
        void navigator.clipboard?.writeText(text).then(() => {
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        });
      }}
    >
      {done ? <Check size={13} /> : <Copy size={13} />} {done ? "Copied" : "Copy"}
    </Button>
  );
}

const code = "block w-full overflow-x-auto whitespace-pre rounded-md bg-stone-100 px-2 py-1.5 font-mono text-[11px] text-stone-800";

/** A signed URL other tools POST rows to; set up per table. */
export function HookDialog({ tableId, columns, onClose }: { tableId: string; columns: Column[]; onClose: () => void }) {
  const [hook, setHook] = useState<HookInfo | null>(null);
  const [secret, setSecret] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(() => api.hook(tableId).then(setHook).catch((e: Error) => setError(e.message)), [tableId]);
  useEffect(() => {
    void load();
    // The delivery log updates while the dialog is open.
    const timer = setInterval(() => void load(), 3000);
    return () => clearInterval(timer);
  }, [load]);

  const act = async (fn: () => Promise<HookInfo | void>) => {
    setBusy(true);
    setError("");
    try {
      const next = await fn();
      if (next) {
        if (next.enabled && next.secret) setSecret(next.secret);
        setHook(next);
      } else {
        setSecret(null);
        await load();
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const footer = <Button onClick={onClose}>Done</Button>;
  if (!hook) {
    return (
      <Dialog title="Inbound webhook" onClose={onClose} footer={footer}>
        <ErrorText>{error}</ErrorText>
        {!error && <Loader2 size={16} className="animate-spin text-stone-400" />}
      </Dialog>
    );
  }

  if (!hook.enabled) {
    return (
      <Dialog title="Inbound webhook" onClose={onClose} footer={footer}>
        <ErrorText>{error}</ErrorText>
        <p className="mb-3 text-sm text-stone-700">
          Give this table a URL that other tools (forms, Zapier, n8n, your own code) can POST rows to. Each request is checked
          against a secret only this table has, so senders never need your Dust token.
        </p>
        <p className="mb-4 text-xs text-stone-500">
          Send one JSON object, a list of them, or <code className="font-mono">{'{ "rows": [...] }'}</code>. Fields are matched to
          columns by name; nested objects become names like <code className="font-mono">company.name</code>.
        </p>
        <Button variant="primary" disabled={busy} onClick={() => act(() => api.enableHook(tableId))}>
          <Webhook size={14} /> Turn on the webhook
        </Button>
      </Dialog>
    );
  }

  const url = hookUrl(window.location.origin, hook.path);
  const textCols = columns.filter((c) => c.config.type !== "formula");
  return (
    <Dialog title="Inbound webhook" wide onClose={onClose} footer={footer}>
      <ErrorText>{error}</ErrorText>
      <h3 className="mb-1 text-xs font-medium text-stone-600">URL</h3>
      <div className="mb-3 flex items-center gap-2">
        <code className={code} aria-label="Webhook URL">
          {url}
        </code>
        <CopyButton text={url} label="Copy URL" />
      </div>

      <h3 className="mb-1 text-xs font-medium text-stone-600">Secret</h3>
      {secret ? (
        <div className="mb-1 flex items-center gap-2">
          <code className={code} aria-label="Webhook secret">
            {secret}
          </code>
          <CopyButton text={secret} label="Copy secret" />
        </div>
      ) : (
        <div className="mb-1 flex items-center gap-2 text-sm">
          <Badge>{hook.secretHint}</Badge>
          <Button size="sm" disabled={busy} onClick={() => act(() => api.rotateHook(tableId))}>
            <KeyRound size={13} /> New secret
          </Button>
        </div>
      )}
      <p className="mb-4 text-xs text-stone-500">
        {secret ? "Copy it now: it isn't shown again. " : ""}
        {hook.previousSecretUntil
          ? `The previous secret still works until ${new Date(hook.previousSecretUntil).toLocaleString()}, so senders can switch over.`
          : "A new secret works at once; the old one keeps working for 24 hours."}
      </p>

      <div className="mb-4 grid grid-cols-2 gap-3">
        <label className="block">
          <span className="mb-1 block text-xs font-medium text-stone-600">When a row is already there</span>
          <Select
            aria-label="Match rows on"
            value={hook.matchColumnId ?? ""}
            placeholder="Always add a new row"
            options={textCols.map((c) => ({ value: c.id, label: `Update the row with the same ${c.name}` }))}
            onChange={(v) => act(() => api.updateHook(tableId, { matchColumnId: v || null }))}
          />
        </label>
        <label className="flex items-end gap-2 pb-2 text-sm text-stone-700">
          <input
            type="checkbox"
            checked={hook.addColumns}
            disabled={busy}
            onChange={(e) => act(() => api.updateHook(tableId, { addColumns: e.target.checked }))}
          />
          Add a column for fields the table doesn't have
        </label>
      </div>

      <h3 className="mb-1 text-xs font-medium text-stone-600">Sign each request (recommended)</h3>
      <p className="mb-1 text-xs text-stone-500">
        <code className="font-mono">X-Dust-Signature: t=&lt;unix seconds&gt;,v1=&lt;hex HMAC-SHA256 of "t.body"&gt;</code>. Requests
        more than 5 minutes old are refused, so a captured request can't be replayed. Add{" "}
        <code className="font-mono">X-Dust-Delivery: &lt;id&gt;</code> and a resent request is only applied once.
      </p>
      <pre className={`${code} mb-3`}>{signingSnippet(url)}</pre>
      <h3 className="mb-1 text-xs font-medium text-stone-600">Or, for tools that can't sign</h3>
      <p className="mb-1 text-xs text-stone-500">
        Send the secret itself in <code className="font-mono">X-Dust-Secret</code>. Simpler but weaker: anyone who sees one request
        can send more.
      </p>
      <pre className={`${code} mb-4`}>{secretCurl(url, secret ?? "<secret>")}</pre>

      <h3 className="mb-1 text-xs font-medium text-stone-600">Recent deliveries</h3>
      {hook.deliveries.length ? (
        <ul aria-label="Recent deliveries" className="mb-4 divide-y divide-stone-100 rounded-md border border-stone-200 text-sm">
          {hook.deliveries.slice(0, 20).map((d, i) => (
            <li key={i} className="flex items-center gap-2 px-3 py-1.5">
              <Badge tone={d.status >= 400 ? "red" : "green"}>{d.status}</Badge>
              <span className="flex-1 truncate">{deliveryLine(d)}</span>
              <span className="text-xs text-stone-400">{new Date(d.at).toLocaleTimeString()}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="mb-4 text-sm text-stone-500">Nothing yet.</p>
      )}
      <Button variant="danger" size="sm" disabled={busy} onClick={() => act(() => api.disableHook(tableId))}>
        Turn off (the URL stops working)
      </Button>
    </Dialog>
  );
}
