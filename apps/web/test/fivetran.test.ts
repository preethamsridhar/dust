import { describe, expect, it } from "vitest";
import { fivetranBody, fivetranSummary } from "../src/lib/fivetran.ts";
import { COLD_CALL_MS, fastest } from "../../../packages/core/test/timing.ts";

const hook = "https://webhooks.fivetran.com/webhooks/7f1c2a9e";

describe("fivetranBody", () => {
  it("sends the URL, and the header and secret only when a secret is typed", () => {
    expect(fivetranBody({ url: ` ${hook} `, header: "", secret: "" })).toEqual({ url: hook, header: "" });
    expect(fivetranBody({ url: hook, header: " X-Dust-Secret ", secret: "s3cret" })).toEqual({ url: hook, header: "X-Dust-Secret", secret: "s3cret" });
  });

  it("keeps the saved secret when the header is unchanged and the secret left blank", () => {
    expect(fivetranBody({ url: hook, header: "X-Dust-Secret", secret: "" }, { header: "X-Dust-Secret", hasSecret: true, url: hook })).toEqual({ url: hook });
    // Another connection doesn't get this one's secret.
    expect(fivetranBody({ url: hook + "2", header: "X-Dust-Secret", secret: "" }, { header: "X-Dust-Secret", hasSecret: true, url: hook })).toEqual({
      error: "Give the secret for the X-Dust-Secret header, or leave both empty.",
    });
  });

  it("says what is wrong before anything is sent", () => {
    expect(fivetranBody({ url: "", header: "", secret: "" })).toEqual({ error: "Paste the webhook URL from your Fivetran Webhooks connection." });
    expect(fivetranBody({ url: "https://example.com/webhooks/x", header: "", secret: "" })).toEqual({
      error: "A Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>.",
    });
    expect(fivetranBody({ url: hook, header: "X-Secret", secret: "" })).toEqual({ error: "Give the secret for the X-Secret header, or leave both empty." });
    expect(fivetranBody({ url: hook, header: "", secret: "s" })).toEqual({ error: "Name the header the secret goes in, as set in Fivetran." });
  });

  it("is instant", async () => {
    const { ms } = await fastest(() => fivetranBody({ url: hook, header: "X", secret: "s" }));
    expect(ms).toBeLessThan(COLD_CALL_MS / 50);
  });
});

describe("fivetranSummary", () => {
  it("counts the rows and says when they reach the warehouse", () => {
    expect(fivetranSummary({ rows: 1, batches: 1 })).toBe("Sent 1 row to Fivetran: it loads them into your warehouse on its next sync.");
    expect(fivetranSummary({ rows: 1200, batches: 3 })).toBe("Sent 1,200 rows to Fivetran: it loads them into your warehouse on its next sync.");
  });
});
