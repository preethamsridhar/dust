import { describe, expect, it } from "vitest";
import { REFRESH_EVERY, SIGNAL_PRESETS, buildSignal, championChoice, isDue, tracksChampions, mergeRefresh, nextRefreshAt, refreshMs, signalFires } from "../src/refresh.ts";
import { PROVIDERS } from "../src/providers/index.ts";
import { RECIPES } from "../src/recipes.ts";
import { fastest } from "./timing.ts";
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
    expect(mergeRefresh({ value: null, status: "idle" }, next, AT)).toEqual(next);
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

describe("a value appearing on a re-run", () => {
  it("counts as a change when the row was checked before and had nothing", () => {
    const out = mergeRefresh({ value: null, status: "empty", meta: { provider: "apollo" } }, { value: "2026-10-01", status: "done" }, AT);
    expect(out.meta).toMatchObject({ previous: "", changedAt: AT });
  });

  it("doesn't count rows that never ran, or were missing inputs", () => {
    expect(mergeRefresh(undefined, { value: "x", status: "done" }, AT).meta?.changedAt).toBeUndefined();
    expect(mergeRefresh({ value: null, status: "idle" }, { value: "x", status: "done" }, AT).meta?.changedAt).toBeUndefined();
    const missing: Cell = { value: null, status: "empty", meta: { error: "missing input: Domain" } };
    expect(mergeRefresh(missing, { value: "x", status: "done" }, AT).meta?.changedAt).toBeUndefined();
  });
});

describe("signalFires", () => {
  it("fires on any change, including a value appearing", () => {
    expect(signalFires({ when: "changed" }, "Acme", "Globex")).toBe(true);
    expect(signalFires({ when: "changed" }, "", "2026-10-01")).toBe(true);
    expect(signalFires({ when: "changed" }, "Acme", "Acme")).toBe(false);
    expect(signalFires({ when: "changed" }, "Acme", "  acme ")).toBe(false);
  });

  it("fires on growth or decline past a percentage", () => {
    expect(signalFires({ when: "increased", minChangePct: 10 }, "100", "110")).toBe(true);
    expect(signalFires({ when: "increased", minChangePct: 10 }, "100", "109")).toBe(false);
    expect(signalFires({ when: "increased" }, "1,200", "1,201")).toBe(true);
    expect(signalFires({ when: "increased" }, "100", "90")).toBe(false);
    expect(signalFires({ when: "decreased", minChangePct: 20 }, "100", "75")).toBe(true);
    expect(signalFires({ when: "decreased", minChangePct: 20 }, "100", "85")).toBe(false);
  });

  it("never fires on growth when either side isn't a number", () => {
    expect(signalFires({ when: "increased" }, "", "50")).toBe(false);
    expect(signalFires({ when: "increased" }, "about 50", "60")).toBe(false);
    expect(signalFires({ when: "decreased" }, "0", "-5")).toBe(true);
  });
});

describe("signal presets", () => {
  it("each preset is a scheduled column with a signal rule", () => {
    expect(SIGNAL_PRESETS.map((p) => p.id)).toEqual(["job_change", "new_title", "headcount_growth", "new_funding", "tech_change", "in_the_news"]);
    for (const p of SIGNAL_PRESETS) {
      expect(p.refresh, p.id).toMatch(/^(daily|weekly)$/);
      expect(p.signal.when, p.id).toMatch(/^(changed|increased|decreased)$/);
      if (p.kind === "enrich") expect(RECIPES[p.recipe].outputs.map((o) => o.name), p.id).toContain(p.output);
      if (p.kind === "enrich") for (const id of p.providers) expect(PROVIDERS[id]!.recipes, `${p.id}: ${id}`).toContain(p.recipe);
    }
  });

  it("the news preset fills in the company column", () => {
    const news = SIGNAL_PRESETS.find((p) => p.id === "in_the_news")!;
    expect(news.kind === "ai" && news.prompt("Company", "Domain")).toContain("{{Company}} ({{Domain}})");
  });
});

describe("champion tracking", () => {
  it("is offered only on a job-change column", async () => {
    const { value, ms } = await fastest(() => [
      tracksChampions({ kind: "enrich", recipe: "person_profile", output: "company_name" }),
      tracksChampions({ kind: "enrich", recipe: "person_profile", output: "title" }),
      tracksChampions({ kind: "ai" }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([true, false, false]);
  });

  it("shows a deleted target table as this table, where the server then adds them", async () => {
    const { value, ms } = await fastest(() => [
      championChoice(undefined, "t1", ["t1", "t2"]),
      championChoice({}, "t1", ["t1", "t2"]),
      championChoice({ table: "t2" }, "t1", ["t1", "t2"]),
      championChoice({ table: "gone" }, "t1", ["t1", "t2"]),
      championChoice({ table: "t1" }, "t1", ["t1"]),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual(["", "same", "t2", "same", "same"]);
  });

  it("builds the signal rule with the champion target, or without it", async () => {
    const { value, ms } = await fastest(() => [
      buildSignal({ when: "changed", pct: "", champions: "same" }),
      buildSignal({ when: "changed", pct: "", champions: "tbl_2" }),
      buildSignal({ when: "changed", pct: "", champions: "" }),
      buildSignal({ when: "increased", pct: "10", champions: "same" }),
      buildSignal({ when: "", pct: "", champions: "same" }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      { when: "changed", champions: {} },
      { when: "changed", champions: { table: "tbl_2" } },
      { when: "changed" },
      // A number going up is not a move: no champions.
      { when: "increased", minChangePct: 10 },
      undefined,
    ]);
  });
});
