import type { Column } from "@dust/core";
import { useCallback, useEffect, useState } from "react";
import { api, type CrmId, type CrmObjectName } from "../lib/api.ts";
import { automationBody, describeAction, runLine, sendActionFrom, type Automation, type AutomationDraft, type AutomationRun, type FlowItem, type TableFlow } from "../lib/automations.ts";
import { describeCondition } from "../lib/condition.ts";
import { CRM_SPECS } from "../lib/crm.ts";
import { timeAgo } from "../lib/signals.ts";
import { ConditionFields } from "./ConditionFields.tsx";
import { Loader2, Megaphone, Plus, Send, Trash2, Webhook, Zap } from "./icons.tsx";
import { Badge, Button, cx, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

const KINDS = [
  { value: "send", label: "Add to a campaign", icon: Megaphone },
  { value: "crm", label: "Push to a CRM", icon: Send },
  { value: "webhook", label: "Post to a webhook", icon: Webhook },
] as const;

const CRM_OPTIONS = (Object.keys(CRM_SPECS) as CrmId[]).flatMap((crm) =>
  CRM_SPECS[crm].objects.map((o) => ({ value: `${crm}:${o.value}`, label: `${CRM_SPECS[crm].name} ${o.label.toLowerCase()}` })),
);

const fresh = (): AutomationDraft => ({
  name: "",
  condition: { match: "all", rules: [] },
  kind: "send",
  send: null,
  crm: "hubspot",
  object: "contacts",
  url: "",
  existing: false,
});

function Log({ tableId, id }: { tableId: string; id: string }) {
  const [runs, setRuns] = useState<AutomationRun[] | null>(null);
  useEffect(() => {
    void api.automationLog(tableId, id).then(setRuns, () => setRuns([]));
  }, [tableId, id]);
  if (runs === null) return <p className="mt-2 text-xs text-stone-400">Loading…</p>;
  if (runs.length === 0) return <p className="mt-2 text-xs text-stone-500">Nothing yet.</p>;
  return (
    <ul className="mt-2 space-y-1 text-xs" aria-label="Automation log">
      {runs.map((r, i) => (
        <li key={i} className="flex gap-2">
          <span className="w-20 shrink-0 text-stone-400">{timeAgo(new Date(r.at).toISOString())}</span>
          <Badge tone={r.status === "failed" ? "red" : r.status === "done" ? "green" : "blue"}>{r.rows === 1 ? "1 row" : `${r.rows} rows`}</Badge>
          <span className="text-stone-700">{r.detail}</span>
        </li>
      ))}
    </ul>
  );
}

function FlowColumn({ title, items, empty }: { title: string; items: FlowItem[]; empty: string }) {
  return (
    <div className="min-w-0 flex-1" role="group" aria-label={title}>
      <p className="mb-1 text-[11px] font-semibold uppercase tracking-wide text-stone-500">{title}</p>
      {items.length === 0 ? (
        <p className="text-xs text-stone-400">{empty}</p>
      ) : (
        <ul className="space-y-1">
          {items.map((it, i) => (
            <li key={i} className="rounded border border-stone-200 bg-white px-2 py-1 text-xs text-stone-700">
              {it.column && <span className="font-medium text-stone-900">{it.column}: </span>}
              {it.text}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** How rows reach the table, what fills its columns in on its own, and where they go: read-only. */
function Flow({ flow }: { flow: TableFlow }) {
  return (
    <section aria-label="How rows flow" className="mb-3 flex gap-2 rounded-md border border-stone-200 bg-stone-50 p-2.5">
      <FlowColumn title="Rows come in" items={flow.in} empty="Imports and rows added by hand" />
      <span aria-hidden className="self-center text-stone-400">→</span>
      <FlowColumn title="Filled in on their own" items={flow.steps} empty="No auto-run or formula columns" />
      <span aria-hidden className="self-center text-stone-400">→</span>
      <FlowColumn title="Rows go out" items={flow.out} empty="No automations yet" />
    </section>
  );
}

/** A table's automations: when a row comes to match, add it to a campaign, push it to a CRM or post it to a webhook, once. */
export function AutomationsDialog({ tableId, columns, onClose }: { tableId: string; columns: Column[]; onClose: () => void }) {
  const [list, setList] = useState<Automation[] | null>(null);
  const [flow, setFlow] = useState<TableFlow | null>(null);
  const [draft, setDraft] = useState<AutomationDraft | null>(null);
  const [openLog, setOpenLog] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(
    () =>
      Promise.all([api.automations(tableId), api.flow(tableId)])
        .then(([l, f]) => {
          setList(l);
          setFlow(f);
        })
        .catch((e: Error) => setError(e.message)),
    [tableId],
  );
  useEffect(() => {
    void load();
    // Counts and the last run update while the dialog is open.
    const timer = setInterval(() => void load(), 3000);
    return () => clearInterval(timer);
  }, [load]);

  const startNew = () => {
    setError("");
    const d = fresh();
    setDraft(d);
    // A campaign automation keeps adding to the table's last campaign, with the same fields.
    void api.lastSend(tableId).then((s) => setDraft((cur) => (cur ? { ...cur, send: sendActionFrom(s) } : cur)), () => undefined);
  };

  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await fn();
      await load();
      return true;
    } catch (e) {
      setError((e as Error).message);
      return false;
    } finally {
      setBusy(false);
    }
  };

  const create = async () => {
    if (!draft) return;
    const b = automationBody(draft);
    if (!b.ok) return setError(b.error);
    if (await act(() => api.createAutomation(tableId, b.body))) setDraft(null);
  };

  const footer = draft ? (
    <>
      <Button variant="ghost" onClick={() => setDraft(null)} disabled={busy}>
        Cancel
      </Button>
      <Button variant="primary" onClick={() => void create()} disabled={busy}>
        {busy ? <Loader2 size={13} className="animate-spin" /> : <Zap size={13} />} Create automation
      </Button>
    </>
  ) : (
    <Button variant="primary" onClick={startNew} disabled={(list?.length ?? 0) >= 20}>
      <Plus size={13} /> New automation
    </Button>
  );

  return (
    <Dialog wide title="Automations" onClose={onClose} footer={footer}>
      <p className="mb-3 text-sm text-stone-600">
        When a row comes to match, Dust acts on it once: adds it to a campaign, pushes it to a CRM or posts it to a webhook. Edits, runs, imports, webhooks
        and CRM syncs all count.
      </p>
      {error && <ErrorText>{error}</ErrorText>}
      {!draft && flow && <Flow flow={flow} />}

      {draft ? (
        <div className="space-y-3">
          <Field label="Name">
            <input aria-label="Automation name" className={inputClass} value={draft.name} placeholder="Hot leads to Smartlead" onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
          </Field>
          <ConditionFields
            columns={columns}
            value={draft.condition}
            onChange={(condition) => setDraft({ ...draft, condition })}
            title="When a row comes to match"
            hint="A row is acted on once, the first time it matches. Numbers like 1,200 compare as numbers."
          />
          <div role="radiogroup" aria-label="Then" className="flex flex-wrap gap-2">
            {KINDS.map((k) => (
              <button
                key={k.value}
                role="radio"
                aria-checked={draft.kind === k.value}
                onClick={() => setDraft({ ...draft, kind: k.value })}
                className={cx(
                  "flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-[13px]",
                  draft.kind === k.value ? "border-stone-900 bg-stone-900 text-white" : "border-stone-300 bg-white text-stone-700 hover:bg-stone-100",
                )}
              >
                <k.icon size={13} /> {k.label}
              </button>
            ))}
          </div>
          {draft.kind === "send" && (
            <p className="text-sm text-stone-600">
              {draft.send
                ? `${describeAction({ kind: "send", send: draft.send })}, with the fields of this table's last send.`
                : "Add rows to a campaign once first (Send → Add to a campaign): the automation keeps adding to that campaign, with the same fields."}
            </p>
          )}
          {draft.kind === "crm" && (
            <Field label="CRM" hint="Uses the field mapping of this table's last push there: push once by hand first.">
              <Select
                aria-label="CRM object"
                value={`${draft.crm}:${draft.object}`}
                onChange={(v) => {
                  const [crm, object] = v.split(":") as [CrmId, CrmObjectName];
                  setDraft({ ...draft, crm, object });
                }}
                options={CRM_OPTIONS}
              />
            </Field>
          )}
          {draft.kind === "webhook" && (
            <Field label="Webhook URL" hint="Gets the rows as JSON, with a text line Slack and Teams show as it is. Tried again if it's down.">
              <input aria-label="Webhook URL" className={inputClass} value={draft.url} placeholder="https://hooks.slack.com/services/…" onChange={(e) => setDraft({ ...draft, url: e.target.value })} />
            </Field>
          )}
          <label className="flex items-center gap-2 text-sm text-stone-700">
            <input type="checkbox" checked={draft.existing} onChange={(e) => setDraft({ ...draft, existing: e.target.checked })} />
            Also act on the rows that match now (otherwise only rows that come to match from now on)
          </label>
        </div>
      ) : list === null ? (
        <p className="py-6 text-center text-sm text-stone-400">Loading…</p>
      ) : list.length === 0 ? (
        <p className="py-6 text-center text-sm text-stone-500">No automations yet.</p>
      ) : (
        <ul className="divide-y divide-stone-200 rounded-md border border-stone-200" aria-label="Automations">
          {list.map((a) => (
            <li key={a.id} className="px-3 py-2.5" aria-label={a.name}>
              <div className="flex items-center gap-2">
                <Zap size={13} className={a.enabled ? "text-violet-600" : "text-stone-400"} />
                <span className="font-medium text-stone-900">{a.name}</span>
                {!a.enabled && <Badge>Off</Badge>}
                <span className="ml-auto flex items-center gap-1">
                  <Button size="sm" variant="ghost" onClick={() => setOpenLog(openLog === a.id ? null : a.id)}>
                    {openLog === a.id ? "Hide log" : "Log"}
                  </Button>
                  <Button size="sm" disabled={busy} onClick={() => void act(() => api.setAutomation(tableId, a.id, { enabled: !a.enabled }))}>
                    {a.enabled ? "Turn off" : "Turn on"}
                  </Button>
                  <Button size="sm" variant="ghost" aria-label={`Delete ${a.name}`} disabled={busy} onClick={() => void act(() => api.deleteAutomation(tableId, a.id))}>
                    <Trash2 size={12} />
                  </Button>
                </span>
              </div>
              <p className="mt-1 text-sm text-stone-700">
                When <span className="font-medium">{describeCondition(a.when, columns)}</span> → {describeAction(a.action)}
              </p>
              <p className={cx("mt-0.5 text-xs", a.last?.status === "failed" ? "text-red-700" : "text-stone-500")}>{runLine(a)}</p>
              {openLog === a.id && <Log tableId={tableId} id={a.id} />}
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  );
}
