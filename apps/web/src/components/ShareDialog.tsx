import { useEffect, useState } from "react";
import { api } from "../lib/api.ts";
import { shareSummary, type SharePerson, type TableAccess } from "../lib/team.ts";
import { Button, Dialog, ErrorText, inputClass } from "./ui.tsx";

type Level = "viewer" | "editor";

/** Who can see a table: everyone in this Dust, or only people picked by its owner or an admin. */
export function ShareDialog({ tableId, tableName, meId, onClose }: { tableId: string; tableName: string; meId?: string; onClose: () => void }) {
  const [access, setAccess] = useState<TableAccess | null>(null);
  const [restricted, setRestricted] = useState(false);
  const [people, setPeople] = useState<Record<string, Level>>({});
  const [adding, setAdding] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const show = (a: TableAccess) => {
    setAccess(a);
    setRestricted(a.restricted);
    setPeople(Object.fromEntries(a.people.map((p) => [p.id, p.level ?? "viewer"])));
  };
  useEffect(() => {
    api
      .tableAccess(tableId)
      .then(show)
      .catch((e: Error) => setError(e.message));
  }, [tableId]);

  const save = async () => {
    setBusy(true);
    setError("");
    try {
      show(await api.setTableAccess(tableId, { restricted, people: Object.entries(people).map(([id, level]) => ({ id, level })) }));
      onClose();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const can = access?.canChange === true;
  const everyone = access?.everyone ?? [];
  const byId = new Map<string, SharePerson>([...everyone, ...(access?.people ?? [])].map((p) => [p.id, p]));
  const ownerId = access?.owner?.id ?? (access && !access.restricted ? meId : undefined);
  const addable = everyone.filter((p) => !(p.id in people) && p.id !== ownerId);
  const label = (p: SharePerson | undefined, id: string) => (id === meId ? "You" : p ? p.name || p.email : id);

  return (
    <Dialog
      title={`Who can see ${tableName}`}
      onClose={onClose}
      footer={
        can ? (
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" onClick={save} disabled={busy}>
              Save
            </Button>
          </>
        ) : (
          <Button onClick={onClose}>Done</Button>
        )
      }
    >
      {error && <ErrorText>{error}</ErrorText>}
      {access && !can && (
        <p className="text-sm">
          {shareSummary(access, meId)} <span className="text-stone-500">Its owner or an admin can change that.</span>
        </p>
      )}
      {access && can && (
        <div className="space-y-3 text-sm">
          <fieldset className="space-y-1.5">
            <legend className="sr-only">Who can see it</legend>
            <label className="flex items-center gap-2">
              <input type="radio" name="share" checked={!restricted} onChange={() => setRestricted(false)} />
              Everyone in this Dust
            </label>
            <label className="flex items-center gap-2">
              <input type="radio" name="share" checked={restricted} onChange={() => setRestricted(true)} />
              Only people I pick (and admins)
            </label>
          </fieldset>
          {restricted && (
            <>
              <ul aria-label="Shared with" className="divide-y divide-stone-200 rounded-lg border border-stone-200">
                <li className="flex items-center gap-2 px-3 py-2">
                  <span className="min-w-0 flex-1 truncate">{ownerId ? label(byId.get(ownerId) ?? access.owner ?? undefined, ownerId) : "Admins"}</span>
                  <span className="text-[13px] text-stone-500">{ownerId ? "owner" : "everything"}</span>
                </li>
                {Object.entries(people).map(([id, level]) => (
                  <li key={id} className="flex items-center gap-2 px-3 py-2">
                    <span className="min-w-0 flex-1 truncate">{label(byId.get(id), id)}</span>
                    <select
                      aria-label={`Access for ${byId.get(id)?.email ?? id}`}
                      className="h-7 w-24 rounded-md border border-stone-300 bg-white px-1.5 text-[13px]"
                      value={level}
                      onChange={(e) => setPeople({ ...people, [id]: e.target.value as Level })}
                    >
                      <option value="viewer">viewer</option>
                      <option value="editor">editor</option>
                    </select>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        const next = { ...people };
                        delete next[id];
                        setPeople(next);
                      }}
                    >
                      Remove
                    </Button>
                  </li>
                ))}
              </ul>
              {addable.length > 0 && (
                <div className="flex gap-2">
                  <select aria-label="Person to share with" className={inputClass} value={adding} onChange={(e) => setAdding(e.target.value)}>
                    <option value="">Pick a person…</option>
                    {addable.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name ? `${p.name} (${p.email})` : p.email}
                      </option>
                    ))}
                  </select>
                  <Button
                    disabled={!adding}
                    onClick={() => {
                      setPeople({ ...people, [adding]: "viewer" });
                      setAdding("");
                    }}
                  >
                    Add
                  </Button>
                </div>
              )}
              <p className="text-[13px] text-stone-500">
                Nobody else sees it in their list, and Ask Dust is off for them. People never get more than their role in this Dust: a viewer stays a
                viewer.
              </p>
            </>
          )}
        </div>
      )}
    </Dialog>
  );
}
