import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { canAdmin, canEdit, newUserProblem, ROLES, roleNote, ssoReturn, whenAgo } from "../src/lib/team.ts";

describe("team roles", () => {
  it("viewers only read; editors and admins edit; only admins manage", async () => {
    const { value, ms } = await fastest(() => (["viewer", "editor", "admin", undefined] as const).map((r) => [canEdit(r), canAdmin(r)]));
    expect(ms).toBeLessThan(2);
    // No role means no accounts: one person runs this Dust and can do everything.
    expect(value).toEqual([[false, false], [true, false], [true, true], [true, true]]);
  });

  it("explains each role in words", () => {
    expect(ROLES.map((r) => [r, roleNote(r)])).toEqual([
      ["viewer", "Sees every table; changes nothing."],
      ["editor", "Edits and runs tables, which spends provider credits."],
      ["admin", "Also changes settings and API keys, and manages people."],
    ]);
  });
});

describe("adding a person", () => {
  it("refuses what the server would, in the same words", async () => {
    const ok = { email: "grace@acme.example", password: "a long enough password" };
    const { value, ms } = await fastest(() => [
      newUserProblem(ok),
      newUserProblem({ ...ok, email: "grace" }),
      newUserProblem({ ...ok, email: " Grace@Acme.example " }),
      newUserProblem({ ...ok, password: "short" }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual(["", "That isn't an email address.", "", "A password needs at least 10 characters."]);
  });
});

describe("coming back from single sign-on", () => {
  it("reads the one-time code or the problem from the URL fragment, and ignores everything else", async () => {
    const { value, ms } = await fastest(() => [
      ssoReturn("#sso=abc_123"),
      ssoReturn("#sso-error=Single%20sign-on%20failed%3A%20User%20cancelled"),
      ssoReturn("#/t/tbl_1"),
      ssoReturn(""),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([{ code: "abc_123" }, { error: "Single sign-on failed: User cancelled" }, null, null]);
  });
});

describe("activity times", () => {
  it("says how long ago, then the date once it's more than a day", async () => {
    const now = new Date("2026-12-31T15:00:00Z");
    const at = ["2026-12-31T14:59:40Z", "2026-12-31T14:12:00Z", "2026-12-31T09:00:00Z", "2026-12-29T09:00:00Z", "2025-06-01T09:00:00Z"];
    const { value, ms } = await fastest(() => at.map((t) => whenAgo(t, now)));
    expect(ms).toBeLessThan(2);
    expect(value).toEqual(["just now", "48 min ago", "6 h ago", "Dec 29", "Jun 1, 2025"]);
  });
});
