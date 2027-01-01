import type { FivetranBody } from "./fivetran.ts";
import type { Role, TableAccess } from "./team.ts";
import type { CrmSyncForm, CrmSyncInfo } from "./crmsync.ts";
import type { DupPreview, MergeResult } from "./dedupe.ts";
import type { Campaign, LeadField, Mailbox, SendRequest, SendState, SendTool, SendToolId } from "./send.ts";
import type { SavedColumn } from "./savedColumns.ts";
import type { FindCounts, FindProvider, FindRequest } from "./find.ts";
import type { FormulaSuggestion } from "./formulaHelper.ts";
import type { SheetExportResult, SheetsInfo } from "./sheets.ts";
import type { HookDeliveryInfo } from "./hook.ts";
import type { CellRun, Column, ColumnConfig, CrmPushSummary, PromptVersions, Recipe, SavedView, Row, Table, TableCredits, SignalItem } from "@dust/core";
import type { Audience } from "./audience.ts";
import type { WarehouseRefresh } from "./refresh.ts";
import type { AgentTask, TaskBody, TaskList, TaskRun } from "./tasks.ts";
import type { Automation, AutomationBody, AutomationRun, TableFlow } from "./automations.ts";

const TOKEN_KEY = "dust.token";

export const getToken = () => localStorage.getItem(TOKEN_KEY) ?? "";
export const setToken = (t: string) => (t ? localStorage.setItem(TOKEN_KEY, t) : localStorage.removeItem(TOKEN_KEY));

export const authHeaders = (): Record<string, string> => {
  const t = getToken();
  return t ? { Authorization: `Bearer ${t}` } : {};
};

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

async function request<T>(method: string, path: string, body?: unknown, raw?: string): Promise<T> {
  const headers: Record<string, string> = { ...authHeaders() };
  let payload: BodyInit | undefined;
  if (raw !== undefined) {
    headers["Content-Type"] = "text/csv";
    payload = raw;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  const res = await fetch(`/api${path}`, { method, headers, body: payload });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  const data = text ? (JSON.parse(text) as unknown) : undefined;
  if (!res.ok) throw new ApiError(res.status, (data as { error?: string } | undefined)?.error ?? `HTTP ${res.status}`);
  return data as T;
}

export interface ProviderInfo {
  id: string;
  name: string;
  description: string;
  recipes: string[];
  needsKey: boolean;
  keyEnv: string | null;
  signupUrl: string | null;
  keySource: "settings" | "env" | "free" | null;
}

export interface Meta {
  recipes: Recipe[];
  providers: ProviderInfo[];
  ai: { keySource: "settings" | "env" | null; model: string };
  /** CRMs rows can be pushed to, and whether a key is set (never the key). */
  crm: CrmInfo[];
  /** Sources only Find uses (Ocean.io), and whether a key is set (never the key). */
  search?: { id: string; name: string; description: string; keyEnv: string; signupUrl: string; keySource: "settings" | "env" | null }[];
  /** Names of DUST_SECRET_* variables on the server (never their values). */
  secrets: string[];
  /** Host of the signal webhook (the full URL is a secret and never sent). */
  signalWebhook: string | null;
  signalWebhookSource: "settings" | "env" | null;
  /** The Postgres connection tables are exported to, without its password. */
  postgres?: { source: "settings" | "env" | null; target: string | null };
  /** Sending tools rows can be added to as campaign leads, and whether a key is set (never the key). */
  sending?: {
    id: string;
    name: string;
    description: string;
    keyEnv: string;
    signupUrl: string;
    keySource: "settings" | "env" | null;
    /** Uses a data provider's key (Apollo), set with the providers above. */
    sharedKey?: boolean;
    /** Outreach: connected by signing in with an app you register. */
    oauth?: boolean;
    clientId?: string | null;
    secretSource?: "settings" | "env" | null;
    connected?: boolean;
    connectedAt?: string | null;
  }[];
  /** The Google service account Sheets exports use: its address, never its key. */
  google?: { source: "settings" | "env" | null; email: string | null };
  /** The Snowflake connection (never the private key): where it comes from, and the public key to set on the user. */
  snowflake?: { source: "settings" | "env" | null; keySource: "settings" | "env" | null; target?: string; fingerprint?: string; publicKey?: string };
  /** The Databricks connection (never the token): where it and the token come from. */
  databricks?: { source: "settings" | "env" | null; tokenSource: "settings" | "env" | null; target?: string };
  auth: boolean;
}

export interface HttpPreview {
  value?: string | null;
  status?: number;
  url?: string;
  raw?: string;
  missing?: string[];
  error?: string;
  rowLabel?: string;
}

export interface RunStatus {
  running: boolean;
  done: number;
  total: number;
  /** Provider credits the current run has spent so far. */
  credits?: number;
  byProvider?: Record<string, number>;
}

export interface Snapshot {
  table: Table;
  columns: Column[];
  rows: Row[];
  runs: Record<string, RunStatus>;
  /** Scheduled re-runs per column: when it last ran and runs next. */
  refresh?: Record<string, RefreshInfo>;
  /** Saved views, oldest first. */
  views?: SavedView[];
  /** Where an audience table's rows come from; null for a plain table. */
  audience?: Audience | null;
}

export interface RefreshInfo {
  every: "hourly" | "daily" | "weekly";
  lastAt: string;
  nextAt: string;
}

export type HookInfo =
  | { enabled: false }
  | {
      enabled: true;
      hookId: string;
      path: string;
      /** Only right after the hook is turned on or the secret is replaced. */
      secret?: string;
      secretHint: string;
      previousSecretUntil: string | null;
      matchColumnId: string | null;
      addColumns: boolean;
      createdAt: string;
      deliveries: HookDeliveryInfo[];
    };

/** One thing someone did, from the audit log (admins only). */
export interface AuditEntry {
  id: number;
  at: string;
  actor: string;
  action: string;
  target?: string;
}

export interface TeamUser {
  id: string;
  email: string;
  name: string;
  role: Role;
  createdAt: string;
  /** False when the identity provider turned the account off (SCIM). */
  active?: boolean;
}

export const api = {
  authStatus: () => request<{ users: boolean; token: boolean; oidc?: { name: string } }>("GET", "/auth/status"),
  ssoExchange: (code: string) => request<{ token: string }>("POST", "/auth/oidc/exchange", { code }),
  login: (email: string, password: string) => request<{ token: string; user: TeamUser }>("POST", "/auth/login", { email, password }),
  logout: () => request<{ ok: boolean }>("POST", "/auth/logout"),
  /** askDust is false when some tables are kept from you, which turns Ask Dust off. */
  me: () => request<{ user: TeamUser | null; role: Role; askDust?: boolean }>("GET", "/auth/me"),
  tableAccess: (id: string) => request<TableAccess>("GET", `/tables/${id}/access`),
  setTableAccess: (id: string, body: { restricted: boolean; people?: { id: string; level: "viewer" | "editor" }[] }) =>
    request<TableAccess>("PUT", `/tables/${id}/access`, body),
  changePassword: (current: string, next: string) => request<{ ok: boolean }>("POST", "/auth/password", { current, next }),
  users: () => request<TeamUser[]>("GET", "/users"),
  addUser: (u: { email: string; name: string; role: Role; password: string }) => request<TeamUser>("POST", "/users", u),
  updateUser: (id: string, patch: { name?: string; role?: Role; password?: string }) => request<TeamUser>("PATCH", `/users/${id}`, patch),
  removeUser: (id: string) => request<{ deleted: boolean }>("DELETE", `/users/${id}`),
  audit: (before?: number) => request<{ entries: AuditEntry[]; next: number | null }>("GET", `/audit${before ? `?before=${before}` : ""}`),
  meta: () => request<Meta>("GET", "/meta"),
  updateSettings: (patch: {
    keys?: Record<string, string | null>;
    aiModel?: string | null;
    signalWebhook?: string | null;
    salesforce?: { domain?: string | null; clientId?: string | null };
    outreach?: { clientId?: string | null };
  }) =>
    request<Omit<Meta, "recipes" | "auth">>("PUT", "/settings", patch),

  tables: () => request<Table[]>("GET", "/tables"),
  cellHistory: (tableId: string, rowId: string, columnId: string) =>
    request<{ runs: CellRun[] }>("GET", `/tables/${tableId}/rows/${rowId}/history?column=${encodeURIComponent(columnId)}`).then((r) => r.runs),
  createTable: (name: string) => request<Table>("POST", "/tables", { name }),
  importCsv: (name: string, csv: string) =>
    request<Table>("POST", `/tables/import?name=${encodeURIComponent(name)}`, undefined, csv),
  table: (id: string) => request<Snapshot>("GET", `/tables/${id}`),
  columns: (id: string) => request<Column[]>("GET", `/tables/${id}/columns`),
  credits: (id: string) => request<TableCredits>("GET", `/tables/${id}/credits`),
  renameTable: (id: string, name: string) => request<Table>("PATCH", `/tables/${id}`, { name }),
  deleteTable: (id: string) => request<void>("DELETE", `/tables/${id}`),

  addRows: (id: string, count = 1) => request<Row[]>("POST", `/tables/${id}/rows`, { count }),
  deleteRows: (id: string, ids: string[]) => request<void>("DELETE", `/tables/${id}/rows`, { ids }),
  suggestFormula: (id: string, description: string, columnId?: string) =>
    request<FormulaSuggestion>("POST", `/tables/${id}/formula/suggest`, { description, columnId }),
  duplicates: (id: string, columns: string[]) => request<DupPreview>("POST", `/tables/${id}/duplicates`, { columns }),
  mergeDuplicates: (id: string, columns: string[], groups?: string[][]) =>
    request<MergeResult>("POST", `/tables/${id}/duplicates/merge`, { columns, groups }),
  editCell: (id: string, rowId: string, columnId: string, value: string | null) =>
    request<Row>("PATCH", `/tables/${id}/rows/${rowId}`, { columnId, value }),

  addColumn: (id: string, name: string, config: ColumnConfig) =>
    request<Column>("POST", `/tables/${id}/columns`, { name, config }),
  updateColumn: (id: string, colId: string, patch: { name?: string; config?: ColumnConfig }) =>
    request<Column>("PATCH", `/tables/${id}/columns/${colId}`, patch),
  deleteColumn: (id: string, colId: string) => request<void>("DELETE", `/tables/${id}/columns/${colId}`),
  importSheet: (body: { url: string; tab?: string; name?: string }) => request<Table>("POST", "/tables/import/sheets", body),
  importPostgres: (body: { query: string; name?: string }) => request<Table>("POST", "/tables/import/postgres", body),
  importBigQuery: (body: { query: string; name?: string }) => request<Table>("POST", "/tables/import/bigquery", body),
  importSnowflake: (body: { query: string; name?: string }) => request<Table>("POST", "/tables/import/snowflake", body),
  importDatabricks: (body: { query: string; name?: string }) => request<Table>("POST", "/tables/import/databricks", body),
  findProviders: () => request<FindProvider[]>("GET", "/find/providers"),
  sendTools: () => request<SendTool[]>("GET", "/sending/tools"),
  campaigns: (tool: SendToolId) => request<Campaign[]>("GET", `/sending/${tool}/campaigns`),
  savedColumns: () => request<SavedColumn[]>("GET", "/saved-columns"),
  saveColumn: (tableId: string, columnId: string, name?: string) => request<SavedColumn>("POST", `/tables/${tableId}/columns/${columnId}/save`, name ? { name } : {}),
  addSavedColumn: (tableId: string, savedId: string, body: { name: string; inputs: Record<string, string> }) =>
    request<Column>("POST", `/tables/${tableId}/saved-columns/${savedId}`, body),
  deleteSavedColumn: (id: string) => request<void>("DELETE", `/saved-columns/${id}`),
  mailboxes: (tool: SendToolId) => request<Mailbox[]>("GET", `/sending/${tool}/mailboxes`),
  outreachStart: () => request<{ url: string }>("POST", "/oauth/outreach/start"),
  outreachDisconnect: () => request<void>("DELETE", "/oauth/outreach"),
  sendFields: (id: string) => request<Partial<Record<LeadField, string>>>("GET", `/tables/${id}/send/fields`),
  crmSync: (id: string) => request<CrmSyncInfo | null>("GET", `/tables/${id}/crm-sync`),
  setCrmSync: (id: string, body: CrmSyncForm) => request<CrmSyncInfo>("PUT", `/tables/${id}/crm-sync`, body),
  /** A warehouse import's query and schedule; null for a table that wasn't imported from a warehouse. */
  warehouseRefresh: (id: string) =>
    request<WarehouseRefresh>("GET", `/tables/${id}/refresh`).catch((e: unknown) => {
      if (e instanceof ApiError && e.status === 404) return null;
      throw e;
    }),
  setWarehouseRefresh: (id: string, body: { key?: string; every?: string }) => request<WarehouseRefresh>("PUT", `/tables/${id}/refresh`, body),
  runWarehouseRefresh: (id: string) => request<WarehouseRefresh>("POST", `/tables/${id}/refresh/run`, {}),
  clearCrmSync: (id: string) => request<void>("DELETE", `/tables/${id}/crm-sync`),
  runCrmSync: (id: string) => request<CrmSyncInfo>("POST", `/tables/${id}/crm-sync/run`, { from: "dialog" }),
  automations: (id: string) => request<Automation[]>("GET", `/tables/${id}/automations`),
  flow: (id: string) => request<TableFlow>("GET", `/tables/${id}/flow`),
  createAutomation: (id: string, body: AutomationBody) => request<Automation>("POST", `/tables/${id}/automations`, body),
  setAutomation: (id: string, automationId: string, body: Partial<AutomationBody> & { enabled?: boolean }) =>
    request<Automation>("PATCH", `/tables/${id}/automations/${automationId}`, body),
  deleteAutomation: (id: string, automationId: string) => request<void>("DELETE", `/tables/${id}/automations/${automationId}`),
  automationLog: (id: string, automationId: string) => request<AutomationRun[]>("GET", `/tables/${id}/automations/${automationId}/log`),
  agentTasks: () => request<TaskList>("GET", "/agent-tasks"),
  createAgentTask: (body: TaskBody) => request<AgentTask>("POST", "/agent-tasks", body),
  updateAgentTask: (id: string, body: TaskBody) => request<AgentTask>("PUT", `/agent-tasks/${id}`, body),
  deleteAgentTask: (id: string) => request<void>("DELETE", `/agent-tasks/${id}`),
  runAgentTask: (id: string) => request<{ running: boolean }>("POST", `/agent-tasks/${id}/run`, {}),
  agentTaskRuns: (id: string) => request<{ runs: TaskRun[] }>("GET", `/agent-tasks/${id}/runs`),
  lastSend: (id: string) => request<SendState | null>("GET", `/tables/${id}/send`),
  send: (id: string, body: SendRequest) => request<SendState>("POST", `/tables/${id}/send`, body),
  find: (body: FindRequest) => request<FindCounts & { table: Table | null }>("POST", "/tables/find", body),
  sheetsInfo: (id: string) => request<SheetsInfo>("GET", `/tables/${id}/sheets`),
  exportToSheets: (id: string, body: { url?: string; tab?: string }) => request<SheetExportResult>("POST", `/tables/${id}/sheets/export`, body),
  pgExportInfo: (id: string) => request<PgExportInfo>("GET", `/tables/${id}/export/postgres`),
  exportToPostgres: (id: string, target: { schema?: string; table?: string }) => request<PgExportResult>("POST", `/tables/${id}/export/postgres`, target),
  bqExportInfo: (id: string) => request<BQExportInfo>("GET", `/tables/${id}/export/bigquery`),
  exportToBigQuery: (id: string, target: { project?: string; dataset: string; table: string }) => request<PgExportResult>("POST", `/tables/${id}/export/bigquery`, target),
  fivetranInfo: (id: string) => request<{ last: FivetranLastSend | null }>("GET", `/tables/${id}/export/fivetran`),
  exportToFivetran: (id: string, body: FivetranBody) => request<{ rows: number; batches: number }>("POST", `/tables/${id}/export/fivetran`, body),
  sfExportInfo: (id: string) => request<SFExportInfo>("GET", `/tables/${id}/export/snowflake`),
  dbxExportInfo: (id: string) => request<DBXExportInfo>("GET", `/tables/${id}/export/databricks`),
  exportToDatabricks: (id: string, target: { catalog?: string; schema: string; table: string }) => request<PgExportResult>("POST", `/tables/${id}/export/databricks`, target),
  exportToSnowflake: (id: string, target: { database?: string; schema: string; table: string }) => request<PgExportResult>("POST", `/tables/${id}/export/snowflake`, target),
  views: (id: string) => request<SavedView[]>("GET", `/tables/${id}/views`),
  createAudience: (body: { name: string; key: string; sources: { tableId: string; viewId?: string }[] }) =>
    request<{ id: string; name: string; audience: Audience }>("POST", "/audiences", body),
  updateAudience: (id: string, body: { key: string; sources: { tableId: string; viewId?: string }[] }) => request<Audience>("PUT", `/tables/${id}/audience`, body),
  refreshAudience: (id: string) => request<Audience>("POST", `/tables/${id}/audience/refresh`),
  stopAudience: (id: string) => request<void>("DELETE", `/tables/${id}/audience`),
  proposals: (id: string) => request<{ proposals: ProposalItem[] }>("GET", `/tables/${id}/proposals`),
  decideProposals: (id: string, action: "approve" | "reject", cells?: { rowId: string; columnId: string }[]) =>
    request<{ approved?: number; rejected?: number }>("POST", `/tables/${id}/proposals`, { action, ...(cells ? { cells } : {}) }),
  createView: (id: string, name: string, view: unknown) => request<SavedView>("POST", `/tables/${id}/views`, { name, view }),
  updateView: (id: string, viewId: string, patch: { name?: string; view?: unknown }) => request<SavedView>("PATCH", `/tables/${id}/views/${viewId}`, patch),
  deleteView: (id: string, viewId: string) => request<void>("DELETE", `/tables/${id}/views/${viewId}`),
  promptVersions: (id: string, colId: string) => request<PromptVersions>("GET", `/tables/${id}/columns/${colId}/prompts`),
  restorePrompt: (id: string, colId: string, version: number) =>
    request<Column>("POST", `/tables/${id}/columns/${colId}/prompts/${version}/restore`),
  httpPreview: (id: string, config: unknown) => request<HttpPreview>("POST", `/tables/${id}/http-preview`, { config }),
  runColumn: (id: string, colId: string, opts: { mode?: "empty" | "all" | "errors"; rowIds?: string[] } = {}) =>
    request<{ queued: number; skipped?: number }>("POST", `/tables/${id}/columns/${colId}/run`, opts),
  refreshColumn: (id: string, colId: string) => request<{ queued: number }>("POST", `/tables/${id}/columns/${colId}/refresh`),
  signals: (tableId?: string) => request<SignalItem[]>("GET", `/signals${tableId ? `?tableId=${encodeURIComponent(tableId)}` : ""}`),
  stopColumn: (id: string, colId: string) => request<void>("POST", `/tables/${id}/columns/${colId}/stop`),
  runAll: (id: string) => request<void>("POST", `/tables/${id}/run-all`),

  crmProperties: (crm: CrmId, object: CrmObjectName) => request<{ properties: CrmPropertyInfo[] }>("GET", `/crm/${crm}/properties/${object}`),
  crmConfig: (id: string, crm: CrmId, object: CrmObjectName) => request<CrmConfigInfo>("GET", `/tables/${id}/crm/${crm}/${object}`),
  pushToCrm: (id: string, crm: CrmId, object: CrmObjectName, body: { mapping: Record<string, string>; rowIds?: string[]; writeBack: boolean }) =>
    request<CrmPushSummary>("POST", `/tables/${id}/crm/${crm}/${object}/push`, body),
  crmPush: (pushId: string) => request<CrmPushSummary>("GET", `/crm/pushes/${pushId}`),
  importFromCrm: (crm: CrmId, object: CrmObjectName, body: { name?: string; fields?: string[]; limit?: number }) =>
    request<{ table: Table; rows: number }>("POST", `/crm/${crm}/${object}/import`, body),

  hook: (id: string) => request<HookInfo>("GET", `/tables/${id}/hook`),
  enableHook: (id: string) => request<HookInfo>("POST", `/tables/${id}/hook`, {}),
  updateHook: (id: string, patch: { matchColumnId?: string | null; addColumns?: boolean }) => request<HookInfo>("PATCH", `/tables/${id}/hook`, patch),
  rotateHook: (id: string) => request<HookInfo>("POST", `/tables/${id}/hook/rotate`),
  disableHook: (id: string) => request<void>("DELETE", `/tables/${id}/hook`),

  exportUrl: (id: string) => `/api/tables/${id}/export.csv`,
};

export type CrmId = CrmPushSummary["crm"];
export type CrmObjectName = CrmPushSummary["object"];
export interface CrmPropertyInfo {
  name: string;
  label: string;
  type: string;
  /** Salesforce: a new record can't be made without it. */
  requiredOnCreate?: boolean;
}
export interface CrmConfigInfo {
  mapping: Record<string, string>;
  writeBack: boolean;
  lastPush: CrmPushSummary | null;
}
export interface CrmInfo {
  id: CrmId;
  name: string;
  description: string;
  keyEnv: string;
  signupUrl: string;
  keySource: "settings" | "env" | null;
  /** Salesforce: the org and app connected (not secret), and where the consumer secret comes from. */
  domain?: string | null;
  clientId?: string | null;
  secretSource?: "settings" | "env" | null;
}

/** Downloads the CSV with the auth header (a plain link can't send it). */
export async function downloadCsv(id: string, name: string) {
  const res = await fetch(api.exportUrl(id), { headers: authHeaders() });
  if (!res.ok) throw new ApiError(res.status, "export failed");
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = Object.assign(document.createElement("a"), { href: url, download: `${name || "table"}.csv` });
  a.click();
  URL.revokeObjectURL(url);
}

/** The file name in a Content-Disposition header, without any folder; else fallback. */
export function attachmentName(header: string | null, fallback: string): string {
  const m = header?.match(/filename="([^"]+)"/);
  const name = m?.[1]?.split(/[\\/]/).pop();
  return name || fallback;
}

/** Downloads GET /api/backup, a consistent copy of the whole database (admins only). */
export async function downloadBackup() {
  const res = await fetch("/api/backup", { headers: authHeaders() });
  if (!res.ok) throw new ApiError(res.status, ((await res.json().catch(() => null)) as { error?: string } | null)?.error ?? "the backup failed");
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = Object.assign(document.createElement("a"), { href: url, download: attachmentName(res.headers.get("Content-Disposition"), "dust-backup.db") });
  a.click();
  URL.revokeObjectURL(url);
}

/** GET /api/tables/:id/export/postgres */
export interface PgExportInfo {
  configured: boolean;
  /** user@host:port/database, never the password. */
  target: string | null;
  defaultTable: string;
  last: { schema: string; table: string; rows: number; at: string } | null;
}

/** GET /api/tables/:id/export/bigquery */
/** GET /api/tables/:id/export/databricks */
export interface DBXExportInfo {
  configured: boolean;
  /** Why the saved connection can't be used, when it can't. */
  problem?: string;
  catalog?: string;
  host?: string;
  defaultSchema: string;
  defaultTable: string;
  last: { catalog: string; schema: string; table: string; rows: number; at: string } | null;
}

/** GET /api/tables/:id/export/snowflake */
export interface SFExportInfo {
  configured: boolean;
  /** Why the saved connection or key can't be used, when it can't. */
  problem?: string;
  database?: string;
  user?: string;
  account?: string;
  fingerprint?: string;
  defaultSchema: string;
  defaultTable: string;
  last: { database: string; schema: string; table: string; rows: number; at: string } | null;
}

export interface BQExportInfo {
  configured: boolean;
  /** The service account's address and project, when there is a key. */
  email?: string;
  project?: string | null;
  defaultDataset: string;
  defaultTable: string;
  last: { project?: string; dataset: string; table: string; rows: number; at: string } | null;
}

/** Where a table was last sent in Fivetran. The secret stays on the server. */
export interface FivetranLastSend {
  url: string;
  header: string;
  hasSecret: boolean;
  rows: number;
  at: string;
}

/** What an export to Postgres or BigQuery did. */
export interface PgExportResult {
  name: string;
  rows: number;
  inserted: number;
  updated: number;
  deleted: number;
  columns: string[];
  added?: string[];
  ms: number;
}

/** A change waiting for approval, as the review list shows it. */
export interface ProposalItem {
  rowId: string;
  columnId: string;
  column: string;
  /** The row's first filled text column. */
  row: string;
  current: string | null;
  proposed: string;
  at: string;
  sources: string[];
  reasoning?: string;
}
