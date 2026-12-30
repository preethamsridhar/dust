import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { guessSync, syncLine, syncRequest, type CrmSyncInfo } from "../src/lib/crmsync.ts";

const col = (id: string, name: string) => ({ id, name, config: { type: "text" as const } });

describe("CRM sync", () => {
  it("guesses the CRM and object from the record ID column an import adds", async () => {
    const { value, ms } = await fastest(() => [
      guessSync([col("c1", "Email"), col("c2", "HubSpot contact ID")]),
      guessSync([col("c1", "Name"), col("c2", "Salesforce account ID")]),
      guessSync([col("c1", "Email")]),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      { crm: "hubspot", object: "contacts", every: "daily", pull: true, push: false },
      { crm: "salesforce", object: "accounts", every: "daily", pull: true, push: false },
      // Not imported: pulling has nothing to match by, so pushing is the way.
      { crm: "hubspot", object: "contacts", every: "daily", pull: false, push: true },
    ]);
  });

  it("refuses a sync that does nothing", async () => {
    const { value, ms } = await fastest(() => [
      syncRequest({ crm: "hubspot", object: "contacts", every: "daily", pull: false, push: false }),
      syncRequest({ crm: "hubspot", object: "contacts", every: "weekly", pull: true, push: true }),
    ]);
    expect(ms).toBeLessThan(2);
    expect(value).toEqual([
      { ok: false, error: "Pick pull, push or both." },
      { ok: true, request: { crm: "hubspot", object: "contacts", every: "weekly", pull: true, push: true } },
    ]);
  });

  it("says what the sync does and did", async () => {
    const s: CrmSyncInfo = {
      crm: "hubspot", object: "contacts", every: "daily", pull: true, push: true, nextRunAt: "2026-12-31T09:00:00Z",
      last: { at: "2026-12-30T09:00:00Z", status: "done", added: 2, updated: 0, summary: "Pulled 2 new HubSpot contacts. Pushing 5 rows to HubSpot contacts." },
    };
    const { value, ms } = await fastest(() => syncLine(s));
    expect(ms).toBeLessThan(2);
    expect(value).toBe("Pulls from and pushes to HubSpot contacts daily.");
    expect(syncLine({ ...s, push: false })).toBe("Pulls from HubSpot contacts daily.");
    expect(syncLine({ ...s, pull: false, every: "hourly" })).toBe("Pushes to HubSpot contacts every hour.");
  });
});
