import { useEffect, useMemo, useState } from "react";
import type { Column, Row } from "@dust/core";
import { api } from "../lib/api.ts";
import { guessDupColumns, mergeToast, previewLine, type DupPreview } from "../lib/dedupe.ts";
import { Badge, Button, Dialog, ErrorText } from "./ui.tsx";

const SHOWN = 20;

/** Find rows that match on some columns, see what a merge would keep and drop, and merge them. */
export function DedupeDialog({
  tableId,
  columns,
  rows,
  onClose,
  onMerged,
}: {
  tableId: string;
  columns: Column[];
  rows: Row[];
  onClose: () => void;
  onMerged: (message: string) => void;
}) {
  const [keys, setKeys] = useState<string[]>(() => guessDupColumns(columns));
  const [preview, setPreview] = useState<DupPreview | null>(null);
  const [skipped, setSkipped] = useState<Set<string>>(new Set());
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setPreview(null);
    setSkipped(new Set());
    setError("");
    if (keys.length === 0) return;
    let live = true;
    api
      .duplicates(tableId, keys)
      .then((p) => live && setPreview(p))
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, [tableId, keys]);

  const byId = useMemo(() => new Map(rows.map((r) => [r.id, r])), [rows]);
  const names = useMemo(() => new Map(columns.map((c) => [c.id, c.name])), [columns]);
  const summary = (rowId: string) => {
    const row = byId.get(rowId);
    const values = columns.map((c) => row?.cells[c.id]?.value).filter((v) => v !== undefined && v !== null && String(v).trim() !== "");
    return values.slice(0, 4).map(String).join(" · ") || "(empty row)";
  };

  const groups = preview?.groups ?? [];
  const picked = groups.filter((g) => !skipped.has(g.keep));
  const merge = async () => {
    setBusy(true);
    setError("");
    try {
      // With every group listed, merge exactly the ones still ticked; past 500 groups, merge them all.
      const res = await api.mergeDuplicates(tableId, keys, preview?.more ? undefined : picked.map((g) => g.rows));
      onMerged(mergeToast(res));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      wide
      title="Find duplicates"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={busy || picked.length === 0} onClick={merge}>
            {preview?.more ? `Merge all ${groups.length + preview.more} groups` : `Merge ${picked.length} ${picked.length === 1 ? "group" : "groups"}`}
          </Button>
        </>
      }
    >
      <div role="group" aria-label="Match on" className="mb-3">
        <p className="mb-1 text-xs font-medium text-stone-600">Rows are duplicates when these columns all match (case, spaces, www. and URL paths aside)</p>
        <div className="flex flex-wrap gap-x-4 gap-y-1">
          {columns.map((c) => (
            <label key={c.id} className="flex items-center gap-1.5 text-[13px]">
              <input
                type="checkbox"
                checked={keys.includes(c.id)}
                onChange={(e) => setKeys(e.target.checked ? columns.filter((x) => x.id === c.id || keys.includes(x.id)).map((x) => x.id) : keys.filter((k) => k !== c.id))}
              />
              {c.name}
            </label>
          ))}
        </div>
      </div>
      {keys.length === 0 && <p className="text-sm text-stone-500">Pick the columns that identify a duplicate, such as an email or a website.</p>}
      {keys.length > 0 && !preview && !error && <p className="text-sm text-stone-400">Looking…</p>}
      {error && <ErrorText>{error}</ErrorText>}
      {preview && (
        <>
          <p className="mb-3 text-sm text-stone-600" aria-live="polite">
            {previewLine(preview)}
          </p>
          <ol className="space-y-2" aria-label="Duplicate groups">
            {groups.slice(0, SHOWN).map((g, i) => (
              <li key={g.keep} className="rounded-lg border border-stone-200 px-3 py-2 text-[13px]">
                {!preview.more && (
                  <label className="mb-1 flex items-center gap-1.5 text-xs text-stone-500">
                    <input
                      type="checkbox"
                      aria-label={`Merge group ${i + 1}`}
                      checked={!skipped.has(g.keep)}
                      onChange={() => {
                        const next = new Set(skipped);
                        if (next.has(g.keep)) next.delete(g.keep);
                        else next.add(g.keep);
                        setSkipped(next);
                      }}
                    />
                    Group {i + 1}
                  </label>
                )}
                {g.rows.map((id) => (
                  <div key={id} className="flex items-center gap-2 truncate">
                    {id === g.keep ? <Badge tone="green">keep</Badge> : <Badge>merge in</Badge>}
                    <span className="truncate">{summary(id)}</span>
                  </div>
                ))}
                {g.conflicts.map((c) => (
                  <p key={c.rowId + c.columnId} className="mt-1 text-xs text-amber-700">
                    {names.get(c.columnId)}: keeps “{c.kept}”, drops “{c.dropped}”
                  </p>
                ))}
              </li>
            ))}
          </ol>
          {groups.length > SHOWN && <p className="mt-2 text-xs text-stone-500">and {groups.length - SHOWN + (preview.more ?? 0)} more groups.</p>}
        </>
      )}
    </Dialog>
  );
}
