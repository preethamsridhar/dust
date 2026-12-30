import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { outreachReturn } from "../src/lib/outreach.ts";

describe("coming back from Outreach's sign-in", () => {
  it("says it is connected and goes back to the table you were on", async () => {
    const { value, ms } = await fastest(() => outreachReturn("#outreach=connected", "#/t/tbl_1/v/view_2"));
    expect(ms).toBeLessThan(2);
    expect(value).toEqual({ text: "Outreach is connected: Send → Add to a campaign can use your sequences.", tone: "info", hash: "#/t/tbl_1/v/view_2" });
  });

  it("shows why it failed, and keeps only a table link as the way back", () => {
    expect(outreachReturn("#outreach=Outreach%20said%3A%20access%20denied", "javascript:alert(1)")).toEqual({
      text: "Outreach isn't connected: Outreach said: access denied",
      tone: "error",
      hash: "",
    });
  });

  it("leaves every other link alone", () => {
    expect(outreachReturn("#/t/tbl_1", null)).toBeNull();
    expect(outreachReturn("", null)).toBeNull();
  });
});
