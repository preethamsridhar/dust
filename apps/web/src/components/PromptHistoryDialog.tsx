import type { Column, PromptVersions } from "@dust/core";
import { useEffect, useState } from "react";
import { promptChanges, versionSettings } from "../lib/prompts.ts";
import { timeAgo } from "../lib/signals.ts";
import { Badge, Button, Dialog, ErrorText } from "./ui.tsx";

/** An AI column's prompt versions, newest first: what each asked, what changed, how many cells it filled; restore any of them. */
export function PromptHistoryDialog({
  column,
  load,
  onRestore,
  onClose,
}: {
  column: Column;
  load: () => Promise<PromptVersions>;
  /** Restores a version; resolves once the column uses it. */
  onRestore: (version: number) => Promise<void>;
  onClose: () => void;
}) {
  const [data, setData] = useState<PromptVersions | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<number | null>(null);

  useEffect(() => {
    let live = true;
    load().then(
      (d) => live && setData(d),
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [column.id]);

  const restore = async (version: number) => {
    setBusy(version);
    try {
      await onRestore(version);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(null);
    }
  };

  return (
    <Dialog title={`Prompt history for ${column.name}`} onClose={onClose} wide footer={<Button onClick={onClose}>Close</Button>}>
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        Every change to this column's prompt, model, effort or web search is kept. Restoring one makes it the newest version; cells keep their values until
        you run the column again.
      </p>
      {!data && !error && <p className="text-sm text-stone-500">Loading…</p>}
      {data && (
        <ol className="space-y-2" aria-label="Prompt versions">
          {data.versions.map((v, i) => {
            const current = v.version === data.current;
            const changes = promptChanges(v, data.versions[i + 1]);
            return (
              <li key={v.version} className="rounded-md border border-stone-200 px-3 py-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-sm font-semibold tabular-nums">v{v.version}</span>
                  {current && <Badge tone="green">current</Badge>}
                  {changes && <span className="text-xs text-stone-500">{changes}</span>}
                  <span className="ml-auto text-[11px] text-stone-400" title={new Date(v.createdAt).toLocaleString()}>
                    {timeAgo(v.createdAt)}
                  </span>
                </div>
                <pre className="mt-1.5 max-h-40 overflow-auto rounded bg-stone-50 p-2 font-mono text-xs whitespace-pre-wrap text-stone-800">{v.prompt}</pre>
                <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                  {versionSettings(v).map((s) => (
                    <Badge key={s}>{s}</Badge>
                  ))}
                  <span className="text-xs text-stone-500 tabular-nums">
                    {v.cells ?? 0} cell{v.cells === 1 ? "" : "s"} filled with it
                  </span>
                  {!current && (
                    <Button size="sm" className="ml-auto" onClick={() => void restore(v.version)} disabled={busy !== null}>
                      {busy === v.version ? "Restoring…" : `Restore v${v.version}`}
                    </Button>
                  )}
                </div>
              </li>
            );
          })}
        </ol>
      )}
    </Dialog>
  );
}
