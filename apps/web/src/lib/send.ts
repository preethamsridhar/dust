/** Adding a table's rows as leads to a campaign in a sending tool (Smartlead, Instantly, Lemlist). */

export type SendToolId = "smartlead" | "instantly" | "lemlist";

export interface SendTool {
  id: SendToolId;
  name: string;
  configured: boolean;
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
}

export interface SendRequest {
  tool: SendToolId;
  campaign: string;
  campaignName: string;
  fields: Partial<Record<LeadField, string>>;
  custom: Record<string, string>;
  rowIds?: string[];
}

export interface SendState {
  id: string;
  tool: SendToolId;
  toolName: string;
  campaign: string;
  campaignName: string;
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

const TOOL_NAMES: Record<SendToolId, string> = { smartlead: "Smartlead", instantly: "Instantly", lemlist: "Lemlist" };
const VARIABLE = /^[A-Za-z0-9_]{1,64}$/;

/** Checks the form as the server would, so mistakes show before anything is sent. */
export function buildSendRequest(form: SendForm): { ok: true; request: SendRequest } | { ok: false; error: string } {
  if (!form.tool) return { ok: false, error: "Pick a sending tool." };
  if (!form.campaign.trim()) return { ok: false, error: "Pick a campaign." };
  const fields: SendRequest["fields"] = {};
  for (const f of LEAD_FIELDS) {
    const col = form.fields[f.id];
    if (col) fields[f.id] = col;
  }
  if (!fields.email) return { ok: false, error: `Map a column to Email: ${TOOL_NAMES[form.tool]} matches leads by it.` };
  const custom: Record<string, string> = {};
  const seen = new Set<string>();
  for (const v of form.custom) {
    const name = v.name.trim();
    if (!name && !v.column) continue;
    if (!VARIABLE.test(name)) return { ok: false, error: `Custom variable names are letters, digits and underscores: ${name}` };
    if (!v.column) return { ok: false, error: `Pick a column for ${name}.` };
    if (seen.has(name.toLowerCase())) return { ok: false, error: `${name} is used twice.` };
    seen.add(name.toLowerCase());
    custom[name] = v.column;
  }
  return { ok: true, request: { tool: form.tool, campaign: form.campaign.trim(), campaignName: form.campaignName, fields, custom } };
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
