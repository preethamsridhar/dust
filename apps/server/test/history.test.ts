// Per-cell run history: every run, scheduled re-run and hand edit of a column that runs is kept
// (the last 20 per cell), so you can see what a cell said before and what each run cost.
import { afterEach, describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import type { Researcher } from "../src/ai.ts";
import { createApp } from "../src/app.ts";
import { Store } from "../src/db.ts";
import { EventBus, Runner } from "../src/runner.ts";
import { Settings } from "../src/settings.ts";

const COLD_CALL_MS = 250;

function setup() {
  const store = new Store(":memory:");
  const settings = new Settings(store, { ANTHROPIC_API_KEY: "sk-ant-test" });
  const bus = new EventBus();
  let answer = "Series A";
  const researcher: Researcher = {
    async research() {
      if (answer === "boom") throw new Error("model overloaded");
      return { text: answer, sources: [] };
    },
  };
  const runner = new Runner({ store, settings, bus, makeResearcher: () => researcher });
  const app = createApp({ store, settings, runner, bus });
  const call = async <T = any>(method: string, path: string, body?: unknown) => {
    const res = await app.request(`/api${path}`, { method, headers: { "content-type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) });
    return { status: res.status, json: (await res.json().catch(() => undefined)) as T };
  };
  const make = async () => {
    const t = store.createTable("Accounts");
    const company = store.addColumn(t.id, "Company", { type: "text" });
    const ai = store.addColumn(t.id, "Funding", { type: "ai", prompt: "Funding of {{Company}}", webSearch: false });
    const [row] = store.addRows(t.id, [{ [company.id]: { value: "Acme", status: "done" } }]);
    return { t, company, ai, row: row! };
  };
  const run = async (tableId: string, colId: string, opts: { refresh?: boolean } = {}) => {
    runner.run(tableId, colId, { mode: "all", ...opts });
    await runner.wait(colId);
  };
  return { store, runner, call, make, run, say: (a: string) => (answer = a) };
}

let t: ReturnType<typeof setup>;
afterEach(() => t?.store.close());

describe("cell run history", () => {
  it("keeps each run, re-run and hand edit, newest first, with how long it took", async () => {
    t = setup();
    const { t: table, ai, row, company } = await t.make();
    await t.run(table.id, ai.id);
    t.say("boom");
    await t.run(table.id, ai.id);
    t.say("Series B");
    await t.run(table.id, ai.id, { refresh: true });
    await t.call("PATCH", `/tables/${table.id}/rows/${row.id}`, { columnId: ai.id, value: "Series C (checked)" });
    // Typing in a text column isn't a run: nothing to keep.
    await t.call("PATCH", `/tables/${table.id}/rows/${row.id}`, { columnId: company.id, value: "Acme Inc" });

    const started = performance.now();
    const res = await t.call<{ runs: any[] }>("GET", `/tables/${table.id}/rows/${row.id}/history?column=${ai.id}`);
    expect(performance.now() - started, "history request").toBeLessThan(COLD_CALL_MS);
    expect(res.status).toBe(200);
    expect(res.json.runs.map((r) => [r.kind, r.status, r.value])).toEqual([
      ["edit", "done", "Series C (checked)"],
      ["refresh", "done", "Series B"],
      ["run", "error", null],
      ["run", "done", "Series A"],
    ]);
    expect(res.json.runs[0]).toMatchObject({ provider: "manual" });
    expect(res.json.runs[1]).toMatchObject({ provider: "claude" });
    expect(res.json.runs[2].error).toMatch(/overloaded/);
    for (const r of res.json.runs.slice(1)) expect(typeof r.ms).toBe("number");
    expect((await t.call<{ runs: unknown[] }>("GET", `/tables/${table.id}/rows/${row.id}/history?column=${company.id}`)).json.runs).toEqual([]);
  });

  it("keeps the last 20 runs per cell", async () => {
    t = setup();
    const { t: table, ai, row } = await t.make();
    for (let i = 0; i < 25; i++) t.store.logCellRun(row.id, ai.id, { at: new Date(Date.UTC(2026, 0, 1, 0, i)).toISOString(), kind: "run", status: "done", value: `v${i}` });
    const runs = t.store.listCellRuns(row.id, ai.id);
    expect(runs).toHaveLength(20);
    expect(runs[0]!.value).toBe("v24");
    expect(runs[19]!.value).toBe("v5");
    void table;
  });

  it("goes away with its row or column", async () => {
    t = setup();
    const { t: table, ai, row } = await t.make();
    await t.run(table.id, ai.id);
    expect(t.store.listCellRuns(row.id, ai.id)).toHaveLength(1);
    await t.call("DELETE", `/tables/${table.id}/columns/${ai.id}`);
    expect(t.store.listCellRuns(row.id, ai.id)).toHaveLength(0);
    const other = t.store.addColumn(table.id, "Other", { type: "ai", prompt: "{{Company}}", webSearch: false });
    await t.run(table.id, other.id);
    await t.call("DELETE", `/tables/${table.id}/rows`, { ids: [row.id] });
    expect(t.store.listCellRuns(row.id, other.id)).toHaveLength(0);
  });

  it("refuses a row or column from another table", async () => {
    t = setup();
    const a = await t.make();
    const b = await t.make();
    expect((await t.call("GET", `/tables/${a.t.id}/rows/${b.row.id}/history?column=${a.ai.id}`)).status).toBe(404);
    expect((await t.call("GET", `/tables/${a.t.id}/rows/${a.row.id}/history?column=${b.ai.id}`)).status).toBe(404);
  });

  it("records a run in well under a millisecond, and reads a cell's history in under 5 ms", async () => {
    t = setup();
    const { ai, row } = await t.make();
    let i = 0;
    const write = await fastest(() => {
      for (let n = 0; n < 500; n++) t.store.logCellRun(row.id, ai.id, { at: new Date().toISOString(), kind: "run", status: "done", value: `v${i++}`, ms: 3 });
    });
    expect(write.ms / 500, "per recorded run").toBeLessThan(0.5);
    const read = await fastest(() => t.store.listCellRuns(row.id, ai.id));
    expect(read.value).toHaveLength(20);
    expect(read.ms).toBeLessThan(5);
  });
});
