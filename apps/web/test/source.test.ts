import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { sourceName } from "../src/lib/source.ts";

const providers = [{ id: "hunter", name: "Hunter" }];

describe("sourceName", () => {
  it("names where a value came from in words, quickly", async () => {
    expect(sourceName("claude", providers)).toBe("Claude");
    expect(sourceName("manual", providers)).toBe("Typed by hand");
    expect(sourceName("mcp", providers)).toBe("Written by an agent (MCP)");
    expect(sourceName("webhook", providers)).toBe("Inbound webhook");
    expect(sourceName("lookup", providers)).toBe("Another table (lookup)");
    expect(sourceName("score", providers)).toBe("Lead score rules");
    expect(sourceName("hunter", providers)).toBe("Hunter");
    expect(sourceName("someone-new", providers)).toBe("someone-new");
    const { ms } = await fastest(() => {
      for (let i = 0; i < 10_000; i++) sourceName(i % 2 ? "hunter" : "mcp", providers);
    });
    expect(ms).toBeLessThan(20);
  });
});
