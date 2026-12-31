import { safeHref } from "../lib/links.ts";
import { prettyJson } from "./HttpFields.tsx";
import type { Cell, CellRun, Column, PromptVersions } from "@dust/core";
import { Check, CircleSlash, Copy, ExternalLink, RotateCw, TriangleAlert, X, History } from "./icons.tsx";
import { useEffect, useState } from "react";
import type { Meta } from "../lib/api.ts";
import { alsoFound } from "../lib/cellFields.ts";
import { describeRun } from "../lib/history.ts";
import { cellPromptNote } from "../lib/prompts.ts";
import { timeAgo } from "../lib/signals.ts";
import { sourceName } from "../lib/source.ts";
import { Badge, Button, cx } from "./ui.tsx";

const OUTCOME: Record<string, { label: string; tone: "green" | "amber" | "red" | "stone" }> = {
  hit: { label: "found", tone: "green" },
  miss: { label: "no match", tone: "stone" },
  low_confidence: { label: "low confidence", tone: "amber" },
  error: { label: "error", tone: "red" },
  skipped: { label: "skipped", tone: "stone" },
};

export function CellPanel({
  column,
  cell,
  rowLabel,
  meta,
  onClose,
  onRerun,
  history,
  prompts,
}: {
  column: Column;
  cell: Cell | undefined;
  rowLabel: string;
  meta: Meta;
  onClose: () => void;
  onRerun?: () => void;
  /** Loads the cell's run history; `key` changes when the cell does, so it reloads after a run. */
  history?: { key: string; load: () => Promise<CellRun[]> };
  /** AI columns: loads the prompt versions (to tell an outdated cell), and opens the prompt history. */
  prompts?: { key: string; load: () => Promise<PromptVersions>; open: () => void };
}) {
  const [currentPrompt, setCurrentPrompt] = useState<number | undefined>(undefined);
  const promptsKey = prompts?.key;
  useEffect(() => {
    setCurrentPrompt(undefined);
    if (!prompts) return;
    let live = true;
    prompts.load().then(
      (p) => live && setCurrentPrompt(p.current),
      () => undefined,
    );
    return () => {
      live = false;
    };
    // Reload when the column's config changes (its key), not on every render.
  }, [promptsKey]);
  const [copied, setCopied] = useState(false);
  const [runs, setRuns] = useState<CellRun[] | null>(null);
  const historyKey = history?.key;
  useEffect(() => {
    if (!history) return setRuns(null);
    let live = true;
    history.load().then(
      (r) => live && setRuns(r),
      () => live && setRuns(null),
    );
    return () => {
      live = false;
    };
    // Reload when the cell changes (its key), not on every render.
  }, [historyKey]);
  const m = cell?.meta;
  const name = (id: string) => sourceName(id, meta.providers);
  const promptNote = cellPromptNote(m?.promptVersion, currentPrompt);
  const href = cell?.value ? safeHref(cell.value) : null;

  return (
    <aside className="flex w-80 shrink-0 flex-col border-l border-stone-200 bg-white" aria-label="Cell details">
      <div className="flex items-center justify-between border-b border-stone-200 px-4 py-2.5">
        <div className="min-w-0">
          <div className="truncate text-sm font-semibold">{column.name}</div>
          <div className="truncate text-xs text-stone-500">{rowLabel}</div>
        </div>
        <button aria-label="Close details" onClick={onClose} className="rounded p-1 text-stone-500 hover:bg-stone-100">
          <X size={16} />
        </button>
      </div>
      <div className="flex-1 space-y-4 overflow-y-auto px-4 py-3 text-sm">
        <section>
          <div className="mb-1 text-xs font-medium text-stone-500">Value</div>
          {cell?.value ? (
            <div className="group relative rounded-md bg-stone-50 p-2 pr-8 leading-relaxed whitespace-pre-wrap break-words">
              {href ? (
                <a className="text-sky-700 underline" href={href} target="_blank" rel="noreferrer">
                  {cell.value}
                </a>
              ) : (
                cell.value
              )}
              <button
                aria-label="Copy value"
                className="absolute top-1.5 right-1.5 rounded p-1 text-stone-400 hover:bg-stone-200 hover:text-stone-700"
                onClick={() => {
                  void navigator.clipboard.writeText(cell.value!);
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1200);
                }}
              >
                {copied ? <Check size={13} /> : <Copy size={13} />}
              </button>
            </div>
          ) : (
            <div className="flex items-center gap-1.5 text-stone-500">
              <CircleSlash size={14} /> {cell?.status === "queued" || cell?.status === "running" ? "Working…" : "Empty"}
            </div>
          )}
          {m?.previous && m.changedAt && (
            <p className="mt-2 flex gap-1.5 rounded-md bg-sky-50 p-2 text-xs text-sky-900">
              <History size={14} className="shrink-0" />
              <span>
                Changed on {new Date(m.changedAt).toLocaleDateString()} by a scheduled re-run. It was “<span className="font-medium break-all">{m.previous}</span>”.
              </span>
            </p>
          )}
          {m?.refreshError && (
            <p className="mt-2 flex gap-1.5 rounded-md bg-stone-100 p-2 text-xs text-stone-600">
              <TriangleAlert size={14} className="shrink-0" /> The last scheduled re-run didn't get an answer ({m.refreshError}), so this is the value from before.
            </p>
          )}
          {m?.lowConfidence && (
            <p className="mt-2 flex gap-1.5 rounded-md bg-amber-50 p-2 text-xs text-amber-800">
              <TriangleAlert size={14} className="shrink-0" /> No provider was confident enough; this is the best weaker answer. Check it before you use it.
            </p>
          )}
          {m?.error && (
            <p className="mt-2 flex gap-1.5 rounded-md bg-red-50 p-2 text-xs text-red-700">
              <TriangleAlert size={14} className="shrink-0" /> {m.error}
            </p>
          )}
        </section>

        {m?.provider && (
          <section className="flex flex-wrap items-center gap-2 text-xs text-stone-600">
            <span>
              Source: <strong className="text-stone-900">{name(m.provider)}</strong>
            </span>
            {m.confidence !== undefined && <Badge>confidence {m.confidence}</Badge>}
            {m.credits ? <Badge tone="amber">{m.credits} credit{m.credits === 1 ? "" : "s"}</Badge> : null}
          </section>
        )}

        {m?.score && m.score.length > 0 && (
          <section>
            <div className="mb-1.5 text-xs font-medium text-stone-500">How the score adds up</div>
            <ol className="space-y-1" aria-label="Score breakdown">
              {m.score.map((p, i) => (
                <li key={i} className={cx("flex items-center gap-2 rounded-md border px-2 py-1 text-xs", p.hit ? "border-stone-200" : "border-transparent text-stone-400")}>
                  {p.hit ? <Check size={12} className="shrink-0 text-emerald-600" /> : <X size={12} className="shrink-0" />}
                  <span className="min-w-0 flex-1 truncate" title={p.rule}>
                    {p.rule}
                  </span>
                  <span className={cx("tabular-nums", p.hit && (p.points > 0 ? "font-medium text-emerald-700" : "font-medium text-red-700"))}>
                    {p.points > 0 ? `+${p.points}` : p.points}
                  </span>
                </li>
              ))}
            </ol>
            <p className="mt-1 text-[11px] text-stone-500">Only the ticked rules count. It changes as soon as one of their cells does.</p>
          </section>
        )}

        {m?.attempts && m.attempts.length > 0 && (
          <section>
            <div className="mb-1.5 text-xs font-medium text-stone-500">Waterfall</div>
            <ol className="space-y-1.5">
              {m.attempts.map((a, i) => {
                const o = OUTCOME[a.outcome] ?? OUTCOME.miss!;
                return (
                  <li key={i} className="flex items-start gap-2 rounded-md border border-stone-200 px-2 py-1.5">
                    <span className="mt-0.5 w-4 text-xs tabular-nums text-stone-400">{i + 1}</span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium">{name(a.provider)}</span>
                        <Badge tone={o.tone}>{o.label}</Badge>
                        {a.cached && <Badge tone="blue">cached</Badge>}
                      </div>
                      {a.note && <div className="mt-0.5 text-xs text-stone-500">{a.note}</div>}
                    </div>
                    <span className="text-[11px] tabular-nums text-stone-400">{a.outcome === "skipped" ? "" : `${a.ms} ms`}</span>
                  </li>
                );
              })}
            </ol>
          </section>
        )}

        {m?.sources && m.sources.length > 0 && (
          <section>
            <div className="mb-1 text-xs font-medium text-stone-500">Sources</div>
            <ul className="space-y-1">
              {m.sources.map((s) => (
                <li key={s}>
                  <a href={safeHref(s) ?? undefined} target="_blank" rel="noreferrer" className="inline-flex max-w-full items-center gap-1 truncate text-xs text-sky-700 hover:underline">
                    <ExternalLink size={11} className="shrink-0" />
                    <span className="truncate">{s.replace(/^https?:\/\/(www\.)?/, "")}</span>
                  </a>
                </li>
              ))}
            </ul>
          </section>
        )}

        {column.config.type === "enrich" && (() => {
          const cfg = column.config;
          const rows = alsoFound(m?.fields, meta.recipes.find((r) => r.id === cfg.recipe)?.outputs ?? [], cfg.output);
          if (rows.length === 0) return null;
          return (
            <section aria-label="Also found">
              <div className="mb-1 text-xs font-medium text-stone-500">Also found</div>
              <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
                {rows.map((r) => (
                  <div key={r.label} className="contents">
                    <dt className="text-stone-500">{r.label}</dt>
                    <dd className="truncate text-stone-800">{r.value}</dd>
                  </div>
                ))}
              </dl>
            </section>
          );
        })()}

        {m?.reasoning && (
          <details open>
            <summary className="cursor-pointer text-xs font-medium text-stone-500">Reasoning</summary>
            <p className="mt-1 max-h-72 overflow-auto rounded bg-stone-50 p-2 text-xs leading-relaxed whitespace-pre-wrap text-stone-700" aria-label="Reasoning">
              {m.reasoning}
            </p>
          </details>
        )}

        {promptNote && (
          <section className={`flex flex-wrap items-center gap-x-2 gap-y-1 text-xs ${promptNote.stale ? "text-amber-700" : "text-stone-500"}`}>
            <span>{promptNote.text}</span>
            {prompts && (
              <button type="button" className="text-sky-700 hover:underline" onClick={prompts.open}>
                Prompt history
              </button>
            )}
          </section>
        )}

        {m?.raw && (
          <details>
            <summary className="cursor-pointer text-xs font-medium text-stone-500">API response</summary>
            <pre className="mt-1 max-h-72 overflow-auto rounded bg-stone-50 p-2 font-mono text-[11px] whitespace-pre-wrap text-stone-700">{prettyJson(m.raw)}</pre>
          </details>
        )}

        {runs && runs.length > 0 && (
          <section>
            <div className="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-stone-500">
              <History size={13} /> History
            </div>
            <ol className="space-y-1.5" aria-label="Run history">
              {runs.map((r, i) => {
                const line = describeRun(r, meta.providers);
                return (
                  <li key={i} className="rounded-md border border-stone-200 px-2 py-1.5">
                    <div className="flex items-center gap-1.5">
                      <Badge tone={line.tone}>{line.title}</Badge>
                      {line.by && <span className="truncate text-xs text-stone-600">{line.by}</span>}
                      <span className="ml-auto shrink-0 text-[11px] text-stone-400" title={new Date(r.at).toLocaleString()}>
                        {timeAgo(r.at)}
                      </span>
                    </div>
                    {(r.value || r.error) && (
                      <div className={`mt-1 line-clamp-2 text-xs break-words ${r.error && !r.value ? "text-red-700" : "text-stone-800"}`}>{r.value ?? r.error}</div>
                    )}
                    {line.detail && <div className="mt-0.5 text-[11px] tabular-nums text-stone-400">{line.detail}</div>}
                  </li>
                );
              })}
            </ol>
          </section>
        )}

        {m?.updatedAt && <p className="text-[11px] text-stone-400">Updated {new Date(m.updatedAt).toLocaleString()}</p>}
        {m?.checkedAt && <p className="text-[11px] text-stone-400">Last checked {new Date(m.checkedAt).toLocaleString()}</p>}
      </div>
      {onRerun && (
        <div className="border-t border-stone-200 p-3">
          <Button className="w-full" onClick={onRerun} disabled={cell?.status === "running" || cell?.status === "queued"}>
            <RotateCw size={14} /> Re-run this cell
          </Button>
        </div>
      )}
    </aside>
  );
}
