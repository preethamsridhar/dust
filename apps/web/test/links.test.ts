import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { safeHref } from "../src/lib/links.ts";

describe("safeHref", () => {
  it("links only http and https addresses: anything else could run script when clicked", async () => {
    const { value, ms } = await fastest(() => safeHref("https://news.example/acme"));
    expect(ms).toBeLessThan(5);
    expect(value).toBe("https://news.example/acme");
    expect(safeHref("http://acme.example")).toBe("http://acme.example");
    expect(safeHref("  HTTPS://acme.example/a  ")).toBe("HTTPS://acme.example/a");
    for (const bad of ["javascript:alert(1)", " JavaScript:alert(1)", "java\tscript:alert(1)", "data:text/html,<script>alert(1)</script>", "vbscript:x", "//evil.example", "acme.example", ""]) {
      expect(safeHref(bad), bad).toBeNull();
    }
  });
});
