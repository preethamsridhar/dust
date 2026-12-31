/** Keeping a table and a HubSpot, Salesforce, Pipedrive or Attio object in step on a schedule. */
import type { Column } from "@dust/core";
import type { CrmId, CrmObjectName } from "./api.ts";
import { CRM_SPECS } from "./crm.ts";

export type SyncEvery = "hourly" | "daily" | "weekly";

export interface CrmSyncForm {
  crm: CrmId;
  object: CrmObjectName;
  every: SyncEvery;
  pull: boolean;
  push: boolean;
}

export interface CrmSyncRun {
  at: string;
  status: "done" | "failed";
  added: number;
  updated: number;
  pushId?: string;
  pushing?: number;
  error?: string;
  /** Records a pull read when the CRM had more than the table can hold. */
  capped?: number;
  /** What started the run. */
  trigger?: "dialog" | "now" | "schedule";
  summary: string;
}

/** The toast for a finished sync: only a run that changed something or failed, and not one from the
 * dialog, which shows it there (a quiet hourly run needn't interrupt). */
export function syncToast(s: { last?: Pick<CrmSyncRun, "status" | "added" | "updated" | "pushing" | "trigger" | "summary"> }): { text: string; error?: true } | null {
  const r = s.last;
  if (!r || r.trigger === "dialog") return null;
  if (r.status === "failed") return { text: r.summary, error: true };
  return r.added || r.updated || r.pushing ? { text: r.summary } : null;
}

export interface CrmSyncInfo extends CrmSyncForm {
  nextRunAt: string;
  running?: boolean;
  last?: CrmSyncRun;
}

export const SYNC_EVERY: { value: SyncEvery; label: string; words: string }[] = [
  { value: "hourly", label: "Every hour", words: "every hour" },
  { value: "daily", label: "Every day", words: "daily" },
  { value: "weekly", label: "Every week", words: "weekly" },
];

/** A first guess: the CRM and object of a record ID column an import added (pull and match by
 * it), else HubSpot contacts, pushed. */
export function guessSync(columns: Pick<Column, "name">[]): CrmSyncForm {
  const names = new Set(columns.map((c) => c.name.trim().toLowerCase()));
  for (const crm of Object.keys(CRM_SPECS) as CrmId[]) {
    for (const o of CRM_SPECS[crm].objects) {
      if (names.has(o.idColumn.toLowerCase())) return { crm, object: o.value, every: "daily", pull: true, push: false };
    }
  }
  return { crm: "hubspot", object: "contacts", every: "daily", pull: false, push: true };
}

export function syncRequest(f: CrmSyncForm): { ok: true; request: CrmSyncForm } | { ok: false; error: string } {
  if (!f.pull && !f.push) return { ok: false, error: "Pick pull, push or both." };
  return { ok: true, request: { crm: f.crm, object: f.object, every: f.every, pull: f.pull, push: f.push } };
}

/** The sync in a sentence: "Pulls from HubSpot contacts daily." */
export function syncLine(s: CrmSyncForm): string {
  const what = `${CRM_SPECS[s.crm].name} ${s.object}`;
  const how = s.pull && s.push ? "Pulls from and pushes to" : s.pull ? "Pulls from" : "Pushes to";
  return `${how} ${what} ${SYNC_EVERY.find((e) => e.value === s.every)?.words ?? s.every}.`;
}
