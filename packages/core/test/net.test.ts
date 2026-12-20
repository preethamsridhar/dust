import { describe, expect, it, vi } from "vitest";
import { parseRetryAfter } from "../src/providers/http.ts";
import { PROVIDERS } from "../src/providers/index.ts";
import { isPrivateIp, readTextLimited } from "../src/providers/net.ts";
import type { ProviderContext } from "../src/providers/types.ts";

describe("isPrivateIp", () => {
  it.each([
    ["127.0.0.1", true],
    ["10.1.2.3", true],
    ["172.16.0.1", true],
    ["172.31.255.255", true],
    ["172.32.0.1", false],
    ["192.168.1.1", true],
    ["169.254.169.254", true], // cloud metadata endpoint
    ["100.64.0.1", true],
    ["0.0.0.0", true],
    ["224.0.0.1", true],
    ["8.8.8.8", false],
    ["93.184.215.14", false],
    ["::1", true],
    ["::", true],
    ["fd00::1", true],
    ["fe80::1", true],
    ["::ffff:10.0.0.1", true],
    ["::ffff:8.8.8.8", false],
    ["2606:4700::1111", false],
    ["not-an-ip", true],
  ])("%s -> %s", (ip, expected) => {
    expect(isPrivateIp(ip)).toBe(expected);
  });
});

describe("parseRetryAfter", () => {
  it("reads seconds and HTTP dates", () => {
    expect(parseRetryAfter("7")).toBe(7000);
    const now = Date.parse("2026-12-20T10:00:00Z");
    expect(parseRetryAfter("Sun, 20 Dec 2026 10:00:30 GMT", now)).toBe(30_000);
    expect(parseRetryAfter(null)).toBeUndefined();
    expect(parseRetryAfter("soon")).toBeUndefined();
  });
});

describe("readTextLimited", () => {
  it("stops reading a huge body at the limit", async () => {
    let pulled = 0;
    const stream = new ReadableStream<Uint8Array>({
      pull(ctrl) {
        pulled++;
        ctrl.enqueue(new TextEncoder().encode("x".repeat(1000)));
      },
    });
    const text = await readTextLimited(new Response(stream), 2500);
    expect(text.length).toBe(2500);
    expect(pulled).toBeLessThan(10);
  });
});

describe("website provider SSRF guard", () => {
  const page = '<title>Acme</title>';
  function ctx(opts: { ips: Record<string, string[]>; responses: Record<string, Response> }): ProviderContext & { fetched: string[] } {
    const fetched: string[] = [];
    return {
      fetched,
      keys: {},
      resolveMx: async () => [],
      resolveHost: async (h) => opts.ips[h] ?? [],
      fetch: vi.fn(async (url: string | URL) => {
        fetched.push(String(url));
        return opts.responses[String(url)]?.clone() ?? new Response("", { status: 404 });
      }) as unknown as typeof fetch,
    };
  }

  it("refuses a public-looking name that resolves to a private address", async () => {
    const c = ctx({ ips: { "evil.example": ["10.0.0.5"] }, responses: {} });
    await expect(PROVIDERS.website!.run("company_profile", { domain: "evil.example" }, c)).rejects.toThrow(/private address/);
    expect(c.fetched).toEqual([]);
  });

  it("refuses a redirect into the private network", async () => {
    const c = ctx({
      ips: { "acme.io": ["93.184.215.14"] },
      responses: { "https://acme.io/": new Response(null, { status: 302, headers: { location: "http://169.254.169.254/latest/meta-data" } }) },
    });
    await expect(PROVIDERS.website!.run("company_profile", { domain: "acme.io" }, c)).rejects.toThrow(/private address/);
    expect(c.fetched).toEqual(["https://acme.io/"]);
  });

  it("follows safe redirects and reads the final page", async () => {
    const c = ctx({
      ips: { "acme.io": ["93.184.215.14"], "www.acme.io": ["93.184.215.15"] },
      responses: {
        "https://acme.io/": new Response(null, { status: 301, headers: { location: "https://www.acme.io/home" } }),
        "https://www.acme.io/home": new Response(page, { headers: { "content-type": "text/html" } }),
      },
    });
    const res = await PROVIDERS.website!.run("company_profile", { domain: "acme.io" }, c);
    expect(res.fields.name).toBe("Acme");
  });

  it("gives up after too many redirects", async () => {
    const loop = () => new Response(null, { status: 302, headers: { location: "https://acme.io/" } });
    const c = ctx({ ips: { "acme.io": ["93.184.215.14"] }, responses: {} });
    (c.fetch as unknown as ReturnType<typeof vi.fn>).mockImplementation(async (u: string) => {
      c.fetched.push(u);
      return loop();
    });
    const res = await PROVIDERS.website!.run("company_profile", { domain: "acme.io" }, c);
    expect(res.fields).toEqual({});
    expect(c.fetched.length).toBe(5);
  });
});
