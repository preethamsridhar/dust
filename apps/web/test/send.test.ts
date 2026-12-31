import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { TOOL_NAMES, leftAlone, buildSendRequest, campaignWord, isAds, initialSendForm, senderWord, keepCampaign, sendButtonLabel, type SendForm, type SendState } from "../src/lib/send.ts";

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

  it("Outreach: a mailbox to send from, and custom fields named custom1 to custom150", async () => {
    const or = form({ tool: "outreach", campaign: "5", custom: [{ name: "custom3", column: "col_opener" }] });
    const { value, ms } = await fastest(() => buildSendRequest({ ...or, from: "7" }));
    expect(ms).toBeLessThan(5);
    expect(value).toEqual({ ok: true, request: { tool: "outreach", campaign: "5", campaignName: "Q1 VPs", from: "7", fields: { email: "col_email", firstName: "col_first" }, custom: { custom3: "col_opener" } } });
    expect(buildSendRequest(or)).toEqual({ ok: false, error: "Pick a mailbox to send from." });
    expect(buildSendRequest({ ...or, from: "7", custom: [{ name: "opener", column: "col_opener" }] })).toEqual({
      ok: false,
      error: "Outreach fills its own custom fields: name the variable custom1 to custom150, not opener.",
    });
    expect(buildSendRequest({ ...or, from: "7", custom: [{ name: "custom151", column: "col_opener" }] })).toMatchObject({ ok: false });
    // The other tools take no mailbox.
    expect(buildSendRequest({ ...form(), from: "7" })).toMatchObject({ ok: true, request: { tool: "smartlead" } });
    expect((buildSendRequest({ ...form(), from: "7" }) as { request: object }).request).not.toHaveProperty("from");
  });

  it("Reply.io: a first name for every lead, and its campaigns are sequences", async () => {
    const { value, ms } = await fastest(() => [
      buildSendRequest(form({ tool: "replyio", campaign: "12345", fields: { email: "col_email" } })),
      buildSendRequest(form({ tool: "replyio", campaign: "12345" })).ok,
      campaignWord("replyio"),
    ]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([{ ok: false, error: "Map a column to First name: Reply.io needs one for every lead." }, true, "sequence"]);
  });

  it("HeyReach: matched on the LinkedIn profile, sent from a LinkedIn account", async () => {
    const hey = { tool: "heyreach" as const, campaign: "77", fields: { linkedin: "col_li", firstName: "col_first" }, from: "5" };
    const { value, ms } = await fastest(() => [
      buildSendRequest(form({ ...hey, fields: { email: "col_email" } })),
      buildSendRequest(form({ ...hey, from: "" })),
      buildSendRequest(form(hey)),
      [senderWord("heyreach"), senderWord("outreach"), senderWord("smartlead")],
    ]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { ok: false, error: "Map a column to LinkedIn URL: HeyReach matches leads by it." },
      { ok: false, error: "Pick a LinkedIn account to send from." },
      {
        ok: true,
        request: { tool: "heyreach", campaign: "77", campaignName: "Q1 VPs", fields: { linkedin: "col_li", firstName: "col_first" }, custom: { opener: "col_opener" }, from: "5" },
      },
      ["LinkedIn account", "mailbox", null],
    ]);
  });

  it("Meta: an ad audience, matched by email, with no sender and no variables", async () => {
    const meta = { tool: "meta" as const, campaign: "901" };
    const { value, ms } = await fastest(() => [buildSendRequest(form(meta)), [campaignWord("meta"), senderWord("meta")]]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { ok: true, request: { tool: "meta", campaign: "901", campaignName: "Q1 VPs", fields: { email: "col_email", firstName: "col_first" }, custom: {} } },
      ["audience", null],
    ]);
  });

  it("Salesloft: a cadence, matched by email, with custom fields and no sender", async () => {
    const sl = { tool: "salesloft" as const, campaign: "11" };
    const { value, ms } = await fastest(() => [buildSendRequest(form(sl)), [campaignWord("salesloft"), senderWord("salesloft"), isAds("salesloft"), TOOL_NAMES.salesloft]]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { ok: true, request: { tool: "salesloft", campaign: "11", campaignName: "Q1 VPs", fields: { email: "col_email", firstName: "col_first" }, custom: { opener: "col_opener" } } },
      ["cadence", null, false, "Salesloft"],
    ]);
  });

  it("LinkedIn Ads: an ad audience like Meta's", async () => {
    const li = { tool: "linkedinads" as const, campaign: "7001" };
    const { value, ms } = await fastest(() => [buildSendRequest(form(li)), [campaignWord("linkedinads"), senderWord("linkedinads"), isAds("linkedinads"), isAds("smartlead")]]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { ok: true, request: { tool: "linkedinads", campaign: "7001", campaignName: "Q1 VPs", fields: { email: "col_email", firstName: "col_first" }, custom: {} } },
      ["audience", null, true, false],
    ]);
  });

  it("Google Ads: an ad audience whose id names the account too", async () => {
    const g = { tool: "googleads" as const, campaign: "1234567890/555" };
    const { value, ms } = await fastest(() => [buildSendRequest(form(g)), [campaignWord("googleads"), isAds("googleads"), TOOL_NAMES.googleads]]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { ok: true, request: { tool: "googleads", campaign: "1234567890/555", campaignName: "Q1 VPs", fields: { email: "col_email", firstName: "col_first" }, custom: {} } },
      ["audience", true, "Google Ads"],
    ]);
  });

  it("Apollo: a sequence sent from a mailbox, and no custom variables sent", async () => {
    const ap = { tool: "apollo" as const, campaign: "seq_a1", from: "ea_1" };
    const { value, ms } = await fastest(() => [
      buildSendRequest(form({ ...ap, from: "" })),
      buildSendRequest(form(ap)),
      [campaignWord("apollo"), senderWord("apollo")],
    ]);
    expect(ms).toBeLessThan(5);
    expect(value).toEqual([
      { ok: false, error: "Pick a mailbox to send from." },
      // The dialog says Apollo takes no variables: they stay in the form (for another tool) but aren't sent.
      {
        ok: true,
        request: { tool: "apollo", campaign: "seq_a1", campaignName: "Q1 VPs", fields: { email: "col_email", firstName: "col_first" }, custom: {}, from: "ea_1" },
      },
      ["sequence", "mailbox"],
    ]);
  });

  it("names what the button will do", () => {
    expect(sendButtonLabel(1)).toBe("Add 1 row");
    expect(sendButtonLabel(1200)).toBe("Add 1,200 rows");
  });
});

describe("opening the dialog again", () => {
  const tools = [
    { id: "smartlead" as const, name: "Smartlead", configured: true },
    { id: "lemlist" as const, name: "Lemlist", configured: true },
  ];
  const last = { tool: "lemlist", campaign: "cam_1", campaignName: "Founders", fields: { email: "col_email", linkedin: "col_gone" }, custom: { opener: "col_opener", ps: "col_gone" } } as unknown as SendState;

  it("drops columns deleted since the last push, falling back to the guess", async () => {
    const { value, ms } = await fastest(() => initialSendForm(tools, { email: "col_email", linkedin: "col_li" }, last, ["col_email", "col_li", "col_opener"]));
    expect(ms).toBeLessThan(2);
    expect(value).toEqual({
      tool: "lemlist",
      campaign: "cam_1",
      campaignName: "Founders",
      fields: { email: "col_email", linkedin: "col_li" },
      custom: [{ name: "opener", column: "col_opener" }],
    });
    // Outreach keeps its mailbox.
    const orLast = { ...last, tool: "outreach", campaign: "5", from: "7" } as unknown as SendState;
    expect(initialSendForm([{ id: "outreach", name: "Outreach", configured: true }], { email: "col_email" }, orLast, ["col_email"])).toMatchObject({ tool: "outreach", from: "7" });
    // No last push: the first tool with a key and the guessed fields.
    expect(initialSendForm(tools, { email: "col_email" }, null, ["col_email"])).toEqual({ tool: "smartlead", campaign: "", campaignName: "", fields: { email: "col_email" }, custom: [] });
  });

  it("forgets a campaign that is gone from the tool", async () => {
    const f = form({ campaign: "7", campaignName: "Deleted" });
    const { value, ms } = await fastest(() => [keepCampaign(f, [{ id: "42", name: "Q1 VPs", status: "active" }]), keepCampaign(form(), [{ id: "42", name: "Q1 VPs", status: "active" }])]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([{ ...f, campaign: "", campaignName: "" }, form()]);
  });
});

describe("leftAlone", () => {
  it("says whose campaigns a tool checks: Mailshake only skips people in this campaign, or unsubscribed", async () => {
    const { value, ms } = await fastest(() => [leftAlone("smartlead", "campaign"), leftAlone("replyio", "sequence"), leftAlone("mailshake", "campaign")]);
    expect(value).toEqual(["already in one of your campaigns", "already in one of your sequences", "already in this campaign or unsubscribed"]);
    expect(ms).toBeLessThan(1);
  });
});
