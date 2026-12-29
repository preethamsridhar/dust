// Scheduled re-runs: when a column is due again, and how a fresh answer is
// merged with the value already in the cell.

import type { Cell } from "./types.ts";

export type RefreshEvery = "hourly" | "daily" | "weekly";

const HOUR = 60 * 60 * 1000;

export const REFRESH_EVERY: { id: RefreshEvery; label: string; ms: number }[] = [
  { id: "hourly", label: "Every hour", ms: HOUR },
  { id: "daily", label: "Every day", ms: 24 * HOUR },
  { id: "weekly", label: "Every week", ms: 7 * 24 * HOUR },
];

export function refreshMs(every: RefreshEvery): number {
  return REFRESH_EVERY.find((r) => r.id === every)?.ms ?? Infinity;
}

export function nextRefreshAt(lastAt: number, every: RefreshEvery): number {
  return lastAt + refreshMs(every);
}

export function isDue(lastAt: number, every: RefreshEvery | undefined, now: number): boolean {
  return Boolean(every) && now >= nextRefreshAt(lastAt, every!);
}

/**
 * The cell to keep after a scheduled re-run. A new value records what it replaced
 * and when (that's how job changes and news show up); a failed or empty re-run
 * keeps the old value, so a flaky provider never erases good data.
 */
export function mergeRefresh(old: Cell | undefined, next: Cell, at: string): Cell {
  const oldValue = old?.value ?? null;
  if (!oldValue) return next;
  if (!next.value) {
    const refreshError = next.meta?.error ?? "no result";
    return { value: oldValue, status: "done", meta: { ...old?.meta, refreshError, checkedAt: at } };
  }
  if (next.value === oldValue) {
    const { previous, changedAt } = old?.meta ?? {};
    return { ...next, meta: { ...next.meta, ...(previous ? { previous, changedAt } : {}), checkedAt: at } };
  }
  return { ...next, meta: { ...next.meta, previous: oldValue, changedAt: at, checkedAt: at } };
}
