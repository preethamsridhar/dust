import { describe, expect, it } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { deliveryLine, hookUrl, secretCurl, signingSnippet } from "../src/lib/hook.ts";

describe("inbound webhook helpers", () => {
  it("builds the full URL from the page's origin", () => {
    expect(hookUrl("https://dust.acme.example", "/hooks/hk_abc")).toBe("https://dust.acme.example/hooks/hk_abc");
    expect(hookUrl("http://localhost:5173/", "/hooks/hk_abc")).toBe("http://localhost:5173/hooks/hk_abc");
  });

  it("gives a curl line with the secret header, quoted for a shell", () => {
    const line = secretCurl("https://d.example/hooks/hk_1", "whsec_x");
    expect(line).toContain("-H 'X-Dust-Secret: whsec_x'");
    expect(line).toContain(`--data '{"email":"ada@acme.example","First name":"Ada"}'`);
    expect(line.startsWith("curl -X POST 'https://d.example/hooks/hk_1'")).toBe(true);
  });

  it("gives a signing snippet that uses the timestamp and raw body", () => {
    const s = signingSnippet("https://d.example/hooks/hk_1");
    expect(s).toContain('createHmac("sha256", process.env.DUST_HOOK_SECRET)');
    expect(s).toContain("`${t}.${body}`");
    expect(s).toContain('"X-Dust-Signature": `t=${t},v1=${sig}`');
  });

  it("describes each delivery in a few words, quickly", async () => {
    const base = { at: "2026-12-29T12:00:00.000Z", added: 0, updated: 0, error: null, deliveryId: null };
    expect(deliveryLine({ ...base, status: 202, added: 3, updated: 1 })).toBe("3 added, 1 updated");
    expect(deliveryLine({ ...base, status: 202 })).toBe("nothing to add");
    expect(deliveryLine({ ...base, status: 401, error: "signature doesn't match" })).toBe("refused: signature doesn't match");
    const { ms } = await fastest(() => {
      for (let i = 0; i < 10_000; i++) deliveryLine({ ...base, status: 202, added: i });
    });
    expect(ms).toBeLessThan(20);
  });
});
