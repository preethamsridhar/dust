import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { canAdmin, canEdit, newUserProblem, ROLES, roleNote } from "../src/lib/team.ts";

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
