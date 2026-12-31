/** Refreshing a table imported from a warehouse: its query runs again, matched on a key column. */
import { SYNC_EVERY, type SyncEvery } from "./crmsync.ts";

export type Warehouse = "postgres" | "bigquery" | "snowflake" | "databricks";

export const WAREHOUSE_NAMES: Record<Warehouse, string> = { postgres: "Postgres", bigquery: "BigQuery", snowflake: "Snowflake", databricks: "Databricks" };

export interface RefreshRun {
  at: string;
  status: "done" | "failed";
  added: number;
  updated: number;
  gone: number;
  error?: string;
  trigger: "now" | "schedule";
  summary: string;
}

export interface WarehouseRefresh {
  source: Warehouse;
  query: string;
  /** The column whose values tell rows apart; "" until one is picked. */
  key: string;
  every: SyncEvery | "";
  nextRunAt: string;
  running?: boolean;
  last?: RefreshRun;
}

/** When the table refreshes next, in words. */
export function refreshLine(r: WarehouseRefresh, now: Date = new Date()): string {
  if (!r.every) return "Refreshes only when you ask.";
  const words = SYNC_EVERY.find((e) => e.value === r.every)?.words ?? r.every;
  const minutes = Math.round((new Date(r.nextRunAt).getTime() - now.getTime()) / 60_000);
  const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;
  const when = minutes < 1 ? "a minute or so" : minutes < 60 ? plural(minutes, "minute") : minutes < 48 * 60 ? plural(Math.round(minutes / 60), "hour") : plural(Math.round(minutes / 1440), "day");
  return `Refreshes ${words}: next in ${when}.`;
}
