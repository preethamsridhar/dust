import { HTTP_METHODS, type Column, type HttpConfig, type HttpMethod } from "@dust/core";
import { KeyRound, Loader2, Play, Plus, X } from "lucide-react";
import { useRef, useState } from "react";
import { api, type HttpPreview } from "../lib/api.ts";
import { Button, cx, Field, inputClass } from "./ui.tsx";

export type HttpDraft = Omit<HttpConfig, "autoRun">;

export const EMPTY_HTTP: HttpDraft = { method: "GET", url: "", headers: [], body: "", extract: "" };

const sendsBody = (m: HttpMethod) => m === "POST" || m === "PUT" || m === "PATCH";

/** Request editor for HTTP columns, with a one-row test run. */
export function HttpFields({
  tableId,
  columns,
  secrets,
  value,
  onChange,
}: {
  tableId: string;
  columns: Column[];
  secrets: string[];
  value: HttpDraft;
  onChange: (v: HttpDraft) => void;
}) {
  const urlRef = useRef<HTMLInputElement>(null);
  const bodyRef = useRef<HTMLTextAreaElement>(null);
  const [focus, setFocus] = useState<"url" | "body">("url");
  const [preview, setPreview] = useState<HttpPreview | null>(null);
  const [testing, setTesting] = useState(false);
  const set = (patch: Partial<HttpDraft>) => onChange({ ...value, ...patch });

  // Clicking a chip inserts {{Name}} at the cursor of the URL or body, whichever was used last.
  const insert = (token: string) => {
    const el = focus === "body" && sendsBody(value.method) ? bodyRef.current : urlRef.current;
    const key = el === bodyRef.current ? "body" : "url";
    const text = (key === "body" ? value.body : value.url) ?? "";
    const at = el?.selectionStart ?? text.length;
    set({ [key]: text.slice(0, at) + token + text.slice(el?.selectionEnd ?? at) });
    requestAnimationFrame(() => {
      el?.focus();
      el?.setSelectionRange(at + token.length, at + token.length);
    });
  };

  const test = async () => {
    setTesting(true);
    setPreview(null);
    try {
      setPreview(await api.httpPreview(tableId, { type: "http", ...value }));
    } catch (e) {
      setPreview({ error: e instanceof Error ? e.message : String(e) });
    } finally {
      setTesting(false);
    }
  };

  return (
    <>
      <div className="mb-3 flex gap-2">
        <label className="w-28 shrink-0">
          <span className="mb-1 block text-xs font-medium text-stone-600">Method</span>
          <select aria-label="Method" className={inputClass} value={value.method} onChange={(e) => set({ method: e.target.value as HttpMethod })}>
            {HTTP_METHODS.map((m) => (
              <option key={m}>{m}</option>
            ))}
          </select>
        </label>
        <label className="min-w-0 flex-1">
          <span className="mb-1 block text-xs font-medium text-stone-600">URL</span>
          <input
            ref={urlRef}
            aria-label="URL"
            className={cx(inputClass, "font-mono text-[13px]")}
            placeholder="https://api.example.com/companies?domain={{Domain}}"
            value={value.url}
            onFocus={() => setFocus("url")}
            onChange={(e) => set({ url: e.target.value })}
          />
        </label>
      </div>

      <div className="-mt-1 mb-3 flex flex-wrap items-center gap-1">
        <span className="mr-1 text-xs text-stone-500">Insert:</span>
        {columns.map((c) => (
          <button key={c.id} onClick={() => insert(`{{${c.name}}}`)} className="rounded border border-stone-200 bg-stone-50 px-1.5 py-0.5 font-mono text-[11px] text-stone-700 hover:border-stone-400">
            {`{{${c.name}}}`}
          </button>
        ))}
        {secrets.map((s) => (
          <button
            key={s}
            title={`Value of DUST_SECRET_${s} on the server`}
            onClick={() => insert(`{{secret:${s}}}`)}
            className="flex items-center gap-1 rounded border border-amber-200 bg-amber-50 px-1.5 py-0.5 font-mono text-[11px] text-amber-900 hover:border-amber-400"
          >
            <KeyRound size={10} /> {`{{secret:${s}}}`}
          </button>
        ))}
      </div>

      <div className="mb-3">
        <span className="mb-1 block text-xs font-medium text-stone-600">Headers</span>
        <ul className="space-y-1.5">
          {value.headers.map((h, i) => (
            <li key={i} className="flex gap-2">
              <input
                aria-label={`Header ${i + 1} name`}
                className={cx(inputClass, "w-44! shrink-0 font-mono text-[13px]")}
                placeholder="Authorization"
                value={h.name}
                onChange={(e) => set({ headers: value.headers.map((x, k) => (k === i ? { ...x, name: e.target.value } : x)) })}
              />
              <input
                aria-label={`Header ${i + 1} value`}
                className={cx(inputClass, "min-w-0 flex-1 font-mono text-[13px]")}
                placeholder={secrets[0] ? `Bearer {{secret:${secrets[0]}}}` : "Bearer {{secret:MY_API_KEY}}"}
                value={h.value}
                onChange={(e) => set({ headers: value.headers.map((x, k) => (k === i ? { ...x, value: e.target.value } : x)) })}
              />
              <button aria-label={`Remove header ${i + 1}`} className="rounded p-1 text-stone-400 hover:bg-stone-100 hover:text-stone-800" onClick={() => set({ headers: value.headers.filter((_, k) => k !== i) })}>
                <X size={14} />
              </button>
            </li>
          ))}
        </ul>
        <button onClick={() => set({ headers: [...value.headers, { name: "", value: "" }] })} className="mt-1.5 flex items-center gap-1 text-xs font-medium text-stone-600 hover:text-stone-900">
          <Plus size={13} /> Add header
        </button>
        <p className="mt-1.5 text-xs text-stone-500">
          Put API keys in <code className="font-mono">{"{{secret:NAME}}"}</code>: the server fills it from the <code className="font-mono">DUST_SECRET_NAME</code> environment variable, so the
          key is never saved in the table or shown here.
          {secrets.length === 0 && " No DUST_SECRET_ variables are set yet."}
        </p>
      </div>

      {sendsBody(value.method) && (
        <Field label="Body" hint="JSON bodies get row values escaped for you.">
          <textarea
            ref={bodyRef}
            aria-label="Body"
            className={cx(inputClass, "h-24 py-1.5 font-mono text-[13px] leading-snug")}
            placeholder={'{"domain": "{{Domain}}"}'}
            value={value.body ?? ""}
            onFocus={() => setFocus("body")}
            onChange={(e) => set({ body: e.target.value })}
          />
        </Field>
      )}

      <Field label="Value to keep" hint="A path into the JSON answer, like data.company.name or items[0].id. Leave empty to keep the whole response.">
        <input aria-label="Extract path" className={cx(inputClass, "font-mono text-[13px]")} placeholder="data.company.name" value={value.extract ?? ""} onChange={(e) => set({ extract: e.target.value })} />
      </Field>

      <div className="mb-3 rounded-md border border-stone-200">
        <div className="flex items-center gap-2 border-b border-stone-100 px-3 py-2">
          <Button size="sm" onClick={test} disabled={testing || !value.url.trim()}>
            {testing ? <Loader2 size={13} className="animate-spin" /> : <Play size={13} />} Test on first row
          </Button>
          <span className="text-xs text-stone-500">Calls the API once with the first row that has every value it needs. Nothing is saved.</span>
        </div>
        {preview && (
          <div className="space-y-1.5 px-3 py-2 text-xs" aria-live="polite">
            {preview.rowLabel && <div className="text-stone-500">{preview.rowLabel}</div>}
            {preview.url && <div className="truncate font-mono text-stone-500">{preview.url}</div>}
            {preview.error ? (
              <div className="text-red-700">{preview.error}</div>
            ) : preview.missing ? (
              <div className="text-stone-600">Missing: {preview.missing.join(", ")}</div>
            ) : (
              <div>
                <span className="text-stone-500">Value: </span>
                <span className={cx("font-medium", preview.value ? "text-stone-900" : "text-stone-400")}>{preview.value ?? "nothing at that path"}</span>
              </div>
            )}
            {preview.raw && (
              <details open={!preview.value}>
                <summary className="cursor-pointer text-stone-500">Response {preview.status ? `(HTTP ${preview.status})` : ""}</summary>
                <pre className="mt-1 max-h-48 overflow-auto rounded bg-stone-50 p-2 font-mono text-[11px] whitespace-pre-wrap text-stone-700">{prettyJson(preview.raw)}</pre>
              </details>
            )}
          </div>
        )}
      </div>
    </>
  );
}

export function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}
