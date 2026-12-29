import { describe, expect, it } from "vitest";
import { REFRESH_EVERY, isDue, mergeRefresh, nextRefreshAt, refreshMs } from "../src/refresh.ts";
import type { Cell } from "../src/types.ts";

const AT = "2026-12-29T10:00:00.000Z";
const HOUR = 60 * 60 * 1000;

describe("refresh timing", () => {
  it("knows every interval", () => {
    expect(REFRESH_EVERY.map((r) => r.id)).toEqual(["hourly", "daily", "weekly"]);
    expect(refreshMs("hourly")).toBe(HOUR);
    expect(refreshMs("daily")).toBe(24 * HOUR);
    expect(refreshMs("weekly")).toBe(7 * 24 * HOUR);
  });

  it("is due once the interval has passed since the last run", () => {
    const last = Date.parse(AT);
    expect(isDue(last, "hourly", last + HOUR - 1)).toBe(false);
    expect(isDue(last, "hourly", last + HOUR)).toBe(true);
    expect(isDue(last, "daily", last + 2 * HOUR)).toBe(false);
    expect(nextRefreshAt(last, "daily")).toBe(last + 24 * HOUR);
  });

  it("is never due without a schedule", () => {
    expect(isDue(0, undefined, Date.now())).toBe(false);
  });
});

describe("mergeRefresh", () => {
  const old: Cell = { value: "VP Sales", status: "done", meta: { provider: "apollo", updatedAt: "2026-12-01T00:00:00.000Z" } };

  it("fills an empty cell like a normal run", () => {
    const next: Cell = { value: "CTO", status: "done", meta: { provider: "pdl" } };
    expect(mergeRefresh(undefined, next, AT)).toEqual(next);
    expect(mergeRefresh({ value: null, status: "empty" }, next, AT)).toEqual(next);
  });

  it("records the previous value and when it changed", () => {
    const next: Cell = { value: "CRO", status: "done", meta: { provider: "apollo" } };
    const out = mergeRefresh(old, next, AT);
    expect(out.value).toBe("CRO");
    expect(out.meta).toMatchObject({ provider: "apollo", previous: "VP Sales", changedAt: AT, checkedAt: AT });
  });

  it("keeps the last change when the value is the same", () => {
    const changed: Cell = { ...old, meta: { ...old.meta, previous: "Director", changedAt: "2026-12-20T00:00:00.000Z" } };
    const out = mergeRefresh(changed, { value: "VP Sales", status: "done", meta: { provider: "apollo" } }, AT);
    expect(out.meta).toMatchObject({ previous: "Director", changedAt: "2026-12-20T00:00:00.000Z", checkedAt: AT });
  });

  it("never wipes a good value because a refresh failed or found nothing", () => {
    const failed = mergeRefresh(old, { value: null, status: "error", meta: { error: "HTTP 503" } }, AT);
    expect(failed).toMatchObject({ value: "VP Sales", status: "done", meta: { provider: "apollo", refreshError: "HTTP 503", checkedAt: AT } });
    const empty = mergeRefresh(old, { value: null, status: "empty" }, AT);
    expect(empty).toMatchObject({ value: "VP Sales", status: "done", meta: { refreshError: "no result" } });
  });

  it("clears an old refresh error once a refresh works again", () => {
    const stale: Cell = { ...old, meta: { ...old.meta, refreshError: "HTTP 503" } };
    const out = mergeRefresh(stale, { value: "VP Sales", status: "done", meta: { provider: "apollo" } }, AT);
    expect(out.meta?.refreshError).toBeUndefined();
  });

  it("merges 100k cells in under 150 ms", () => {
    const start = performance.now();
    for (let i = 0; i < 100_000; i++) mergeRefresh(old, { value: i % 2 ? "VP Sales" : "CRO", status: "done" }, AT);
    expect(performance.now() - start).toBeLessThan(150);
  });
});
