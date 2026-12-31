import type { RunCondition } from "@dust/core";
import { checkCondition, type ConditionDraft } from "./condition.ts";
import type { CrmId, CrmObjectName } from "./api.ts";
import { CRM_SPECS } from "./crm.ts";
import { campaignWord, TOOL_NAMES, type SendRequest, type SendState } from "./send.ts";
import { timeAgo } from "./signals.ts";

/** A campaign as an automation keeps it: the last send's settings, without its rows. */
export type SendAction = Omit<SendRequest, "rowIds">;

export type AutomationAction =
  | { kind: "send"; send: SendAction }
  | { kind: "crm"; crm: CrmId; object: CrmObjectName }
  | { kind: "webhook"; url: string };

export interface AutomationRun {
  at: number;
  rows: number;
  status: "started" | "done" | "failed";
  detail: string;
}

export interface Automation {
  id: string;
  tableId: string;
  name: string;
  enabled: boolean;
  when: RunCondition;
  action: AutomationAction;
  createdAt: string;
  fired: number;
  /** The rule and the action in words, as the server says them. */
  whenText: string;
  thenText: string;
  last: AutomationRun | null;
}

export interface AutomationBody {
  name: string;
  when: RunCondition;
  action: AutomationAction;
  existing: boolean;
}

/** The new-automation form. */
export interface AutomationDraft {
  name: string;
  condition: ConditionDraft;
  kind: AutomationAction["kind"];
  /** The last send's campaign, or null when the table hasn't been added to one. */
  send: SendAction | null;
  crm: CrmId;
  object: CrmObjectName;
  url: string;
  existing: boolean;
}

/** The campaign of a table's last send, for an automation to keep adding rows to. */
export function sendActionFrom(s: SendState | null): SendAction | null {
  if (!s) return null;
  const out: SendAction = { tool: s.tool, campaign: s.campaign, campaignName: s.campaignName, fields: s.fields, custom: s.custom };
  if (s.from) out.from = s.from;
  return out;
}

/** What to send the server, or what to fix first. */
export function automationBody(d: AutomationDraft): { ok: true; body: AutomationBody } | { ok: false; error: string } {
  const name = d.name.trim();
  if (!name) return { ok: false, error: "Name the automation." };
  const c = checkCondition(d.condition);
  if ("error" in c) return { ok: false, error: c.error };
  if (!c.condition) return { ok: false, error: "Add a rule: an automation acts on the rows that come to match it." };
  let action: AutomationAction;
  if (d.kind === "send") {
    if (!d.send) return { ok: false, error: "Add rows to a campaign once first (Send → Add to a campaign), so Dust knows which campaign and fields to use." };
    action = { kind: "send", send: d.send };
  } else if (d.kind === "crm") {
    action = { kind: "crm", crm: d.crm, object: d.object };
  } else {
    const url = d.url.trim();
    if (!/^https?:\/\/\S+$/i.test(url)) return { ok: false, error: "The webhook URL starts with https:// or http://." };
    action = { kind: "webhook", url };
  }
  return { ok: true, body: { name, when: c.condition, action, existing: d.existing } };
}

/** "Add to Smartlead's Q1 VPs campaign". */
export function describeAction(a: AutomationAction): string {
  switch (a.kind) {
    case "send":
      return `Add to ${TOOL_NAMES[a.send.tool] ?? a.send.tool}'s ${a.send.campaignName || a.send.campaign} ${campaignWord(a.send.tool)}`;
    case "crm":
      return `Push to ${CRM_SPECS[a.crm]?.name ?? a.crm} ${a.object}`;
    case "webhook": {
      let host = a.url;
      try {
        host = new URL(a.url).host;
      } catch {
        /* shown as saved */
      }
      return `Post to ${host}`;
    }
  }
}

/** "Acted on 12 rows. Last: … (5 min ago)". */
export function runLine(a: Pick<Automation, "fired" | "last">, now = Date.now()): string {
  if (a.fired === 0 && !a.last) return "Hasn't acted on a row yet.";
  const rows = `Acted on ${a.fired} ${a.fired === 1 ? "row" : "rows"}.`;
  if (!a.last) return rows;
  return `${rows} Last: ${a.last.detail} (${timeAgo(new Date(a.last.at).toISOString(), now)})`;
}

/** One step of how rows flow through a table, in words. */
export interface FlowItem {
  kind: string;
  column?: string;
  text: string;
}

/** How rows reach a table, what fills its columns in on its own, and where rows go from it. */
export interface TableFlow {
  in: FlowItem[];
  steps: FlowItem[];
  out: FlowItem[];
}
