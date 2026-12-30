import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { audienceRequest, audienceSummary, keyChoices } from "../src/lib/audience.ts";

const tables = [
  { id: "t1", name: "Contacts" },
  { id: "t2", name: "Signals" },
];

describe("audiences", () => {
  it("offers as keys the columns every picked source has, any case, in the first source's spelling", () => {
    const cols = { t1: ["Email", "Name", "Lifecycle"], t2: ["email", "Name", "Job change"] };
    expect(keyChoices(["t1", "t2"], cols)).toEqual(["Email", "Name"]);
    expect(keyChoices(["t2"], cols)).toEqual(["email", "Name", "Job change"]);
    expect(keyChoices([], cols)).toEqual([]);
    expect(keyChoices(["t1", "t3"], cols)).toEqual([]); // t3's columns not loaded yet
  });

  it("checks the form before sending it", () => {
    const ok = { name: " Hot leads ", key: "Email", sources: [{ tableId: "t1", viewId: "v1" }, { tableId: "t2", viewId: "" }] };
    expect(audienceRequest(ok, true, tables)).toEqual({ name: "Hot leads", key: "Email", sources: [{ tableId: "t1", viewId: "v1" }, { tableId: "t2" }] });
    expect(audienceRequest({ ...ok, name: " " }, true, tables)).toEqual({ error: "Name the audience." });
    expect(audienceRequest({ ...ok, name: "" }, false, tables)).toEqual({ key: "Email", sources: [{ tableId: "t1", viewId: "v1" }, { tableId: "t2" }] });
    expect(audienceRequest({ ...ok, key: "" }, true, tables)).toEqual({ error: "Pick the column rows are matched on." });
    expect(audienceRequest({ ...ok, sources: [{ tableId: "", viewId: "" }] }, true, tables)).toEqual({ error: "Pick a table for every source." });
    expect(audienceRequest({ ...ok, sources: [] }, true, tables)).toEqual({ error: "Add at least one source table." });
    expect(audienceRequest({ ...ok, sources: [ok.sources[0]!, ok.sources[0]!] }, true, tables)).toEqual({ error: "Contacts is a source twice." });
  });

  it("sums an audience up in one line", () => {
    const now = Date.parse("2026-12-30T12:00:00Z");
    const a = {
      key: "Email",
      sources: [
        { tableId: "t1", tableName: "Contacts", viewId: "v1", viewName: "Leads" },
        { tableId: "t2", tableName: "Signals" },
      ],
      rows: 4,
      added: 1,
      updated: 0,
      removed: 1,
      refreshedAt: "2026-12-30T11:58:00Z",
    };
    expect(audienceSummary(a, now)).toBe("Contacts (Leads) and Signals, matched on Email · 4 rows · refreshed 2 min ago");
    expect(audienceSummary({ ...a, rows: 1, sources: [a.sources[1]!], note: "a source table was deleted" }, now)).toBe(
      "Signals, matched on Email · 1 row · refreshed 2 min ago · a source table was deleted",
    );
  });

  it("works out key choices for 10 sources of 200 columns in well under a frame", async () => {
    const ids = Array.from({ length: 10 }, (_, i) => `t${i}`);
    const cols = Object.fromEntries(ids.map((id) => [id, Array.from({ length: 200 }, (_, j) => `Column ${j}`)]));
    const { ms } = await fastest(() => keyChoices(ids, cols));
    expect(ms, "ms for key choices").toBeLessThan(2);
  });
});
