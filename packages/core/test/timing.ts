// Latency helpers for tests. Vitest runs test files in parallel, so the first timed call in a
// file can also pay for JIT compilation and a busy CPU. Budgets have to hold every run, or
// they stop meaning anything.

/**
 * Speed of our own code: one untimed warm-up, then the fastest of `runs` timed calls.
 * Use it for pure work (parsing, scanning, building requests against a fake API).
 */
export async function fastest<T>(fn: () => T | Promise<T>, runs = 3): Promise<{ value: T; ms: number }> {
  let value = await fn();
  let ms = Infinity;
  for (let i = 0; i < runs; i++) {
    const t = performance.now();
    value = await fn();
    ms = Math.min(ms, performance.now() - t);
  }
  return { value, ms };
}

/**
 * Budget for one cold call against a fake API, when the test can only make the call once.
 * A cold first call under parallel workers takes up to ~120 ms; a real wait (a poll delay,
 * a retry back-off, a network request) takes far longer, so this still catches those.
 */
export const COLD_CALL_MS = 250;
