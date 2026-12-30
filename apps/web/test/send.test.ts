import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { buildSendRequest, sendButtonLabel, type SendForm } from "../src/lib/send.ts";

const form = (over: Partial<SendForm> = {}): SendForm => ({
  tool: "smartlead",
  campaign: "42",
  campaignName: "Q1 VPs",
  fields: { email: "col_email", firstName: "col_first", lastName: "" },
  custom: [{ name: "opener", column: "col_opener" }],
  ...over,
});

describe("Add rows to a campaign", () => {
  it("builds the request, leaving out fields and variables with no column", async () => {
    const { value, ms } = await fastest(() => buildSendRequest(form({ custom: [{ name: " opener ", column: "col_opener" }, { name: "", column: "" }] })));
    expect(ms).toBeLessThan(5);
    expect(value).toEqual({
      ok: true,
      request: { tool: "smartlead", campaign: "42", campaignName: "Q1 VPs", fields: { email: "col_email", firstName: "col_first" }, custom: { opener: "col_opener" } },
    });
  });

  it("refuses what the server would refuse, in the same words", () => {
    expect(buildSendRequest(form({ tool: "" }))).toEqual({ ok: false, error: "Pick a sending tool." });
    expect(buildSendRequest(form({ campaign: "" }))).toEqual({ ok: false, error: "Pick a campaign." });
    expect(buildSendRequest(form({ fields: { firstName: "col_first" } }))).toEqual({ ok: false, error: "Map a column to Email: Smartlead matches leads by it." });
    expect(buildSendRequest(form({ custom: [{ name: "bad name!", column: "col_opener" }] }))).toEqual({
      ok: false,
      error: "Custom variable names are letters, digits and underscores: bad name!",
    });
    expect(buildSendRequest(form({ custom: [{ name: "opener", column: "" }] }))).toEqual({ ok: false, error: "Pick a column for opener." });
    expect(buildSendRequest(form({ custom: [{ name: "opener", column: "a" }, { name: "Opener", column: "b" }] }))).toEqual({ ok: false, error: "Opener is used twice." });
  });

  it("names what the button will do", () => {
    expect(sendButtonLabel(1)).toBe("Add 1 row");
    expect(sendButtonLabel(1200)).toBe("Add 1,200 rows");
  });
});
