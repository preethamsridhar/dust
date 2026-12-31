/** Adding a table's rows as leads to a campaign in a sending tool (Smartlead, Instantly, Lemlist, Reply.io),
 * or to an Outreach sequence. */

export type SendToolId = "smartlead" | "instantly" | "lemlist" | "replyio" | "mailshake" | "heyreach" | "apollo" | "outreach" | "salesloft" | "meta" | "linkedinads" | "googleads";

export interface SendTool {
  id: SendToolId;
  name: string;
  configured: boolean;
  /** Connected by signing in (Outreach), not with a key. */
  oauth?: boolean;
}

/** An Outreach mailbox leads can be sent from. */
export interface Mailbox {
  id: string;
  email: string;
  disabled?: boolean;
}

export interface Campaign {
  id: string;
  name: string;
  status: string;
}

/** The lead fields a column can fill, in the order the dialog shows them. */
export const LEAD_FIELDS = [
  { id: "email", label: "Email" },
  { id: "firstName", label: "First name" },
  { id: "lastName", label: "Last name" },
  { id: "company", label: "Company" },
  { id: "title", label: "Job title" },
  { id: "website", label: "Website" },
  { id: "linkedin", label: "LinkedIn URL" },
] as const;

export type LeadField = (typeof LEAD_FIELDS)[number]["id"];

export interface SendForm {
  tool: SendToolId | "";
  campaign: string;
  campaignName: string;
  /** Lead field -> column id ("" for none). */
  fields: Partial<Record<LeadField, string>>;
  /** The campaign's own template variables, each filled from a column. */
  custom: { name: string; column: string }[];
  /** Outreach: the mailbox id to send from. */
  from?: string;
}

export interface SendRequest {
  tool: SendToolId;
  campaign: string;
  campaignName: string;
  fields: Partial<Record<LeadField, string>>;
  custom: Record<string, string>;
  rowIds?: string[];
  from?: string;
}

export interface SendState {
  id: string;
  tool: SendToolId;
  toolName: string;
  campaign: string;
  campaignName: string;
  from?: string;
  fields: Record<string, string>;
  custom: Record<string, string>;
  status: "running" | "done" | "failed";
  rows: number;
  leads: number;
  noEmail: number;
  duplicates: number;
  sent: number;
  added: number;
  already: number;
  refused: number;
  problems: { email: string; reason: string }[];
  error?: string;
  startedAt: string;
  finishedAt?: string;
  summary: string;
}

export const TOOL_NAMES: Record<SendToolId, string> = { smartlead: "Smartlead", instantly: "Instantly", lemlist: "Lemlist", replyio: "Reply.io", mailshake: "Mailshake", heyreach: "HeyReach", apollo: "Apollo", outreach: "Outreach", salesloft: "Salesloft", meta: "Meta", linkedinads: "LinkedIn Ads", googleads: "Google Ads" };
const VARIABLE = /^[A-Za-z0-9_]{1,64}$/;
/** Outreach templates read only its own custom fields. */
export const OUTREACH_CUSTOM = /^custom([1-9][0-9]?|1[0-4][0-9]|150)$/;

/** Who a push leaves alone: Mailshake only skips people already in this campaign (or unsubscribed); the other tools check every campaign. */
export const leftAlone = (tool: SendToolId | "", word: string): string =>
  tool === "mailshake" ? `already in this ${word} or unsubscribed` : `already in one of your ${word}s`;

/** What the tool calls a campaign: Outreach, Reply.io and Apollo run sequences, Salesloft cadences. */
/** Ad platforms' audiences (people to advertise to): matched by hashed email, no sender, no variables. */
export const isAds = (tool: SendToolId | ""): boolean => tool === "meta" || tool === "linkedinads" || tool === "googleads";

export const campaignWord = (tool: SendToolId | "") =>
  isAds(tool) ? "audience" : tool === "outreach" || tool === "replyio" || tool === "apollo" ? "sequence" : tool === "salesloft" ? "cadence" : "campaign";

/** What a push is sent from, for the tools that need one: an Outreach or Apollo mailbox, a HeyReach LinkedIn account. */
export const senderWord = (tool: SendToolId | ""): string | null => (tool === "outreach" || tool === "apollo" ? "mailbox" : tool === "heyreach" ? "LinkedIn account" : null);

/** Checks the form as the server would, so mistakes show before anything is sent. */
export function buildSendRequest(form: SendForm): { ok: true; request: SendRequest } | { ok: false; error: string } {
  if (!form.tool) return { ok: false, error: "Pick a sending tool." };
  if (!form.campaign.trim()) return { ok: false, error: "Pick a campaign." };
  const sender = senderWord(form.tool);
  if (sender && !form.from) return { ok: false, error: `Pick a ${sender} to send from.` };
  const fields: SendRequest["fields"] = {};
  for (const f of LEAD_FIELDS) {
    const col = form.fields[f.id];
    if (col) fields[f.id] = col;
  }
  // HeyReach works on LinkedIn: it matches leads by their profile URL, the others by email.
  if (form.tool === "heyreach" ? !fields.linkedin : !fields.email)
    return { ok: false, error: `Map a column to ${form.tool === "heyreach" ? "LinkedIn URL" : "Email"}: ${TOOL_NAMES[form.tool]} matches leads by it.` };
  if (form.tool === "replyio" && !fields.firstName) return { ok: false, error: "Map a column to First name: Reply.io needs one for every lead." };
  const custom: Record<string, string> = {};
  const seen = new Set<string>();
  // Apollo sequences read Apollo's own contact fields, and a Meta audience only matches people: the
  // dialog says so, and sends no variables.
  for (const v of form.tool === "apollo" || isAds(form.tool) ? [] : form.custom) {
    const name = v.name.trim();
    if (!name && !v.column) continue;
    if (!VARIABLE.test(name)) return { ok: false, error: `Custom variable names are letters, digits and underscores: ${name}` };
    if (form.tool === "outreach" && !OUTREACH_CUSTOM.test(name))
      return { ok: false, error: `Outreach fills its own custom fields: name the variable custom1 to custom150, not ${name}.` };
    if (!v.column) return { ok: false, error: `Pick a column for ${name}.` };
    if (seen.has(name.toLowerCase())) return { ok: false, error: `${name} is used twice.` };
    seen.add(name.toLowerCase());
    custom[name] = v.column;
  }
  const request: SendRequest = { tool: form.tool, campaign: form.campaign.trim(), campaignName: form.campaignName, fields, custom };
  if (sender) request.from = form.from;
  return { ok: true, request };
}

/** The dialog's first state: the last push's choices when its tool still has a key, minus columns
 * deleted since (the guess fills those fields), else the first tool with a key and the guess. */
export function initialSendForm(
  tools: SendTool[],
  guessed: Partial<Record<LeadField, string>>,
  last: SendState | null,
  columnIds: string[],
): SendForm {
  const exists = new Set(columnIds);
  const tool = (last && tools.find((t) => t.id === last.tool && t.configured)?.id) || tools.find((t) => t.configured)?.id || "";
  if (!last || last.tool !== tool) return { tool, campaign: "", campaignName: "", fields: guessed, custom: [] };
  const fields: Partial<Record<LeadField, string>> = {};
  for (const [field, column] of Object.entries({ ...guessed, ...last.fields }) as [LeadField, string][]) {
    const pick = exists.has(column) ? column : guessed[field];
    if (pick && exists.has(pick)) fields[field] = pick;
  }
  return {
    tool,
    campaign: last.campaign,
    campaignName: last.campaignName,
    ...(last.from ? { from: last.from } : {}),
    fields,
    custom: Object.entries(last.custom)
      .filter(([, column]) => exists.has(column))
      .map(([name, column]) => ({ name, column })),
  };
}

/** The form without its campaign when the tool no longer has it. */
export function keepCampaign(form: SendForm, campaigns: Campaign[]): SendForm {
  if (!form.campaign || campaigns.some((c) => c.id === form.campaign)) return form;
  return { ...form, campaign: "", campaignName: "" };
}

export function sendButtonLabel(rows: number): string {
  return rows === 1 ? "Add 1 row" : `Add ${rows.toLocaleString("en")} rows`;
}
