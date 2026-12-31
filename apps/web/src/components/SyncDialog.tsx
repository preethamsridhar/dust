import type { Column } from "@dust/core";
import { useEffect, useState } from "react";
import { api, type CrmId, type CrmInfo, type CrmObjectName } from "../lib/api.ts";
import { CRM_SPECS } from "../lib/crm.ts";
import { guessSync, SYNC_EVERY, syncLine, syncRequest, type CrmSyncForm, type CrmSyncInfo, type SyncEvery } from "../lib/crmsync.ts";
import { Button, Dialog, ErrorText, Field, Select } from "./ui.tsx";

/** Keeps the table and a HubSpot, Salesforce, Pipedrive or Attio object in step on a schedule. */
export function SyncDialog({
  tableId,
  columns,
  crms,
  onChanged,
  onOpenSettings,
  onClose,
}: {
  tableId: string;
  columns: Column[];
  crms: CrmInfo[];
  onChanged: (message: string) => void;
  onOpenSettings: () => void;
  onClose: () => void;
}) {
  const ready = crms.filter((c) => c.keySource);
  const [sync, setSync] = useState<CrmSyncInfo | null | undefined>(undefined);
  const [form, setForm] = useState<CrmSyncForm>(() => guessSync(columns));
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e));

  useEffect(() => {
    let live = true;
    api.crmSync(tableId).then((s) => {
      if (!live) return;
      setSync(s);
      if (s) setForm({ crm: s.crm, object: s.object, every: s.every, pull: s.pull, push: s.push });
      else if (ready.length > 0 && !ready.some((c) => c.id === form.crm)) setForm((f) => ({ ...f, crm: ready[0]!.id, object: CRM_SPECS[ready[0]!.id].objects[0]!.value }));
    }, fail);
    return () => {
      live = false;
    };
  }, [tableId]);

  const set = (change: Partial<CrmSyncForm>) => {
    setForm((f) => ({ ...f, ...change }));
    setError(null);
  };
  const changed = !sync || sync.crm !== form.crm || sync.object !== form.object || sync.every !== form.every || sync.pull !== form.pull || sync.push !== form.push;
  const spec = CRM_SPECS[form.crm];
  const object = spec.objects.find((o) => o.value === form.object) ?? spec.objects[0]!;

  const act = async (fn: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await fn();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const save = () =>
    act(async () => {
      const built = syncRequest(form);
      if (!built.ok) throw new Error(built.error);
      const s = await api.setCrmSync(tableId, built.request);
      setSync(s);
      onChanged(`${syncLine(s)} The first sync is ${new Date(s.nextRunAt).toLocaleString()}.`);
    });
  const runNow = () =>
    act(async () => {
      const s = await api.runCrmSync(tableId);
      setSync(s);
    });
  const turnOff = () =>
    act(async () => {
      await api.clearCrmSync(tableId);
      setSync(null);
      onChanged("CRM sync off.");
    });

  if (ready.length === 0) {
    return (
      <Dialog
        title="Keep in sync with a CRM"
        onClose={onClose}
        footer={
          <>
            <Button onClick={onClose}>Close</Button>
            <Button variant="primary" onClick={onOpenSettings}>
              Open Settings
            </Button>
          </>
        }
      >
        <p className="text-sm text-stone-600">Add a HubSpot, Salesforce, Pipedrive or Attio key in Settings, then keep this table and your CRM in step on a schedule.</p>
      </Dialog>
    );
  }

  return (
    <Dialog
      title="Keep in sync with a CRM"
      onClose={onClose}
      footer={
        <>
          {sync && (
            <Button variant="danger" onClick={() => void turnOff()} disabled={busy}>
              Turn off
            </Button>
          )}
          <Button onClick={onClose}>Close</Button>
          {sync && !changed ? (
            <Button variant="primary" onClick={() => void runNow()} disabled={busy}>
              {busy ? "Syncing…" : "Sync now"}
            </Button>
          ) : (
            <Button variant="primary" onClick={() => void save()} disabled={busy || sync === undefined}>
              {sync ? "Save" : "Turn on"}
            </Button>
          )}
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        Runs on a schedule, so the table and the CRM stay in step without importing or pushing by hand.
      </p>
      <div className="grid grid-cols-3 gap-3">
        <Field label="CRM">
          <Select
            aria-label="CRM"
            value={form.crm}
            onChange={(v) => set({ crm: v as CrmId, object: CRM_SPECS[v as CrmId].objects[0]!.value })}
            options={ready.map((c) => ({ value: c.id, label: c.name }))}
          />
        </Field>
        <Field label="Object">
          <Select aria-label="CRM object" value={form.object} onChange={(v) => set({ object: v as CrmObjectName })} options={spec.objects.map((o) => ({ value: o.value, label: o.label }))} />
        </Field>
        <Field label="Sync">
          <Select aria-label="Sync every" value={form.every} onChange={(v) => set({ every: v as SyncEvery })} options={SYNC_EVERY.map((e) => ({ value: e.value, label: e.label }))} />
        </Field>
      </div>
      <label className="mt-1 flex items-start gap-2 text-sm text-stone-800">
        <input type="checkbox" className="mt-1" checked={form.pull} onChange={(e) => set({ pull: e.target.checked })} />
        <span>
          Pull new and changed {object.label.toLowerCase()} into this table
          <span className="block text-xs text-stone-500">
            Matched by the {object.idColumn} column, which importing from {spec.name} adds. New records become rows, so auto-run columns enrich them; a blank never clears a cell.
          </span>
        </span>
      </label>
      <label className="mt-2 flex items-start gap-2 text-sm text-stone-800">
        <input type="checkbox" className="mt-1" checked={form.push} onChange={(e) => set({ push: e.target.checked })} />
        <span>
          Push this table to {spec.name}
          <span className="block text-xs text-stone-500">With the column mapping from its last push (Send → Push to {spec.name}); the CRM's values for those fields are overwritten.</span>
        </span>
      </label>
      {sync && (
        <div className="mt-3 rounded-md border border-stone-200 bg-stone-50 p-2 text-xs text-stone-600" aria-label="Sync status">
          <div className="font-medium text-stone-800">{syncLine(sync)}</div>
          <div>Next sync {new Date(sync.nextRunAt).toLocaleString()}</div>
          {sync.last && (
            <div className={sync.last.status === "failed" ? "text-red-700" : undefined}>
              Last sync {new Date(sync.last.at).toLocaleString()}: {sync.last.summary}
            </div>
          )}
        </div>
      )}
    </Dialog>
  );
}
