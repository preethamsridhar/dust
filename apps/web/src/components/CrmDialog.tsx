import type { Column, CrmPushSummary } from "@dust/core";
import { CircleAlert, CircleCheck, Loader2, Send } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { api, type CrmInfo, type CrmObjectName, type CrmPropertyInfo } from "../lib/api.ts";
import { pushProgress, suggestMapping } from "../lib/crm.ts";
import { Badge, Button, Dialog, ErrorText, Select } from "./ui.tsx";

const OBJECTS: { value: CrmObjectName; label: string; key: string; keyLabel: string; hint: string }[] = [
  { value: "contacts", label: "Contacts", key: "email", keyLabel: "Email", hint: "Matched by email: existing contacts are updated, new ones created." },
  {
    value: "companies",
    label: "Companies",
    key: "domain",
    keyLabel: "Company domain",
    hint: "Matched by domain: existing companies are updated, new ones created.",
  },
];

/** Push the table's rows (or the selected / filtered ones) to HubSpot as contacts or companies. */
export function CrmDialog({
  tableId,
  columns,
  rowIds,
  scopeLabel,
  hubspot,
  onClose,
  onOpenSettings,
}: {
  tableId: string;
  columns: Column[];
  /** Rows to push; undefined means every row. */
  rowIds: string[] | undefined;
  /** "all 120 rows", "3 selected rows"… */
  scopeLabel: string;
  hubspot: CrmInfo | undefined;
  onClose: () => void;
  onOpenSettings: () => void;
}) {
  const [object, setObject] = useState<CrmObjectName>("contacts");
  const [props, setProps] = useState<CrmPropertyInfo[] | null>(null);
  const [mapping, setMapping] = useState<Record<string, string>>({});
  const [writeBack, setWriteBack] = useState(true);
  const [lastPush, setLastPush] = useState<CrmPushSummary | null>(null);
  const [push, setPush] = useState<CrmPushSummary | null>(null);
  const [error, setError] = useState("");
  const hasKey = Boolean(hubspot?.keySource);
  const spec = OBJECTS.find((o) => o.value === object)!;

  // Load HubSpot's properties and this table's saved mapping for the chosen object.
  useEffect(() => {
    if (!hasKey) return;
    let live = true;
    setProps(null);
    setError("");
    Promise.all([api.hubspotProperties(object), api.crmConfig(tableId, object)])
      .then(([p, cfg]) => {
        if (!live) return;
        setProps(p.properties);
        const saved = Object.keys(cfg.mapping).length > 0;
        setMapping(saved ? cfg.mapping : suggestMapping(columns, object, p.properties));
        setWriteBack(cfg.writeBack);
        setLastPush(cfg.lastPush);
      })
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, [object, tableId, hasKey, columns]);

  // Follow a running push until it ends.
  useEffect(() => {
    if (push?.status !== "running") return;
    const timer = setInterval(() => {
      api
        .crmPush(push.id)
        .then(setPush)
        .catch(() => {});
    }, 400);
    return () => clearInterval(timer);
  }, [push?.id, push?.status]);

  const options = useMemo(
    () => (props ?? []).map((p) => ({ value: p.name, label: `${p.label}${p.label.toLowerCase() === p.name ? "" : ` (${p.name})`}` })),
    [props],
  );
  const pushable = columns.filter((c) => !/^hubspot (contact|company) id/i.test(c.name));
  const mapped = Object.values(mapping).filter(Boolean);
  const missingKey = !mapped.includes(spec.key);
  const twice = mapped.find((p, i) => mapped.indexOf(p) !== i);

  const start = async () => {
    setError("");
    try {
      const clean = Object.fromEntries(Object.entries(mapping).filter(([, p]) => p));
      setPush(await api.pushToHubspot(tableId, object, { mapping: clean, rowIds, writeBack }));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  if (!hasKey) {
    return (
      <Dialog title="Push to HubSpot" onClose={onClose} footer={<Button onClick={onClose}>Close</Button>}>
        <p className="mb-3 text-sm text-stone-700">Add a HubSpot key first. Dust pushes with your own key, straight from this server to HubSpot.</p>
        <ol className="mb-4 list-decimal space-y-1 pl-5 text-sm text-stone-600">
          <li>
            In HubSpot, go to <b>Development → Keys → Service keys</b> and create a key.
          </li>
          <li>
            Give it the scopes <code className="text-xs">crm.objects.contacts.write</code>, <code className="text-xs">crm.objects.companies.write</code>,{" "}
            <code className="text-xs">crm.schemas.contacts.read</code> and <code className="text-xs">crm.schemas.companies.read</code>.
          </li>
          <li>Paste it in Settings, or set HUBSPOT_ACCESS_TOKEN on the server.</li>
        </ol>
        <Button variant="primary" onClick={onOpenSettings}>
          Open Settings
        </Button>
      </Dialog>
    );
  }

  if (push) {
    const done = push.status !== "running";
    return (
      <Dialog
        wide
        title="Push to HubSpot"
        onClose={onClose}
        footer={
          <Button variant={done ? "primary" : "secondary"} onClick={onClose}>
            {done ? "Done" : "Hide (keeps running)"}
          </Button>
        }
      >
        <div className="mb-3 flex items-center gap-2 text-sm" role="status">
          {push.status === "running" && <Loader2 size={15} className="animate-spin text-stone-500" />}
          {push.status === "done" && <CircleCheck size={15} className="text-emerald-600" />}
          {push.status === "failed" && <CircleAlert size={15} className="text-red-600" />}
          <span className="font-medium">{pushProgress(push)}</span>
        </div>
        {push.status === "running" && (
          <div className="mb-3 h-1.5 overflow-hidden rounded-full bg-stone-100">
            <div className="h-full bg-stone-800 transition-all" style={{ width: `${push.total ? (100 * push.done) / push.total : 0}%` }} />
          </div>
        )}
        {done && push.status === "done" && writeBack && push.created + push.updated > 0 && (
          <p className="mb-3 text-sm text-stone-600">
            Each row's HubSpot record ID is in the <b>{object === "contacts" ? "HubSpot contact ID" : "HubSpot company ID"}</b> column.
          </p>
        )}
        {push.problems.length > 0 && (
          <div>
            <h3 className="mb-1 text-xs font-medium text-stone-600">Not pushed</h3>
            <ul aria-label="Rows not pushed" className="divide-y divide-stone-100 rounded-md border border-stone-200 text-sm">
              {push.problems.slice(0, 50).map((p) => (
                <li key={p.rowId} className="flex items-center gap-2 px-3 py-1.5">
                  <span className="truncate font-medium">{p.rowLabel}</span>
                  <Badge tone={p.status === "failed" ? "red" : "amber"}>{p.status}</Badge>
                  <span className="ml-auto truncate text-xs text-stone-500">{p.error}</span>
                </li>
              ))}
            </ul>
            {push.problems.length > 50 && <p className="mt-1 text-xs text-stone-500">…and {push.problems.length - 50} more.</p>}
          </div>
        )}
      </Dialog>
    );
  }

  return (
    <Dialog
      wide
      title="Push to HubSpot"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={start} disabled={!props || missingKey || Boolean(twice)}>
            <Send size={13} /> Push {scopeLabel}
          </Button>
        </>
      }
    >
      <div className="mb-3 flex items-center gap-3">
        <div role="radiogroup" aria-label="HubSpot object" className="inline-flex rounded-md border border-stone-200 p-0.5">
          {OBJECTS.map((o) => (
            <button
              key={o.value}
              role="radio"
              aria-checked={object === o.value}
              onClick={() => setObject(o.value)}
              className={`rounded px-2.5 py-1 text-xs ${object === o.value ? "bg-stone-900 text-white" : "text-stone-600 hover:bg-stone-100"}`}
            >
              {o.label}
            </button>
          ))}
        </div>
        <span className="text-xs text-stone-500">{spec.hint}</span>
      </div>
      <ErrorText>{error}</ErrorText>
      {!props && !error && <p className="py-6 text-center text-sm text-stone-400">Loading HubSpot properties…</p>}
      {props && (
        <>
          <table className="mb-3 w-full text-sm">
            <thead>
              <tr className="text-left text-xs text-stone-500">
                <th className="pb-1 font-medium">Column</th>
                <th className="pb-1 font-medium">HubSpot property</th>
              </tr>
            </thead>
            <tbody>
              {pushable.map((c) => (
                <tr key={c.id}>
                  <td className="py-1 pr-3 align-middle">{c.name}</td>
                  <td className="w-1/2 py-1">
                    <Select
                      aria-label={`HubSpot property for ${c.name}`}
                      value={mapping[c.id] ?? ""}
                      onChange={(v) => setMapping((m) => ({ ...m, [c.id]: v }))}
                      placeholder="Don't push"
                      options={options}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {missingKey && (
            <p className="mb-2 text-xs text-amber-800">
              Map a column to <b>{spec.keyLabel}</b>: HubSpot matches {object} by it.
            </p>
          )}
          {twice && <p className="mb-2 text-xs text-amber-800">"{twice}" is mapped to more than one column.</p>}
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={writeBack} onChange={(e) => setWriteBack(e.target.checked)} />
            Save each row's HubSpot record ID in a column
          </label>
          <p className="mt-2 text-xs text-stone-500">
            Empty cells are left out, so a push never clears a value in HubSpot. Values HubSpot wouldn't accept for a property's type (text in a
            number field) are left out too.
          </p>
          {lastPush && (
            <p className="mt-2 text-xs text-stone-500">
              Last push: {pushProgress(lastPush)} · {new Date(lastPush.startedAt).toLocaleString()}
            </p>
          )}
        </>
      )}
    </Dialog>
  );
}
