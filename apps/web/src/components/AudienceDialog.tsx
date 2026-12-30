import type { SavedView, Table } from "@dust/core";
import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api.ts";
import { audienceRequest, keyChoices, type Audience, type AudienceForm } from "../lib/audience.ts";
import { Plus, X } from "./icons.tsx";
import { Button, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

/**
 * Makes an audience (a new table kept in step with the rows of other tables) or changes one: its
 * sources, each narrowed by a saved view or not, and the column rows are matched on.
 */
export function AudienceDialog({
  tables,
  audience,
  tableId,
  onDone,
  onClose,
}: {
  tables: Table[];
  /** The audience being changed; absent to make a new one. */
  audience?: Audience;
  /** The audience's own table, when changing one (it can't be its own source). */
  tableId?: string;
  onDone: (id: string, summary: string) => void;
  onClose: () => void;
}) {
  const creating = !audience;
  const [form, setForm] = useState<AudienceForm>(() => ({
    name: "",
    key: audience?.key ?? "",
    sources: audience?.sources.map((s) => ({ tableId: s.tableId, viewId: s.viewId ?? "" })) ?? [{ tableId: "", viewId: "" }],
  }));
  const [columns, setColumns] = useState<Record<string, string[]>>({});
  const [views, setViews] = useState<Record<string, SavedView[]>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);

  // Each picked table's columns (for the key) and saved views (to narrow it), loaded once.
  const picked = form.sources.map((s) => s.tableId).filter(Boolean);
  const pickedKey = [...new Set(picked)].sort().join(",");
  useEffect(() => {
    let live = true;
    for (const id of pickedKey ? pickedKey.split(",") : []) {
      if (columns[id]) continue;
      Promise.all([api.columns(id), api.views(id)]).then(
        ([cols, vs]) => {
          if (!live) return;
          setColumns((c) => ({ ...c, [id]: cols.map((col) => col.name) }));
          setViews((v) => ({ ...v, [id]: vs }));
        },
        (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
      );
    }
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- columns is a cache filled here
  }, [pickedKey]);

  const choices = keyChoices(picked, columns);
  // The first choice that looks like an email or a domain, once the sources are known.
  useEffect(() => {
    if (!choices.length) return;
    // A key typed in another case shows as the column it names.
    const same = choices.find((c) => c.trim().toLowerCase() === form.key.trim().toLowerCase());
    if (form.key && same && same !== form.key) return setForm((f) => ({ ...f, key: same }));
    if (form.key) return;
    const guess = choices.find((c) => /e-?mail/i.test(c)) ?? choices.find((c) => /domain|website/i.test(c));
    if (guess) setForm((f) => ({ ...f, key: guess }));
  }, [choices, form.key]);

  const setSource = (i: number, patch: Partial<AudienceForm["sources"][number]>) => {
    setError(null);
    setForm((f) => ({ ...f, sources: f.sources.map((s, j) => (j === i ? { ...s, ...patch } : s)) }));
  };

  const submit = async () => {
    const req = audienceRequest(form, creating, tables);
    if ("error" in req) return setError(req.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError(null);
    try {
      if (creating) {
        const made = await api.createAudience(req as { name: string; key: string; sources: { tableId: string; viewId?: string }[] });
        onDone(made.id, `Made the audience ${made.name}: ${made.audience.rows} row${made.audience.rows === 1 ? "" : "s"}.`);
      } else {
        const a = await api.updateAudience(tableId!, req);
        onDone(tableId!, `Audience updated: ${a.rows} row${a.rows === 1 ? "" : "s"} (${a.added} added, ${a.removed} removed).`);
      }
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      inFlight.current = false;
      setBusy(false);
    }
  };

  const tableOptions = tables.filter((t) => t.id !== tableId).map((t) => ({ value: t.id, label: t.name }));
  return (
    <Dialog
      title={creating ? "New audience" : "Edit audience"}
      onClose={onClose}
      wide
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy}>
            {busy ? (creating ? "Making…" : "Saving…") : creating ? "Make audience" : "Save"}
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        An audience is a table that keeps itself in step with the rows of other tables: rows that match come in, rows that stop matching leave, merged on
        one column. Columns you add to it (enrichments, notes) keep their values.
      </p>
      {creating && (
        <Field label="Audience name">
          <input className={inputClass} value={form.name} placeholder="Hot leads" onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))} />
        </Field>
      )}
      <div role="group" aria-label="Sources" className="mb-3">
        <p className="mb-1.5 text-xs font-medium text-stone-700">Rows from</p>
        <ul className="space-y-1.5">
          {form.sources.map((s, i) => (
            <li key={i} className="flex items-center gap-1.5">
              <div className="flex-1">
                <Select
                  aria-label={`Source ${i + 1} table`}
                  value={s.tableId}
                  placeholder="Pick a table"
                  options={tableOptions}
                  onChange={(v) => setSource(i, { tableId: v, viewId: "" })}
                />
              </div>
              <div className="flex-1">
                <Select
                  aria-label={`Source ${i + 1} rows`}
                  value={s.viewId}
                  options={[{ value: "", label: "All rows" }, ...(views[s.tableId] ?? []).map((v) => ({ value: v.id, label: `Saved view: ${v.name}` }))]}
                  onChange={(v) => setSource(i, { viewId: v })}
                />
              </div>
              <button
                type="button"
                aria-label={`Remove source ${i + 1}`}
                disabled={form.sources.length === 1}
                onClick={() => setForm((f) => ({ ...f, sources: f.sources.filter((_, j) => j !== i) }))}
                className="grid h-7 w-7 place-items-center rounded-md text-stone-500 hover:bg-stone-100 disabled:opacity-30"
              >
                <X size={14} />
              </button>
            </li>
          ))}
        </ul>
        {form.sources.length < 10 && (
          <button
            type="button"
            onClick={() => setForm((f) => ({ ...f, sources: [...f.sources, { tableId: "", viewId: "" }] }))}
            className="mt-1.5 inline-flex items-center gap-1 text-xs font-medium text-stone-600 hover:text-stone-900"
          >
            <Plus size={12} /> Add a source
          </button>
        )}
      </div>
      <Field
        label="Match rows on"
        hint={
          picked.length && !choices.length && picked.every((id) => columns[id])
            ? "The picked tables share no column: rename one so they have a column (an email, say) in common."
            : "A column every source has, like Email or Domain. Rows with the same value become one row; the first source's values win."
        }
      >
        <Select value={form.key} placeholder="Pick a column" options={choices.map((c) => ({ value: c, label: c }))} onChange={(v) => setForm((f) => ({ ...f, key: v }))} />
      </Field>
    </Dialog>
  );
}
