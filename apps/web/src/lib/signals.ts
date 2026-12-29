// Display helpers for the signals feed.

const clip = (s: string, n = 60) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

export function describeChange(previous: string, value: string): string {
  return previous ? `${clip(previous)} → ${clip(value)}` : `now ${clip(value)}`;
}

export function timeAgo(at: string, now = Date.now()): string {
  const s = Math.max(0, (now - Date.parse(at)) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86_400) return `${Math.floor(s / 3600)} h ago`;
  const d = Math.floor(s / 86_400);
  return d === 1 ? "yesterday" : `${d} days ago`;
}

const WEEK = 7 * 24 * 60 * 60 * 1000;

/** Signals from the last 7 days. */
export function recentCount(items: { at: string }[], now = Date.now()): number {
  let n = 0;
  for (const i of items) if (now - Date.parse(i.at) < WEEK) n++;
  return n;
}
