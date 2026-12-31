import { useEffect, useState } from "react";
import { api, type CrmId, type CrmInfo, type CrmObjectName, type CrmPropertyInfo } from "../lib/api.ts";
import { CRM_SPECS, importDefaults, importTableName, parseImportLimit } from "../lib/crm.ts";
import { Loader2 } from "./icons.tsx";
import { Button, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

/** Reads contacts, companies, leads or accounts from a CRM into a new table. */
export function ImportCrmDialog({
  crmInfo,
  onImported,
  onClose,
  onOpenSettings,
}: {
  crmInfo: CrmInfo[];
  onImported: (tableId: string, rows: number, label: string) => void;
  onClose: () => void;
  onOpenSettings: () => void;
}) {
  const [crm, setCrm] = useState<CrmId>("hubspot");
  const [object, setObject] = useState<CrmObjectName>("contacts");
  const [props, setProps] = useState<CrmPropertyInfo[] | null>(null);
  const [picked, setPicked] = useState<string[]>([]);
  const [name, setName] = useState(importTableName("hubspot", "contacts"));
  const [named, setNamed] = useState(false);
  const [limit, setLimit] = useState("1,000");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const spec = CRM_SPECS[crm];
  const hasKey = Boolean(crmInfo.find((c) => c.id === crm)?.keySource);

  useEffect(() => {
    if (!named) setName(importTableName(crm, object));
    if (!hasKey) return;
    let live = true;
    setProps(null);
    setError("");
    api
      .crmProperties(crm, object)
      .then((p) => {
        if (!live) return;
        setProps(p.properties);
        setPicked(importDefaults(crm, object, p.properties));
      })
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
    // `named` is read once per CRM/object change on purpose: a name you typed is kept.
  }, [crm, object, hasKey]);

  const toggle = (field: string, on: boolean) =>
    // Keep fields in the CRM's order, so the columns come out in a predictable order.
    setPicked((cur) => (props ?? []).map((p) => p.name).filter((n) => (n === field ? on : cur.includes(n))));

  const submit = async () => {
    const parsed = parseImportLimit(limit);
    if ("error" in parsed) return setError(parsed.error);
    if (picked.length === 0) return setError("Pick at least one field to import.");
    setBusy(true);
    setError("");
    try {
      const res = await api.importFromCrm(crm, object, { name: name.trim(), fields: picked, limit: parsed.limit });
      onImported(res.table.id, res.rows, `${spec.name} ${object}`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      wide
      title="Import from a CRM"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {hasKey ? (
            <Button variant="primary" onClick={() => void submit()} disabled={busy || !props}>
              {busy && <Loader2 size={13} className="animate-spin" />}
              Import
            </Button>
          ) : (
            <Button variant="primary" onClick={onOpenSettings}>
              Open Settings
            </Button>
          )}
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        Read records into a new table to enrich them. Each row keeps its {spec.name} record ID, so pushing it back later updates that record
        instead of creating a new one.
      </p>
      <div className="grid grid-cols-2 gap-3">
        <Field label="CRM">
          <Select
            value={crm}
            onChange={(v) => {
              const next = v as CrmId;
              setCrm(next);
              setObject(CRM_SPECS[next].objects.find((o) => o.value === object) ? object : CRM_SPECS[next].objects[0]!.value);
            }}
            options={Object.entries(CRM_SPECS).map(([value, s]) => ({ value, label: s.name }))}
          />
        </Field>
        <Field label="Records">
          <Select value={object} onChange={(v) => setObject(v as CrmObjectName)} options={spec.objects.map((o) => ({ value: o.value, label: o.label }))} />
        </Field>
      </div>
      {!hasKey && (
        <p className="mb-3 rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-900">
          Add your {spec.name} {crm === "salesforce" ? "connection" : crm === "pipedrive" ? "API token" : crm === "attio" ? "access token" : "key"} in Settings first.
        </p>
      )}
      {hasKey && (
        <fieldset className="mb-3">
          <legend className="mb-1 text-xs font-medium text-stone-600">Fields to import, one column each</legend>
          {!props && !error && <Loader2 size={16} className="animate-spin text-stone-400" />}
          {props && (
            <div className="grid max-h-48 grid-cols-2 gap-x-4 gap-y-1 overflow-y-auto rounded-md border border-stone-200 p-2">
              {props.map((p) => (
                <label key={p.name} className="flex items-center gap-2 text-[13px]">
                  <input type="checkbox" checked={picked.includes(p.name)} onChange={(e) => toggle(p.name, e.target.checked)} />
                  {p.label}
                </label>
              ))}
            </div>
          )}
        </fieldset>
      )}
      <div className="grid grid-cols-2 gap-3">
        <Field label="Table name">
          <input
            className={inputClass}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              setNamed(true);
            }}
          />
        </Field>
        <Field label="Most records to import" hint="Up to 10,000; the newest first in Salesforce.">
          <input className={inputClass} inputMode="numeric" value={limit} onChange={(e) => setLimit(e.target.value)} />
        </Field>
      </div>
    </Dialog>
  );
}
