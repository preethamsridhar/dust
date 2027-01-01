import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { attachmentName } from "../src/lib/api.ts";

describe("attachmentName", () => {
  it("reads the file name a download was sent with, or falls back", async () => {
    const { value, ms } = await fastest(() => attachmentName('attachment; filename="dust-backup-20270101-120000.db"', "dust.db"));
    expect(ms).toBeLessThan(5);
    expect(value).toBe("dust-backup-20270101-120000.db");
    expect(attachmentName(null, "dust.db")).toBe("dust.db");
    expect(attachmentName("attachment", "dust.db")).toBe("dust.db");
    // A name can't point into another folder.
    expect(attachmentName('attachment; filename="../../evil.db"', "dust.db")).toBe("evil.db");
  });
});
