import type { Cell, Column, Row } from "@dust/core";
import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { applyView, changedRecently, EMPTY_VIEW, isFiltered, loadView, normalizeView, parseHash, sameView, saveView, viewLink, viewSummary, visibleColumns, type View } from "../src/lib/view.ts";

const col = (id: string, name: string, type: Column["type"] = "text"): Column =>
  ({ id, tableId: "t", name, position: 0, type, config: { type } }) as unknown as Column;

const columns = [col("name", "Name"), col("size", "Employees"), col("email", "Email", "enrich")];

const row = (id: string, cells: Record<string, Partial<Cell> | string | null>): Row => ({
  id,
  tableId: "t",
  position: 0,
  cells: Object.fromEntries(
    Object.entries(cells).map(([k, v]) => [k, typeof v === "string" || v === null ? { value: v, status: v ? "done" : "idle" } : { value: null, status: "idle", ...v }]),
  ) as Row["cells"],
});

const rows = [
  row("a", { name: "Stripe", size: "8000", email: "jo@stripe.com" }),
  row("b", { name: "linear", size: "120", email: { status: "error", meta: { error: "rate limited" } } }),
  row("c", { name: "Vercel", size: "", email: { value: "pr@vercel.com", status: "done", meta: { lowConfidence: true } } }),
  row("d", { name: "acme", size: "9", email: null }),
];
const ids = (rs: Row[]) => rs.map((r) => r.id);
const view = (v: Partial<View>): View => ({ ...EMPTY_VIEW, ...v });

describe("changed by a scheduled re-run", () => {
  const NOW = Date.parse("2026-12-29T12:00:00.000Z");
  const day = 24 * 60 * 60 * 1000;
  const changed = (daysAgo: number): Partial<Cell> => ({
    value: "CRO",
    status: "done",
    meta: { previous: "VP Sales", changedAt: new Date(NOW - daysAgo * day).toISOString() },
  });
  const signalRows = [row("new", { name: "A", email: changed(1) }), row("old", { name: "B", email: changed(9) }), row("never", { name: "C", email: "x@c.example" })];

  it("finds rows whose value changed in the last 7 days", () => {
    const v = view({ filters: [{ columnId: "email", op: "changed_recently", value: "" }] });
    expect(ids(applyView(signalRows, columns, v, NOW))).toEqual(["new"]);
  });

  it("marks only recent changes", () => {
    expect(changedRecently(signalRows[0]!.cells.email, NOW)).toBe(true);
    expect(changedRecently(signalRows[1]!.cells.email, NOW)).toBe(false);
    expect(changedRecently(signalRows[2]!.cells.email, NOW)).toBe(false);
    expect(changedRecently(undefined, NOW)).toBe(false);
  });
});

describe("applyView", () => {
  it("returns the rows untouched when there is no view", () => {
    expect(applyView(rows, columns, EMPTY_VIEW)).toBe(rows);
    expect(isFiltered(EMPTY_VIEW)).toBe(false);
  });

  it("searches every column, ignoring case", () => {
    expect(ids(applyView(rows, columns, view({ search: "VERCEL" })))).toEqual(["c"]);
    expect(ids(applyView(rows, columns, view({ search: "  stripe.com " })))).toEqual(["a"]);
    expect(isFiltered(view({ search: "x" }))).toBe(true);
    expect(isFiltered(view({ search: "   " }))).toBe(false);
  });

  it("sorts text naturally and numbers by value, ascending and descending", () => {
    expect(ids(applyView(rows, columns, view({ sort: { columnId: "name", dir: "asc" } })))).toEqual(["d", "b", "a", "c"]);
    expect(ids(applyView(rows, columns, view({ sort: { columnId: "size", dir: "asc" } })))).toEqual(["d", "b", "a", "c"]);
    expect(ids(applyView(rows, columns, view({ sort: { columnId: "size", dir: "desc" } })))).toEqual(["a", "b", "d", "c"]);
  });

  it("keeps empty cells last in both directions, and sorting is stable", () => {
    const sorted = ids(applyView(rows, columns, view({ sort: { columnId: "email", dir: "desc" } })));
    expect(sorted.slice(0, 2)).toEqual(["c", "a"]);
    expect(sorted.slice(2)).toEqual(["b", "d"]); // both empty: original order kept
  });

  it("filters with every operator", () => {
    const f = (op: View["filters"][number]["op"], columnId: string, value = "") => ids(applyView(rows, columns, view({ filters: [{ columnId, op, value }] })));
    expect(f("contains", "name", "LIN")).toEqual(["b"]);
    expect(f("not_contains", "name", "A")).toEqual(["a", "c"]);
    expect(f("equals", "name", "acme")).toEqual(["d"]);
    expect(f("is_empty", "email")).toEqual(["b", "d"]);
    expect(f("not_empty", "size")).toEqual(["a", "b", "d"]);
    expect(f("has_error", "email")).toEqual(["b"]);
    expect(f("low_confidence", "email")).toEqual(["c"]);
    expect(f("greater_than", "size", "100")).toEqual(["a", "b"]);
    expect(f("less_than", "size", "100")).toEqual(["d"]);
  });

  it("combines filters (all must match), search and sort", () => {
    const v = view({
      search: "e",
      filters: [{ columnId: "size", op: "not_empty", value: "" }],
      sort: { columnId: "size", dir: "desc" },
    });
    expect(ids(applyView(rows, columns, v))).toEqual(["a", "b", "d"]);
  });

  it("ignores filters and sorts on columns that no longer exist", () => {
    const v = view({ filters: [{ columnId: "gone", op: "is_empty", value: "" }], sort: { columnId: "gone", dir: "asc" } });
    expect(ids(applyView(rows, columns, v))).toEqual(["a", "b", "c", "d"]);
  });

  it("ignores incomplete value filters while the user is still typing", () => {
    expect(ids(applyView(rows, columns, view({ filters: [{ columnId: "name", op: "contains", value: "" }] })))).toEqual(["a", "b", "c", "d"]);
    expect(ids(applyView(rows, columns, view({ filters: [{ columnId: "size", op: "greater_than", value: "abc" }] })))).toEqual(["a", "b", "c", "d"]);
  });

  it("filters and sorts 50,000 rows fast enough to run on every keystroke", () => {
    const big = Array.from({ length: 50_000 }, (_, i) => row(`r${i}`, { name: `Company ${i}`, size: String((i * 7919) % 10_000), email: i % 3 ? `p${i}@x.example` : null }));
    const v = view({ search: "company 1", filters: [{ columnId: "email", op: "not_empty", value: "" }], sort: { columnId: "size", dir: "desc" } });
    applyView(big, columns, v); // warm up
    const started = performance.now();
    const out = applyView(big, columns, v);
    const ms = performance.now() - started;
    expect(out.length).toBeGreaterThan(1000);
    expect(Number(out[0]!.cells.size!.value)).toBeGreaterThanOrEqual(Number(out[1]!.cells.size!.value));
    expect(ms, "search + filter + sort over 50k rows").toBeLessThan(150);
  });
});

describe("saved views", () => {
  it("round-trips per table and survives junk in storage", () => {
    const store = new Map<string, string>();
    const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v), removeItem: (k: string) => void store.delete(k) };
    const v = view({ search: "x", sort: { columnId: "name", dir: "desc" } });
    saveView("t1", v, storage);
    expect(loadView("t1", storage)).toEqual(v);
    expect(loadView("t2", storage)).toEqual(EMPTY_VIEW);
    store.set("dust.view.t3", "{not json");
    expect(loadView("t3", storage)).toEqual(EMPTY_VIEW);
    saveView("t1", EMPTY_VIEW, storage);
    expect(store.has("dust.view.t1")).toBe(false);
  });
});

describe("hidden columns and shared views", () => {
  it("hides columns, and keeps hidden ones that no longer exist from hiding anything", () => {
    expect(visibleColumns(columns, view({ hidden: ["size", "gone"] })).map((c) => c.id)).toEqual(["name", "email"]);
    expect(visibleColumns(columns, EMPTY_VIEW)).toBe(columns);
    // Hiding every column would leave nothing to look at: show them all.
    expect(visibleColumns(columns, view({ hidden: ["name", "size", "email"] }))).toBe(columns);
  });

  it("round-trips hidden columns through storage, and a view with only hidden columns is kept", () => {
    const store = new Map<string, string>();
    const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v), removeItem: (k: string) => void store.delete(k) };
    saveView("t1", view({ hidden: ["size"] }), storage);
    expect(loadView("t1", storage)).toEqual(view({ hidden: ["size"] }));
    store.set("dust.view.t2", JSON.stringify({ search: "x", hidden: "nope" }));
    expect(loadView("t2", storage)).toEqual(view({ search: "x" }));
  });

  it("fills in what a stored or shared view leaves out, and tells equal views apart from changed ones", () => {
    expect(normalizeView({ search: "x" })).toEqual(view({ search: "x" }));
    expect(normalizeView(null)).toEqual(EMPTY_VIEW);
    const a = view({ filters: [{ columnId: "name", op: "contains", value: "s" }], hidden: ["size", "email"] });
    expect(sameView(a, { ...a, hidden: ["email", "size"] })).toBe(true);
    expect(sameView(a, { ...a, search: "y" })).toBe(false);
    expect(sameView(a, { ...a, sort: { columnId: "name", dir: "asc" } })).toBe(false);
    expect(sameView(EMPTY_VIEW, normalizeView({}))).toBe(true);
  });

  it("reads a table and a view from the address, and builds the link", () => {
    expect(parseHash("#/t/tbl_1")).toEqual({ tableId: "tbl_1", viewId: null });
    expect(parseHash("#/t/tbl_1/v/view_9")).toEqual({ tableId: "tbl_1", viewId: "view_9" });
    expect(parseHash("")).toEqual({ tableId: null, viewId: null });
    expect(viewLink("https://dust.example:8787/", "tbl_1", "view_9")).toBe("https://dust.example:8787/#/t/tbl_1/v/view_9");
    // The address keeps its query and file name as they are; only the part after # changes.
    expect(viewLink("https://dust.example/?token=x#/t/tbl_1", "tbl_1", "view_9")).toBe("https://dust.example/?token=x#/t/tbl_1/v/view_9");
    expect(viewLink("https://dust.example/app/index.html#/t/x", "tbl_1", "view_9")).toBe("https://dust.example/app/index.html#/t/tbl_1/v/view_9");
    expect(viewLink("https://dust.example", "tbl_1", "view_9")).toBe("https://dust.example/#/t/tbl_1/v/view_9");
  });

  it("sums a view up in a few words", () => {
    expect(viewSummary(EMPTY_VIEW, columns)).toBe("all rows and columns");
    expect(viewSummary(view({ search: "acme", filters: [{ columnId: "name", op: "contains", value: "s" }], sort: { columnId: "size", dir: "desc" }, hidden: ["email"] }), columns)).toBe(
      'search "acme" · 1 filter · sorted by Employees, Z → A · 1 hidden column',
    );
    expect(viewSummary(view({ filters: [{ columnId: "name", op: "is_empty", value: "" }, { columnId: "size", op: "is_empty", value: "" }], hidden: ["email", "size"] }), columns)).toBe("2 filters · 2 hidden columns");
  });

  it("compares and sums up 1,000 views in a few milliseconds", async () => {
    const many = Array.from({ length: 1000 }, (_, i) => view({ search: `s${i}`, filters: [{ columnId: "name", op: "contains", value: String(i) }], hidden: ["size"] }));
    // The fastest of three: one slow run on a busy machine isn't slow code.
    const { ms } = await fastest(() => {
      for (const v of many) {
        sameView(v, many[0]!);
        viewSummary(v, columns);
      }
    });
    expect(ms, "1,000 comparisons and summaries").toBeLessThan(20);
  });
});
