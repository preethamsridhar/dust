import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { automationBody, describeAction, runLine, sendActionFrom, type AutomationDraft } from "../src/lib/automations.ts";
import type { SendState } from "../src/lib/send.ts";

const columns = [
  { id: "c1", name: "Email", config: { type: "text" as const } },
  { id: "c2", name: "Score", config: { type: "text" as const } },
];

const lastSend = {
  id: "s1", tool: "smartlead", toolName: "Smartlead", campaign: "42", campaignName: "Q1 VPs", fields: { email: "c1" }, custom: { opener: "c2" },
  status: "done", rows: 3, leads: 3, noEmail: 0, duplicates: 0, sent: 3, added: 3, already: 0, refused: 0, problems: [], startedAt: "2026-12-01T00:00:00.000Z", summary: "",
} as SendState;

const draft = (over: Partial<AutomationDraft>): AutomationDraft => ({
  name: "Hot leads",
  condition: { match: "all", rules: [{ columnId: "c2", op: "greater_than", value: "70" }] },
  kind: "send",
  send: sendActionFrom(lastSend),
  crm: "hubspot",
  object: "contacts",
  url: "",
  existing: false,
  ...over,
});

describe("automations", () => {
  it("builds what the server is sent, or says what to fix first", async () => {
    const { value, ms } = await fastest(() => [
      automationBody(draft({})),
      automationBody(draft({ kind: "crm", existing: true })),
      automationBody(draft({ kind: "webhook", url: " https://hooks.example/x " })),
      automationBody(draft({ name: "  " })),
      automationBody(draft({ condition: { match: "all", rules: [] } })),
      automationBody(draft({ kind: "send", send: null })),
      automationBody(draft({ kind: "webhook", url: "hooks.example/x" })),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      {
        ok: true,
        body: {
          name: "Hot leads",
          when: { match: "all", rules: [{ columnId: "c2", op: "greater_than", value: "70" }] },
          action: { kind: "send", send: { tool: "smartlead", campaign: "42", campaignName: "Q1 VPs", fields: { email: "c1" }, custom: { opener: "c2" } } },
          existing: false,
        },
      },
      { ok: true, body: expect.objectContaining({ action: { kind: "crm", crm: "hubspot", object: "contacts" }, existing: true }) },
      { ok: true, body: expect.objectContaining({ action: { kind: "webhook", url: "https://hooks.example/x" } }) },
      { ok: false, error: "Name the automation." },
      { ok: false, error: "Add a rule: an automation acts on the rows that come to match it." },
      { ok: false, error: "Add rows to a campaign once first (Send → Add to a campaign), so Dust knows which campaign and fields to use." },
      { ok: false, error: "The webhook URL starts with https:// or http://." },
    ]);
  });

  it("says what an automation does, in a line", async () => {
    const { value, ms } = await fastest(() => [
      describeAction({ kind: "send", send: sendActionFrom(lastSend)! }),
      describeAction({ kind: "send", send: { ...sendActionFrom(lastSend)!, tool: "salesloft", campaignName: "Enterprise" } }),
      describeAction({ kind: "crm", crm: "pipedrive", object: "persons" }),
      describeAction({ kind: "webhook", url: "https://hooks.slack.example/services/T0/B0/x" }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      "Add to Smartlead's Q1 VPs campaign",
      "Add to Salesloft's Enterprise cadence",
      "Push to Pipedrive persons",
      "Post to hooks.slack.example",
    ]);
  });

  it("sums up how an automation has gone", async () => {
    const now = Date.parse("2026-12-31T12:00:00Z");
    const { value, ms } = await fastest(() => [
      runLine({ fired: 0, last: null }, now),
      runLine({ fired: 1, last: { at: now - 5 * 60_000, rows: 1, status: "done", detail: "Posted 1 row to hooks.example." } }, now),
      runLine({ fired: 12, last: { at: now - 30_000, rows: 2, status: "failed", detail: "hooks.example refused the rows (HTTP 400)" } }, now),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      "Hasn't acted on a row yet.",
      "Acted on 1 row. Last: Posted 1 row to hooks.example. (5 min ago)",
      "Acted on 12 rows. Last: hooks.example refused the rows (HTTP 400) (just now)",
    ]);
  });
});
