// Scheduled re-runs: when a column is due again, and how a fresh answer is
// merged with the value already in the cell.

import type { Cell, RecipeId } from "./types.ts";

export type RefreshEvery = "hourly" | "daily" | "weekly";

const HOUR = 60 * 60 * 1000;

export const REFRESH_EVERY: { id: RefreshEvery; label: string; ms: number }[] = [
  { id: "hourly", label: "Every hour", ms: HOUR },
  { id: "daily", label: "Every day", ms: 24 * HOUR },
  { id: "weekly", label: "Every week", ms: 7 * 24 * HOUR },
];

export function refreshMs(every: RefreshEvery): number {
  return REFRESH_EVERY.find((r) => r.id === every)?.ms ?? Infinity;
}

export function nextRefreshAt(lastAt: number, every: RefreshEvery): number {
  return lastAt + refreshMs(every);
}

export function isDue(lastAt: number, every: RefreshEvery | undefined, now: number): boolean {
  return Boolean(every) && now >= nextRefreshAt(lastAt, every!);
}

/**
 * The cell to keep after a scheduled re-run. A new value records what it replaced
 * and when (that's how job changes and news show up); a failed or empty re-run
 * keeps the old value, so a flaky provider never erases good data.
 */
export function mergeRefresh(old: Cell | undefined, next: Cell, at: string): Cell {
  const oldValue = old?.value ?? null;
  if (!oldValue) {
    // Checked before and found nothing, now found something: that's news too (a first funding round).
    const checkedBefore = old?.status === "empty" && !old.meta?.error?.startsWith("missing input");
    if (checkedBefore && next.value) return { ...next, meta: { ...next.meta, previous: "", changedAt: at, checkedAt: at } };
    return next;
  }
  if (!next.value) {
    const refreshError = next.meta?.error ?? "no result";
    return { value: oldValue, status: "done", meta: { ...old?.meta, refreshError, checkedAt: at } };
  }
  if (next.value === oldValue) {
    const { previous, changedAt } = old?.meta ?? {};
    return { ...next, meta: { ...next.meta, ...(previous ? { previous, changedAt } : {}), checkedAt: at } };
  }
  return { ...next, meta: { ...next.meta, previous: oldValue, changedAt: at, checkedAt: at } };
}

// ---------------------------------------------------------------- signals

/** When a scheduled re-run's change is worth telling someone about. */
export interface SignalRule {
  when: "changed" | "increased" | "decreased";
  /** For increased/decreased: the smallest change that counts, in percent. Default 0 (any). */
  minChangePct?: number;
  /** Champion tracking: when a job change fires, add the person at their new company as a new
   * row, in table (or this table when it is left out). Job-change columns only. */
  champions?: { table?: string };
}

export const SIGNAL_WHEN: { id: SignalRule["when"]; label: string }[] = [
  { id: "changed", label: "the value changes" },
  { id: "increased", label: "the number goes up" },
  { id: "decreased", label: "the number goes down" },
];

const asNumber = (s: string): number | null => {
  const t = s.trim().replace(/,/g, "");
  return /^-?\d*\.?\d+$/.test(t) ? Number(t) : null;
};

export function signalFires(rule: SignalRule, previous: string, value: string): boolean {
  if (rule.when === "changed") return previous.trim().toLowerCase() !== value.trim().toLowerCase();
  const a = asNumber(previous);
  const b = asNumber(value);
  if (a === null || b === null) return false;
  const diff = rule.when === "increased" ? b - a : a - b;
  if (diff <= 0) return false;
  const pct = a === 0 ? Infinity : (diff / Math.abs(a)) * 100;
  return pct >= (rule.minChangePct ?? 0);
}

interface PresetBase {
  id: string;
  label: string;
  description: string;
  /** Suggested column name. */
  name: string;
  refresh: RefreshEvery;
  signal: SignalRule;
}

export type SignalPreset =
  | (PresetBase & { kind: "enrich"; recipe: RecipeId; output: string; providers: string[] })
  | (PresetBase & {
      kind: "ai";
      webSearch: boolean;
      /** A value the preset needs from you, such as the topic to watch; the prompt is rebuilt as you type it. */
      topic?: { label: string; placeholder: string };
      prompt: (company: string, domain?: string, topic?: string) => string;
    });

/** Ready-made signals: a scheduled column plus the rule that makes a change worth an alert. */
export const SIGNAL_PRESETS: SignalPreset[] = [
  {
    id: "job_change",
    kind: "enrich",
    label: "Job change",
    description: "Weekly check of each person's current company. Fires when they move. Best with a LinkedIn URL column.",
    name: "Current company",
    recipe: "person_profile",
    output: "company_name",
    providers: ["apollo", "pdl"],
    refresh: "weekly",
    signal: { when: "changed" },
  },
  {
    id: "new_title",
    kind: "enrich",
    label: "New title or promotion",
    description: "Weekly check of each person's job title. Fires when it changes.",
    name: "Current title",
    recipe: "person_profile",
    output: "title",
    providers: ["apollo", "pdl"],
    refresh: "weekly",
    signal: { when: "changed" },
  },
  {
    id: "headcount_growth",
    kind: "enrich",
    label: "Headcount growth",
    description: "Weekly employee count. Fires when a company grows by 10% or more.",
    name: "Employees",
    recipe: "company_profile",
    output: "employee_count",
    providers: ["apollo", "pdl"],
    refresh: "weekly",
    signal: { when: "increased", minChangePct: 10 },
  },
  {
    id: "new_funding",
    kind: "enrich",
    label: "New funding round",
    description: "Weekly check of the latest funding date. Fires when a new round shows up.",
    name: "Latest funding",
    recipe: "company_profile",
    output: "latest_funding_date",
    providers: ["apollo"],
    refresh: "weekly",
    signal: { when: "changed" },
  },
  {
    id: "tech_change",
    kind: "enrich",
    label: "Tech stack change",
    description: "Weekly scan of the company homepage. Fires when tools are added or removed. Free.",
    name: "Tech stack",
    recipe: "tech_stack",
    output: "technologies",
    providers: ["website"],
    refresh: "weekly",
    signal: { when: "changed" },
  },
  {
    id: "in_the_news",
    kind: "ai",
    label: "In the news",
    description: "Daily web search with Claude for news from the last week. Fires when there's a new story.",
    name: "Latest news",
    webSearch: true,
    refresh: "daily",
    signal: { when: "changed" },
    prompt: (company, domain) =>
      `Find the most important news about the company {{${company}}}${domain ? ` ({{${domain}}})` : ""} published in the last 7 days: ` +
      `funding, launches, acquisitions, leadership changes or layoffs. Reply with one line: the headline, then " — " and the source URL. ` +
      `If there is no news from the last 7 days, reply exactly: Not found`,
  },
  {
    id: "social_mentions",
    kind: "ai",
    label: "Social mentions",
    description: "Daily web search with Claude for posts about the company on LinkedIn, X, Reddit and forums. Fires on a new one.",
    name: "Social mentions",
    webSearch: true,
    refresh: "daily",
    signal: { when: "changed" },
    prompt: (company, domain) =>
      `Search LinkedIn, X (Twitter), Reddit, Hacker News and industry forums for posts or discussions from the last 7 days about the company {{${company}}}${domain ? ` ({{${domain}}})` : ""}: ` +
      `people asking about it, recommending or complaining about it, or its own team announcing something. ` +
      `Reply with one line: a short summary of the most notable post, then " — " and its URL. ` +
      `If there is nothing from the last 7 days, reply exactly: Not found`,
  },
  {
    id: "topic_intent",
    kind: "ai",
    label: "Topic intent",
    description: "Weekly web search with Claude for signs the company is working on a topic you name: job posts, blogs, talks. Fires on a new sign.",
    name: "Topic intent",
    webSearch: true,
    refresh: "weekly",
    signal: { when: "changed" },
    topic: { label: "Topic", placeholder: "data warehouse migration" },
    prompt: (company, domain, topic) =>
      `Look for signs from the last 30 days that {{${company}}}${domain ? ` ({{${domain}}})` : ""} is working on ${topic?.trim() || "[the topic]"}: ` +
      `job posts that mention it, blog posts, talks, case studies, announcements, or its leaders posting about it. ` +
      `Reply with one line: the strongest sign, then " — " and the source URL. ` +
      `If there is no such sign from the last 30 days, reply exactly: Not found`,
  },
];
