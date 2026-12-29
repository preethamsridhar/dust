import { describe, expect, it, vi } from "vitest";
import { extractPath, runHttpRequest, type HttpConfig, type HttpRunContext } from "../src/httpColumn.ts";
import { ProviderError } from "../src/providers/types.ts";
import { COLD_CALL_MS } from "./timing.ts";

type Handler = (url: string, init: RequestInit) => Response | Promise<Response>;

function ctx(handler: Handler, extra: Partial<HttpRunContext> = {}) {
  const calls: { url: string; init: RequestInit }[] = [];
  const fetchFn = vi.fn(async (url: string | URL, init: RequestInit = {}) => {
    calls.push({ url: String(url), init });
    return handler(String(url), init);
  });
  const c: HttpRunContext = {
    fetch: fetchFn as unknown as typeof fetch,
    resolveHost: async (h) => (h.endsWith(".internal.example") ? ["10.0.0.5"] : ["93.184.215.14"]),
    secret: (name) => ({ API_TOKEN: "s3cret-token" })[name],
    retryBaseMs: 0,
    ...extra,
  };
  return { c, calls };
}

const get = (url: string, extra: Partial<HttpConfig> = {}): HttpConfig => ({ method: "GET", url, headers: [], ...extra });

describe("extractPath", () => {
  const data = { data: { company: { name: "Acme", tags: ["b2b", "saas"] } }, items: [{ id: 1 }, { id: 2 }], n: 0, ok: false };
  it.each([
    ["data.company.name", "Acme"],
    ["$.data.company.name", "Acme"],
    ["items[1].id", 2],
    ["data.company.tags[0]", "b2b"],
    ["items.0.id", 1],
    ["n", 0],
    ["ok", false],
    ["data.missing.deep", undefined],
    ["items[9].id", undefined],
  ])("%s", (path, expected) => expect(extractPath(data, path)).toEqual(expected));
});

describe("runHttpRequest", () => {
  it("fills the URL from the row (encoded), extracts a field, and is quick", async () => {
    const { c, calls } = ctx(() => Response.json({ data: { company: { name: "Acme Rockets" } } }));
    const started = performance.now();
    const res = await runHttpRequest(get("https://api.example.com/lookup?q={{Company}}&d={{domain}}", { extract: "data.company.name" }), { Company: "Acme & Co", Domain: "acme.io" }, c);
    expect(performance.now() - started, "request overhead with an instant server").toBeLessThan(COLD_CALL_MS);
    expect(res).toMatchObject({ value: "Acme Rockets", status: 200 });
    expect(calls[0]!.url).toBe("https://api.example.com/lookup?q=Acme%20%26%20Co&d=acme.io");
  });

  it("returns compact JSON for objects, plain text for text, and nothing for an empty match", async () => {
    const json = ctx(() => Response.json({ a: 1, b: [true] }));
    expect((await runHttpRequest(get("https://api.example.com/x"), {}, json.c)).value).toBe('{"a":1,"b":[true]}');
    const text = ctx(() => new Response("  hello world \n", { headers: { "content-type": "text/plain" } }));
    expect((await runHttpRequest(get("https://api.example.com/x"), {}, text.c)).value).toBe("hello world");
    const miss = ctx(() => Response.json({ data: null }));
    expect((await runHttpRequest(get("https://api.example.com/x", { extract: "data.name" }), {}, miss.c)).value).toBeNull();
  });

  it("sends a JSON body with values safely escaped, defaulting the content type", async () => {
    const { c, calls } = ctx(() => Response.json({ ok: true }));
    await runHttpRequest({ method: "POST", url: "https://hooks.example.com/in", headers: [], body: '{"name": "{{Name}}", "note": "{{Note}}"}' }, { Name: 'Ada "The Countess"', Note: "line1\nline2" }, c);
    const init = calls[0]!.init;
    expect(init.method).toBe("POST");
    expect(new Headers(init.headers).get("content-type")).toBe("application/json");
    expect(JSON.parse(String(init.body))).toEqual({ name: 'Ada "The Countess"', note: "line1\nline2" });
  });

  it("puts secrets in headers server-side and never echoes them back", async () => {
    const { c, calls } = ctx(() => Response.json({ ok: true }));
    const res = await runHttpRequest(
      get("https://api.example.com/x?key={{secret:API_TOKEN}}", { headers: [{ name: "Authorization", value: "Bearer {{secret:API_TOKEN}}" }, { name: "X-Evil", value: "a\r\nInjected: 1" }] }),
      {},
      c,
    );
    const headers = new Headers(calls[0]!.init.headers);
    expect(headers.get("authorization")).toBe("Bearer s3cret-token");
    expect(headers.get("x-evil")).toBe("a  Injected: 1");
    expect(calls[0]!.url).toContain("key=s3cret-token");
    expect(res.url).not.toContain("s3cret-token");
    expect(res.url).toContain("key=%E2%80%A2%E2%80%A2%E2%80%A2"); // •••
  });

  it("fails clearly when a secret isn't set", async () => {
    const { c, calls } = ctx(() => Response.json({}));
    await expect(runHttpRequest(get("https://api.example.com/x", { headers: [{ name: "X-Key", value: "{{secret:NOPE}}" }] }), {}, c)).rejects.toThrow(
      /DUST_SECRET_NOPE is not set/,
    );
    expect(calls).toHaveLength(0);
  });

  it("reports missing inputs without calling anything", async () => {
    const { c, calls } = ctx(() => Response.json({}));
    const res = await runHttpRequest(get("https://api.example.com/{{Domain}}?n={{Name}}"), { Domain: "", Name: "Ada" }, c);
    expect(res).toMatchObject({ value: null, missing: ["Domain"] });
    expect(calls).toHaveLength(0);
  });

  it.each([
    ["http://127.0.0.1/admin"],
    ["http://localhost:8787/api/settings"],
    ["http://169.254.169.254/latest/meta-data/"],
    ["http://db.internal.example/"],
    ["file:///etc/passwd"],
    ["ftp://files.example.com/x"],
  ])("refuses %s", async (url) => {
    const { c, calls } = ctx(() => Response.json({}));
    await expect(runHttpRequest(get(url), {}, c)).rejects.toBeInstanceOf(ProviderError);
    expect(calls).toHaveLength(0);
  });

  it("refuses a redirect into a private network", async () => {
    const { c, calls } = ctx((url) => (url.startsWith("https://api.example.com") ? new Response(null, { status: 302, headers: { location: "http://10.1.2.3/secret" } }) : Response.json({ leaked: true })));
    await expect(runHttpRequest(get("https://api.example.com/x"), {}, c)).rejects.toThrow(/private/);
    expect(calls).toHaveLength(1);
  });

  it("turns error statuses into readable errors, and retries rate limits", async () => {
    const notFound = ctx(() => new Response('{"error":"no such company"}', { status: 404 }));
    await expect(runHttpRequest(get("https://api.example.com/x"), {}, notFound.c)).rejects.toThrow(/HTTP 404.*no such company/);

    let n = 0;
    const flaky = ctx(() => (++n < 2 ? new Response("slow down", { status: 429, headers: { "retry-after": "0" } }) : Response.json({ v: "ok" })));
    expect((await runHttpRequest(get("https://api.example.com/x", { extract: "v" }), {}, flaky.c)).value).toBe("ok");
    expect(flaky.calls).toHaveLength(2);
  });

  it("caps very long values", async () => {
    const { c } = ctx(() => new Response("x".repeat(50_000), { headers: { "content-type": "text/plain" } }));
    const res = await runHttpRequest(get("https://api.example.com/x"), {}, c);
    expect(res.value!.length).toBeLessThanOrEqual(10_000);
  });
});
