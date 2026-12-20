import type { Limiter } from "./waterfall.ts";

/** Caps how many calls run at once per key (provider id). FIFO. */
export function createLimiter(limits: Record<string, number>, defaultLimit = 4): Limiter {
  const active = new Map<string, number>();
  const queues = new Map<string, (() => void)[]>();

  const acquire = (key: string) =>
    new Promise<void>((resolve) => {
      const limit = limits[key] ?? defaultLimit;
      const n = active.get(key) ?? 0;
      if (n < limit) {
        active.set(key, n + 1);
        resolve();
      } else {
        const q = queues.get(key) ?? [];
        q.push(() => resolve());
        queues.set(key, q);
      }
    });

  const release = (key: string) => {
    const next = queues.get(key)?.shift();
    if (next) next(); // hand the slot straight to the next waiter
    else active.set(key, (active.get(key) ?? 1) - 1);
  };

  return async (key, fn) => {
    await acquire(key);
    try {
      return await fn();
    } finally {
      release(key);
    }
  };
}
