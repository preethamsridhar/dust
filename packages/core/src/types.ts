// Shared data model for tables, columns, rows and cells. The server stores
// these and the web app renders them, so both import from here.

import type { HttpConfig } from "./httpColumn.ts";
import type { RefreshEvery, SignalRule } from "./refresh.ts";

export type ColumnType = "text" | "formula" | "enrich" | "ai" | "http" | "lookup";

/** Column types that fetch something per row: they can be run, stopped and set to auto-run. */
export function isRunnable(type: ColumnType): type is "enrich" | "ai" | "http" | "lookup" {
  return type === "enrich" || type === "ai" || type === "http" || type === "lookup";
}

export type RecipeId = "work_email" | "person_profile" | "company_profile" | "verify_email" | "phone_number" | "tech_stack" | "hashed_email" | "uk_company";

export interface FormulaConfig {
  /** template: "{{First name}} {{Last name}}"; score adds up `rules`; others read `source`. */
  op: "template" | "domain" | "first_name" | "last_name" | "lower" | "trim" | "score";
  template?: string;
  source?: string; // column id
  rules?: ScoreRule[];
}

/** A lead score's rule: points added when a row passes the test. */
export interface ScoreRule extends CondRule {
  points: number;
}

/** One rule of a lead score as a cell explains it. */
export interface ScorePart {
  rule: string;
  points: number;
  hit?: boolean;
}

/** A test on one column's value. `value` is unused by is_empty and not_empty. */
export interface CondRule {
  columnId: string;
  op: CondOp;
  value?: string;
}

export type CondOp = "equals" | "not_equals" | "contains" | "not_contains" | "is_empty" | "not_empty" | "greater_than" | "less_than";

/** A column runs only on rows that match all (or any) of these rules. */
export interface RunCondition {
  match: "all" | "any";
  rules: CondRule[];
}

export interface EnrichConfig {
  recipe: RecipeId;
  /** Which recipe output this column shows, e.g. "email" or "title". */
  output: string;
  /** Recipe input name -> column id. */
  inputs: Record<string, string>;
  /** Provider ids, tried in order until one returns the output. */
  providers: string[];
  /** Skip a provider's answer below this confidence (0-100). */
  minConfidence?: number;
  /** Run by itself on new rows, and again when one of its inputs changes. */
  autoRun?: boolean;
  /** Run again on every filled row on this schedule. */
  refresh?: RefreshEvery;
  /** Record (and send to the webhook) changes from scheduled re-runs that match this rule. */
  signal?: SignalRule;
  /** Most provider credits the column may spend across all its runs; a run stops when it is reached. */
  budget?: number;
  /** Runs only on rows that match (auto-run, scheduled re-runs and runs by hand alike). */
  when?: RunCondition;
}

export interface AiConfig {
  /** Prompt with {{Column name}} placeholders filled from the row. */
  prompt: string;
  webSearch: boolean;
  model?: string;
  effort?: "low" | "medium" | "high";
  /** false: don't ask the model for the reasoning kept with each cell (it is on by default). */
  reasoning?: false;
  /**
   * Remember what each cell found: a re-run is shown the last answer and reports what changed (an
   * account agent), and "NO CHANGE" keeps the cell as it is.
   */
  memory?: boolean;
  /** Ask before changing: a run's new answers wait beside the value as proposals until approved. */
  approve?: boolean;
  /** Run by itself on new rows, and again when a column the prompt reads changes. */
  autoRun?: boolean;
  /** Run again on every filled row on this schedule. */
  refresh?: RefreshEvery;
  /** Record (and send to the webhook) changes from scheduled re-runs that match this rule. */
  signal?: SignalRule;
  /** Most provider credits the column may spend across all its runs; a run stops when it is reached. */
  budget?: number;
  /** Runs only on rows that match (auto-run, scheduled re-runs and runs by hand alike). */
  when?: RunCondition;
}

/** For each row, the rows of another table whose `match` column equals this row's `key` column. */
export interface LookupConfig {
  /** The other table's id. */
  table: string;
  /** This table's column to look up. */
  key: string;
  /** The other table's column to find it in (case and surrounding spaces ignored). */
  match: string;
  /** The other table's column to show; unused by count. */
  return?: string;
  /** first: the first non-empty value; all: every distinct value, comma-separated; count: how many rows match. */
  output: "first" | "all" | "count";
  autoRun?: boolean;
  refresh?: RefreshEvery;
  signal?: SignalRule;
  budget?: number;
  when?: RunCondition;
}

export type ColumnConfig =
  | { type: "text" }
  | ({ type: "formula" } & FormulaConfig)
  | ({ type: "enrich" } & EnrichConfig)
  | ({ type: "ai" } & AiConfig)
  | ({ type: "http" } & HttpConfig)
  | ({ type: "lookup" } & LookupConfig);

export interface Column {
  id: string;
  tableId: string;
  name: string;
  type: ColumnType;
  config: ColumnConfig;
  position: number;
}

export type CellStatus = "idle" | "queued" | "running" | "done" | "empty" | "error";

export type AttemptOutcome = "hit" | "miss" | "error" | "skipped" | "low_confidence";

export interface Attempt {
  provider: string;
  outcome: AttemptOutcome;
  ms: number;
  cached?: boolean;
  credits: number;
  confidence?: number;
  note?: string;
}

export interface CellMeta {
  provider?: string;
  attempts?: Attempt[];
  credits?: number;
  confidence?: number;
  /** No provider met the minimum confidence; this is the best weaker answer. */
  lowConfidence?: boolean;
  error?: string;
  sources?: string[];
  /** HTTP columns: the start of the response, to help write an extract path. */
  raw?: string;
  updatedAt?: string;
  /** Scheduled re-runs: the value this one replaced, and when it changed. */
  previous?: string;
  changedAt?: string;
  /** Scheduled re-runs: when the value was last checked, and why the last check kept the old value. */
  checkedAt?: string;
  refreshError?: string;
  /** A scheduled re-run's change matched the column's signal rule at this time. */
  signalAt?: string;
  /** AI cells: how the model got to its answer (its summarized thinking). */
  reasoning?: string;
  /** A lead score's rules and which of them this row passed. */
  score?: ScorePart[];
  /** AI cells: the column's prompt version that filled the cell. */
  promptVersion?: number;
  /** A new answer waiting for approval (columns that ask before changing a value). */
  proposal?: Proposal;
  /** The rest of the provider answer (who is behind a hashed email, a champion's new company). */
  fields?: Record<string, string>;
  /** The last proposed answer someone rejected, so it isn't proposed again. */
  rejected?: string;
}

/** An answer a run found, kept beside the cell's value until it is approved or rejected. */
export interface Proposal {
  value: string;
  at: string;
  sources?: string[];
  reasoning?: string;
}

export interface Cell {
  value: string | null;
  status: CellStatus;
  meta?: CellMeta;
}

/** One run, scheduled re-run or hand edit of a cell, kept so its history can be shown. */
export interface CellRun {
  at: string;
  kind: "run" | "refresh" | "edit";
  status: CellStatus;
  value: string | null;
  /** Who answered: a provider id, "claude", "http", "manual", "mcp" or "webhook". */
  provider?: string;
  credits?: number;
  error?: string;
  /** How long the run took. */
  ms?: number;
}

export interface Row {
  id: string;
  tableId: string;
  position: number;
  cells: Record<string, Cell>;
}

export interface Table {
  id: string;
  name: string;
  createdAt: string;
  rowCount?: number;
}

export interface TableSnapshot {
  table: Table;
  columns: Column[];
  rows: Row[];
}

/** A scheduled re-run changed a value and the column's signal rule matched. */
export interface SignalItem {
  id: string;
  tableId: string;
  tableName: string;
  columnId: string;
  columnName: string;
  rowId: string;
  /** The row's first text values, e.g. "Ada Lovelace". */
  rowLabel: string;
  previous: string;
  value: string;
  at: string;
  /** Webhook outcome: "sent", "failed: <why>", or null when no webhook is set. */
  delivery: string | null;
}

/** One push of table rows to a CRM, as the UI sees it. */
export interface CrmPushSummary {
  id: string;
  tableId: string;
  crm: "hubspot" | "salesforce" | "pipedrive" | "attio";
  /** HubSpot: contacts, companies. Salesforce: leads, contacts, accounts. Pipedrive: persons, organizations. Attio: people, companies. */
  object: "contacts" | "companies" | "leads" | "accounts" | "persons" | "organizations" | "people";
  status: "running" | "done" | "failed";
  total: number;
  done: number;
  created: number;
  updated: number;
  failed: number;
  skipped: number;
  /** Why the whole push stopped, when status is "failed". */
  error?: string;
  /** Rows that failed or were skipped, with the reason (the first 200). */
  problems: { rowId: string; rowLabel: string; status: "failed" | "skipped"; error: string }[];
  startedAt: string;
  finishedAt?: string;
}

/** One run of a column (by hand, automatic or scheduled) and the provider credits it spent. */
export interface ColumnRunCredits {
  id: string;
  tableId: string;
  columnId: string;
  columnName?: string;
  /** "refresh" is a scheduled re-run. */
  kind: "run" | "refresh";
  /** "budget": it stopped when the column reached its credit budget. */
  status: "running" | "done" | "stopped" | "budget";
  rows: number;
  done: number;
  credits: number;
  byProvider: Record<string, number>;
  startedAt: string;
  finishedAt?: string;
}

/** What a table's columns have spent: GET /api/tables/:id/credits. */
export interface TableCredits {
  total: number;
  byProvider: Record<string, number>;
  /** By column id; columns that never spent a credit are left out. */
  columns: Record<string, { credits: number; byProvider: Record<string, number>; budget?: number }>;
  /** The last runs, newest first. */
  runs: ColumnRunCredits[];
}

/** Server -> browser live updates for one table. */
export type TableEvent =
  | { type: "signal"; signal: SignalItem }
  | { type: "push"; push: CrmPushSummary }
  /** A push to a sending tool's campaign (Smartlead, Instantly, Lemlist): progress and outcome. */
  | { type: "crm_sync"; crmSync: { crm: "hubspot" | "salesforce" | "pipedrive" | "attio"; object: string; last?: { status: "done" | "failed"; added: number; updated: number; pushing?: number; trigger?: "dialog" | "now" | "schedule"; summary: string } } }
  | { type: "send"; send: { tool: string; toolName: string; status: "running" | "done" | "failed"; sent: number; leads: number; summary: string } }
  | { type: "cell"; rowId: string; columnId: string; cell: Cell }
  /** A column run's progress, with the provider credits it has spent so far. */
  | {
      type: "run";
      columnId: string;
      done: number;
      total: number;
      running: boolean;
      runId?: string;
      credits?: number;
      byProvider?: Record<string, number>;
      /** The column's credit budget, when it has one. */
      budget?: number;
      /** "budget" when the run ended because the column reached its budget. */
      stopped?: "budget";
    }
  /** Columns, rows or the table itself changed shape: fetch a fresh snapshot. */
  | { type: "reload"; reason: string };

/** One saved version of an AI column's prompt, model, effort and web search. */
export interface PromptVersion {
  version: number;
  prompt: string;
  model?: string;
  effort?: "low" | "medium" | "high";
  webSearch: boolean;
  /** A restore: the version it brought back. */
  restoredFrom?: number;
  createdAt: string;
  /** How many of the column's cells this version filled. */
  cells?: number;
}

/** GET /api/tables/:id/columns/:colId/prompts: newest first. */
export interface PromptVersions {
  current: number;
  versions: PromptVersion[];
}

/** A saved view: a named search, filter, sort and hidden-column set, kept with the table and opened by link. */
export interface SavedView {
  id: string;
  tableId: string;
  name: string;
  /** { search, filters, sort, hidden }, as the web app keeps a view. */
  view: Record<string, unknown>;
  createdAt: string;
  updatedAt: string;
}
