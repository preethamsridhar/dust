import type { Column } from "@dust/core";
import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api.ts";
import {
  buildSendRequest,
  campaignWord,
  senderWord,
  initialSendForm,
  isAds,
  keepCampaign,
  leftAlone,
  LEAD_FIELDS,
  sendButtonLabel,
  type Campaign,
  type LeadField,
  type Mailbox,
  type SendForm,
  type SendTool,
  type SendToolId,
} from "../lib/send.ts";
import { Button, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

/** Adds a table's rows as leads to a Smartlead, Instantly or Lemlist campaign, a Reply.io sequence, or an Outreach
 * sequence sent from one of your mailboxes, matched by email. */
export function SendDialog({
  tableId,
  columns,
  rowIds,
  rowCount,
  scopeLabel,
  onStarted,
  onOpenSettings,
  onClose,
}: {
  tableId: string;
  columns: Column[];
  rowIds: string[] | undefined;
  rowCount: number;
  scopeLabel: string;
  onStarted: (message: string) => void;
  onOpenSettings: () => void;
  onClose: () => void;
}) {
  const [tools, setTools] = useState<SendTool[] | null>(null);
  const [campaigns, setCampaigns] = useState<Campaign[] | null>(null);
  const [campaignsFailed, setCampaignsFailed] = useState(false);
  const [mailboxes, setMailboxes] = useState<Mailbox[] | null>(null);
  const [form, setForm] = useState<SendForm>({ tool: "", campaign: "", campaignName: "", fields: {}, custom: [] });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const columnIdsRef = useRef(columns.map((c) => c.id));
  columnIdsRef.current = columns.map((c) => c.id);
  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e));

  // The tools, the columns guessed for each lead field, and the last push's choices.
  useEffect(() => {
    let live = true;
    Promise.all([api.sendTools(), api.sendFields(tableId), api.lastSend(tableId)]).then(([ts, guessed, last]) => {
      if (!live) return;
      setTools(ts);
      setForm(initialSendForm(ts, guessed, last, columnIdsRef.current));
    }, fail);
    return () => {
      live = false;
    };
  }, [tableId]);

  useEffect(() => {
    if (!form.tool) return;
    let live = true;
    setCampaigns(null);
    setCampaignsFailed(false);
    api.campaigns(form.tool).then(
      (cs) => {
        if (!live) return;
        setCampaigns(cs);
        setForm((f) => keepCampaign(f, cs));
      },
      (e: unknown) => {
        if (!live) return;
        setCampaignsFailed(true);
        fail(e);
      },
    );
    return () => {
      live = false;
    };
  }, [form.tool]);

  // Outreach sends from one of your mailboxes, HeyReach from one of your LinkedIn accounts: the
  // only one, or the last push's, is picked.
  useEffect(() => {
    if (!senderWord(form.tool)) return;
    let live = true;
    setMailboxes(null);
    api.mailboxes(form.tool as SendToolId).then((ms) => {
      if (!live) return;
      setMailboxes(ms);
      const usable = ms.filter((m) => !m.disabled);
      setForm((f) => ({ ...f, from: usable.some((m) => m.id === f.from) ? f.from : usable.length === 1 ? usable[0]!.id : "" }));
    }, fail);
    return () => {
      live = false;
    };
  }, [form.tool]);

  const set = (change: Partial<SendForm>) => {
    setForm((f) => ({ ...f, ...change }));
    setError(null);
  };
  const columnOptions = columns.map((c) => ({ value: c.id, label: c.name }));

  const submit = async () => {
    const built = buildSendRequest(form);
    if (!built.ok) return setError(built.error);
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    try {
      const state = await api.send(tableId, { ...built.request, ...(rowIds ? { rowIds } : {}) });
      const n = state.leads;
      onStarted(
        isAds(state.tool)
          ? `Adding ${n === 1 ? "1 person" : `${n.toLocaleString("en")} people`} to the ${state.campaignName || state.campaign} audience in ${state.toolName}…`
          : `Adding ${n === 1 ? "1 lead" : `${n.toLocaleString("en")} leads`} to ${state.toolName}'s ${state.campaignName || state.campaign} ${campaignWord(state.tool)}…`,
      );
      onClose();
    } catch (e) {
      fail(e);
      inFlight.current = false;
      setBusy(false);
    }
  };

  const configured = tools?.some((t) => t.configured) ?? false;
  const sender = senderWord(form.tool);
  const linkedin = form.tool === "heyreach";
  const toolName = tools?.find((t) => t.id === form.tool)?.name ?? "the tool";
  const word = campaignWord(form.tool);
  return (
    <Dialog
      title="Add to a campaign"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {tools && !configured ? (
            <Button variant="primary" onClick={onOpenSettings}>
              Open Settings
            </Button>
          ) : (
            <Button variant="primary" onClick={() => void submit()} disabled={!tools || !campaigns || campaignsFailed || (sender !== null && !mailboxes) || busy || rowCount === 0}>
              {busy ? "Adding…" : sendButtonLabel(rowCount)}
            </Button>
          )}
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      {tools && !configured && (
        <p className="text-sm text-stone-600">Add a Smartlead, Instantly, Lemlist, Reply.io, Mailshake or HeyReach API key, a Meta or LinkedIn access token or a Google Ads account, or connect Outreach, in Settings, then pick one of your campaigns or ad audiences here.</p>
      )}
      {tools && configured && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            {isAds(form.tool) ? (
              <>Adds {scopeLabel} to one of your ad audiences, matched by email: each person goes once and rows without one are left out. Your ads can then reach them.</>
            ) : (
              <>
                Adds {scopeLabel} as leads, matched by {linkedin ? "LinkedIn profile URL" : "email"}: each person goes once, rows without one are left out, and
                people {leftAlone(form.tool, word)} are left alone. The {word} then {linkedin ? "reaches out to them on LinkedIn" : "emails them"}.
              </>
            )}
          </p>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Sending tool">
              <Select
                aria-label="Sending tool"
                value={form.tool}
                // Picking the tool already picked keeps the campaign and sender: nothing reloads them.
                onChange={(v) => v !== form.tool && set({ tool: v as SendToolId, campaign: "", campaignName: "", from: "" })}
                options={tools.filter((t) => t.configured).map((t) => ({ value: t.id, label: t.name }))}
              />
            </Field>
            <Field label={word === "sequence" ? "Sequence" : word === "audience" ? "Audience" : "Campaign"} hint={campaigns && campaigns.length === 0 ? `No ${word}s yet: create one in the tool first.` : undefined}>
              <Select
                aria-label="Campaign"
                value={form.campaign}
                placeholder={campaignsFailed ? `Couldn't load ${word}s` : campaigns ? `Pick ${word === "audience" ? "an" : "a"} ${word}` : "Loading…"}
                onChange={(v) => set({ campaign: v, campaignName: campaigns?.find((c) => c.id === v)?.name ?? "" })}
                options={(campaigns ?? []).map((c) => ({ value: c.id, label: c.status ? `${c.name} (${c.status})` : c.name }))}
              />
            </Field>
            {sender && (
              <Field label="Send from" hint={mailboxes && !mailboxes.some((m) => !m.disabled) ? `No ${sender} can send: set one up in ${toolName} first.` : undefined}>
                <Select
                  aria-label="Send from"
                  value={form.from ?? ""}
                  placeholder={mailboxes ? `Pick a ${sender}` : "Loading…"}
                  onChange={(v) => set({ from: v })}
                  options={(mailboxes ?? []).filter((m) => !m.disabled).map((m) => ({ value: m.id, label: m.email }))}
                />
              </Field>
            )}
          </div>
          <h3 className="mt-2 mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">Lead fields</h3>
          <div className="grid grid-cols-2 gap-x-3">
            {LEAD_FIELDS.map((f) => (
              <Field key={f.id} label={f.id === (linkedin ? "linkedin" : "email") ? `${f.label} (required)` : f.label}>
                <Select
                  aria-label={`${f.label} column`}
                  value={form.fields[f.id] ?? ""}
                  placeholder="None"
                  onChange={(v) => set({ fields: { ...form.fields, [f.id as LeadField]: v } })}
                  options={columnOptions}
                />
              </Field>
            ))}
          </div>
          {isAds(form.tool) ? (
            <p className="mt-2 text-xs text-stone-500">
              {form.tool === "meta"
                ? "Meta matches people by email, first and last name, each hashed with SHA-256 before it leaves Dust. The audience takes up to 24 hours to update, and Meta only says roughly how many rows it couldn't use."
                : form.tool === "linkedinads"
                  ? "LinkedIn matches people by email, hashed with SHA-256 before it leaves Dust, helped by their name, title and company. It answers for each person, so refusals are named."
                  : "Google matches people by email, hashed with SHA-256 before it leaves Dust, and can take up to a day; it doesn't say who matched. Sending accepts Google's Customer Match terms for this upload."}
            </p>
          ) : (
          <>
          <h3 className="mt-2 mb-1 text-xs font-semibold uppercase tracking-wide text-stone-500">Custom variables</h3>
          <p className="mb-2 text-xs text-stone-500">
            {form.tool === "apollo"
              ? "Apollo sequences read Apollo's own contact fields, so Dust sends the lead fields above and no template variables."
              : form.tool === "outreach"
              ? "Fill Outreach's custom fields (custom1 to custom150), which your sequence templates read, such as an AI-written opener, from columns."
              : form.tool === "salesloft"
              ? "Fill the person's Salesloft custom fields (by their name in Salesloft), which your cadence templates read, such as an AI-written opener, from columns. Only people Salesloft doesn't have yet are created with them; existing people are never overwritten."
              : `Fill the ${word}'s own template variables, such as an AI-written opener, from columns.`}
          </p>
          {form.tool !== "apollo" &&
            form.custom.map((v, i) => (
            <div key={i} className="mb-2 grid grid-cols-[1fr_1fr_auto] gap-2">
              <input
                className={inputClass}
                aria-label="Variable name"
                placeholder={form.tool === "outreach" ? "custom1" : "opener"}
                value={v.name}
                onChange={(e) => set({ custom: form.custom.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)) })}
              />
              <Select
                aria-label={`Column for ${v.name || "variable"}`}
                value={v.column}
                placeholder="Pick a column"
                onChange={(c) => set({ custom: form.custom.map((x, j) => (j === i ? { ...x, column: c } : x)) })}
                options={columnOptions}
              />
              <Button size="sm" variant="ghost" aria-label="Remove variable" onClick={() => set({ custom: form.custom.filter((_, j) => j !== i) })}>
                ×
              </Button>
            </div>
          ))}
          {form.tool !== "apollo" && (
            <Button size="sm" onClick={() => set({ custom: [...form.custom, { name: "", column: "" }] })}>
              Add variable
            </Button>
          )}
          </>
          )}
        </>
      )}
    </Dialog>
  );
}
