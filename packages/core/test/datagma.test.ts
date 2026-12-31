import { describe, expect, it, vi } from "vitest";
import { PROVIDERS } from "../src/providers/index.ts";
import type { ProviderContext } from "../src/providers/types.ts";
import { COLD_CALL_MS, fastest } from "./timing.ts";

const SEARCH = "https://gateway.datagma.net/api/ingress/v1/search";
const LI = { linkedin_url: "https://www.linkedin.com/in/ada-lovelace" };

function fake(body: unknown, status = 200) {
  const calls: string[] = [];
  const fetchFn = vi.fn(async (url: string | URL) => {
    calls.push(String(url));
    if (!String(url).startsWith(SEARCH)) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
  });
  const ctx: ProviderContext = { fetch: fetchFn as unknown as typeof fetch, keys: { datagma: "dg-key" }, resolveMx: async () => [], resolveHost: async () => ["93.184.215.14"] };
  return { ctx, calls };
}

describe("datagma", () => {
  it("finds a mobile from a LinkedIn profile, international format, the credits it burned", async () => {
    const { value, ms } = await fastest(async () => {
      const f = fake({
        httpStatusCode: 200,
        creditBurn: 30,
        person: {
          phones: [
            { type: "work_phone", country_code: 44, number: 2071234567, display_international: "+44 20 7123 4567" },
            { type: "mobile", country_code: 44, number: 7700900123, display_international: "+44 7700 900123", linkedWhatsapp: true },
          ],
        },
      });
      return { calls: f.calls, out: await PROVIDERS.datagma!.run("phone_number", LI, f.ctx) };
    });
    expect(ms).toBeLessThan(COLD_CALL_MS);
    expect(value.out).toEqual({ fields: { phone: "+44 7700 900123", phone_type: "mobile" }, credits: 30 });
    const q = new URL(value.calls[0]!).searchParams;
    expect([q.get("apiId"), q.get("username"), q.get("minimumMatch")]).toEqual(["dg-key", LI.linkedin_url, "1"]);
  });

  it("falls back to the first number, built from its parts; no phone is a free miss", async () => {
    const run = async (body: unknown) => PROVIDERS.datagma!.run("phone_number", LI, fake(body).ctx);
    expect(await run({ person: { phones: [{ type: "landline", country_code: 1, number: 5125550100 }] } })).toEqual({ fields: { phone: "+15125550100", phone_type: "landline" }, credits: 1 });
    expect(await run({ httpStatusCode: 200, personsCount: 0, creditBurn: 0 })).toEqual({ fields: {}, credits: 0 });
    expect(await run({ person: { phones: [] } })).toEqual({ fields: {}, credits: 0 });
    await expect(PROVIDERS.datagma!.run("phone_number", LI, fake({ code: 16, message: "invalid apiId" }, 401).ctx)).rejects.toThrow("API key rejected");
  });
});
