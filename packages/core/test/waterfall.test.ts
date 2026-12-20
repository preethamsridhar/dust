import { describe, expect, it, vi } from "vitest";
import { createLimiter } from "../src/limiter.ts";
import type { Provider, ProviderContext, ProviderResult } from "../src/providers/types.ts";
import { ProviderError } from "../src/providers/types.ts";
import { runWaterfall, type ResultCache } from "../src/waterfall.ts";

const ctx = (keys: Record<string, string> = {}): ProviderContext => ({
  fetch: vi.fn() as unknown as typeof fetch,
  keys,
  resolveMx: async () => [],
});

function fake(id: string, result: ProviderResult | Error, opts: { keyEnv?: string } = {}): Provider & { calls: number } {
  const p = {
    id,
    name: id,
    description: "",
    keyEnv: opts.keyEnv,
    recipes: ["work_email" as const],
    calls: 0,
    async run() {
      p.calls++;
      if (result instanceof Error) throw result;
      return result;
    },
  };
  return p;
}

const input = { first_name: "Ada", last_name: "Lovelace", domain: "acme.io" };
const hit = (email: string, confidence?: number, credits = 1): ProviderResult => ({
  fields: { email },
  confidence,
  credits,
});
const miss: ProviderResult = { fields: {}, credits: 0 };

describe("runWaterfall", () => {
  it("stops at the first provider that answers, so later (paid) ones are never called", async () => {
    const a = fake("a", miss);
    const b = fake("b", hit("ada@acme.io", 90));
    const c = fake("c", hit("other@acme.io", 99));
    const res = await runWaterfall({
      recipe: "work_email",
      output: "email",
      input,
      providers: ["a", "b", "c"],
      ctx: ctx(),
      registry: { a, b, c },
    });
    expect(res.value).toBe("ada@acme.io");
    expect(res.provider).toBe("b");
    expect(res.credits).toBe(1);
    expect(c.calls).toBe(0);
    expect(res.attempts.map((x) => x.outcome)).toEqual(["miss", "hit"]);
  });

  it("skips providers with no key and records errors without stopping", async () => {
    const paid = fake("paid", hit("x@acme.io"), { keyEnv: "PAID_KEY" });
    const broken = fake("broken", new ProviderError("rate limited", 429, true));
    const ok = fake("ok", hit("ada@acme.io", 80));
    const res = await runWaterfall({
      recipe: "work_email",
      output: "email",
      input,
      providers: ["paid", "broken", "ok"],
      ctx: ctx(),
      registry: { paid, broken, ok },
      sleep: async () => undefined,
    });
    expect(paid.calls).toBe(0);
    expect(broken.calls).toBe(3); // first try + 2 retries for a retryable error
    expect(res.attempts.map((a) => [a.provider, a.outcome, a.note])).toEqual([
      ["paid", "skipped", "no API key"],
      ["broken", "error", "rate limited"],
      ["ok", "hit", undefined],
    ]);
    expect(res.value).toBe("ada@acme.io");
  });

  it("falls through low-confidence answers but uses the best one if nothing beats it", async () => {
    const guess = fake("guess", hit("ada@acme.io", 30, 0));
    const none = fake("none", miss);
    const res = await runWaterfall({
      recipe: "work_email",
      output: "email",
      input,
      providers: ["guess", "none"],
      ctx: ctx(),
      registry: { guess, none },
    });
    expect(none.calls).toBe(1);
    expect(res).toMatchObject({ value: "ada@acme.io", provider: "guess", lowConfidence: true });
  });

  it("does not call anything when required inputs are missing", async () => {
    const a = fake("a", hit("x@acme.io"));
    const res = await runWaterfall({
      recipe: "work_email",
      output: "email",
      input: { first_name: "Ada", last_name: " ", domain: "acme.io" },
      providers: ["a"],
      ctx: ctx(),
      registry: { a },
    });
    expect(a.calls).toBe(0);
    expect(res.error).toBe("missing input: Last name");
  });

  it("reuses cached provider results without spending credits again", async () => {
    const store = new Map<string, ProviderResult>();
    const cache: ResultCache = { get: (k) => store.get(k), set: (k, v) => void store.set(k, v) };
    const a = fake("a", hit("ada@acme.io", 90));
    const run = () =>
      runWaterfall({ recipe: "work_email", output: "email", input, providers: ["a"], ctx: ctx(), registry: { a }, cache });
    const first = await run();
    const second = await run();
    expect(a.calls).toBe(1);
    expect(first.credits).toBe(1);
    expect(second.credits).toBe(0);
    expect(second.attempts[0]).toMatchObject({ outcome: "hit", cached: true, credits: 0 });
  });

  it("explains when no provider could run", async () => {
    const paid = fake("paid", hit("x@acme.io"), { keyEnv: "K" });
    const res = await runWaterfall({
      recipe: "work_email",
      output: "email",
      input,
      providers: ["paid"],
      ctx: ctx(),
      registry: { paid },
    });
    expect(res.error).toMatch(/add an API key/);
  });
});

describe("retries", () => {
  function flaky(id: string, failures: ProviderError[]): Provider & { calls: number } {
    const p = {
      id,
      name: id,
      description: "",
      recipes: ["work_email" as const],
      calls: 0,
      async run(): Promise<ProviderResult> {
        const err = failures[p.calls++];
        if (err) throw err;
        return hit("ada@acme.io", 90);
      },
    };
    return p;
  }

  it("retries rate limits with backoff, honouring Retry-After, and then succeeds", async () => {
    const waits: number[] = [];
    const p = flaky("p", [new ProviderError("rate limited", 429, true, 3000), new ProviderError("server error 503", 503, true)]);
    const res = await runWaterfall({
      recipe: "work_email",
      output: "email",
      input,
      providers: ["p"],
      ctx: ctx(),
      registry: { p },
      backoffMs: 100,
      sleep: async (ms) => void waits.push(ms),
    });
    expect(res.value).toBe("ada@acme.io");
    expect(p.calls).toBe(3);
    expect(waits).toEqual([3000, 200]);
  });

  it("caps a huge Retry-After so one row can't stall a run", async () => {
    const waits: number[] = [];
    const p = flaky("p", [new ProviderError("rate limited", 429, true, 3_600_000)]);
    await runWaterfall({ recipe: "work_email", output: "email", input, providers: ["p"], ctx: ctx(), registry: { p }, sleep: async (ms) => void waits.push(ms) });
    expect(waits).toEqual([15_000]);
  });

  it("does not retry a rejected key", async () => {
    const p = flaky("p", [new ProviderError("API key rejected", 401)]);
    const res = await runWaterfall({ recipe: "work_email", output: "email", input, providers: ["p"], ctx: ctx(), registry: { p }, sleep: async () => undefined });
    expect(p.calls).toBe(1);
    expect(res.attempts[0]).toMatchObject({ outcome: "error", note: "API key rejected" });
  });

  it("stops retrying once the run is stopped", async () => {
    const ac = new AbortController();
    const p = flaky("p", [new ProviderError("rate limited", 429, true), new ProviderError("rate limited", 429, true)]);
    await runWaterfall({
      recipe: "work_email",
      output: "email",
      input,
      providers: ["p"],
      ctx: { ...ctx(), signal: ac.signal },
      registry: { p },
      sleep: async () => ac.abort(),
    });
    expect(p.calls).toBe(1);
  });
});

describe("createLimiter", () => {
  it("never runs more than the limit at once for a key", async () => {
    const limit = createLimiter({ hunter: 2 });
    let running = 0;
    let peak = 0;
    const job = () =>
      limit("hunter", async () => {
        running++;
        peak = Math.max(peak, running);
        await new Promise((r) => setTimeout(r, 5));
        running--;
      });
    await Promise.all(Array.from({ length: 7 }, job));
    expect(peak).toBe(2);
  });
});
