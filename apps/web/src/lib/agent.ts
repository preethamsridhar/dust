// The in-app agent: a chat with Claude that works through Dust's own tools. A turn is one POST to
// /api/agent, answered as a stream of events; the chat lives on the server, by id.
import { ApiError, authHeaders } from "./api.ts";
import { createSseParser } from "./sse.ts";

export type AgentEvent =
  | { type: "chat"; id: string }
  | { type: "text"; text: string }
  | { type: "tool"; id: string; name: string; title: string; status: "running" | "done" | "error"; input?: unknown; error?: string }
  | { type: "confirm"; id: string; name: string; title: string; input: unknown }
  | { type: "error"; error: string }
  | { type: "done" };

export type AgentItem =
  | { kind: "user"; text: string }
  | { kind: "text"; text: string }
  | { kind: "tool"; id: string; title: string; status: "running" | "done" | "error"; detail: string; error?: string }
  | { kind: "confirm"; id: string; title: string; detail: string; answer?: "approve" | "deny" }
  | { kind: "error"; text: string };

export interface AgentState {
  chat: string | null;
  items: AgentItem[];
  /** A turn is streaming. */
  busy: boolean;
  /** A step waits for the user's approve or deny. */
  waiting: boolean;
  /** A tool that changes tables finished: the app should reload them. */
  changed: boolean;
}

export const emptyAgent: AgentState = { chat: null, items: [], busy: false, waiting: false, changed: false };

/** The tools that only read: running them changes nothing to reload. */
const READS = new Set(["list_tables", "describe_table", "read_rows", "get_cell", "list_enrichments", "run_status", "find_duplicates", "suggest_formula", "list_campaigns", "list_saved_columns", "list_proposals"]);

/** Whether an event is a tool that changes tables finishing. */
export const changesTables = (ev: AgentEvent) => ev.type === "tool" && ev.status === "done" && !READS.has(ev.name);

/** The user's message, shown at once while the turn starts. */
export function userSays(s: AgentState, text: string): AgentState {
  return { ...s, busy: true, waiting: false, changed: false, items: [...s.items, { kind: "user", text }] };
}

/** The user's answer to the step that waits. */
export function userAnswers(s: AgentState, answer: "approve" | "deny"): AgentState {
  const at = s.items.findLastIndex((it) => it.kind === "confirm");
  const items = s.items.map((it, i) => (i === at && it.kind === "confirm" ? { ...it, answer } : it));
  return { ...s, busy: true, waiting: false, changed: false, items };
}

/** The next state after an event; tableNames shows tables called by id under their names. */
export function applyAgentEvent(s: AgentState, ev: AgentEvent, tableNames: Record<string, string> = {}): AgentState {
  switch (ev.type) {
    case "chat":
      return { ...s, chat: ev.id };
    case "text":
      return { ...s, items: [...s.items, { kind: "text", text: ev.text }] };
    case "tool": {
      if (ev.status === "running") return { ...s, items: [...s.items, { kind: "tool", id: ev.id, title: ev.title, status: "running", detail: describeInput(ev.input, tableNames) }] };
      const i = s.items.findLastIndex((it) => it.kind === "tool" && it.id === ev.id);
      if (i < 0) return s;
      const items = [...s.items];
      const it = items[i] as Extract<AgentItem, { kind: "tool" }>;
      items[i] = ev.status === "error" ? { ...it, status: "error", error: ev.error ?? "failed" } : { ...it, status: "done" };
      return { ...s, items, changed: s.changed || changesTables(ev) };
    }
    case "confirm":
      return { ...s, waiting: true, items: [...s.items, { kind: "confirm", id: ev.id, title: ev.title, detail: describeInput(ev.input, tableNames) }] };
    case "error":
      return { ...s, items: [...s.items, { kind: "error", text: ev.error }] };
    case "done":
      return { ...s, busy: false };
  }
}

/** A tool's input on one line: "table: Leads · columns: Email, Website". */
export function describeInput(input: unknown, tableNames: Record<string, string> = {}): string {
  if (!input || typeof input !== "object") return "";
  const short = (v: string) => (v.length > 80 ? `${v.slice(0, 79)}…` : v);
  return Object.entries(input as Record<string, unknown>)
    .map(([k, v]) => {
      if (k === "table" && typeof v === "string" && tableNames[v]) return `${k}: ${tableNames[v]}`;
      const text = Array.isArray(v) && v.every((x) => typeof x !== "object") ? v.join(", ") : typeof v === "object" ? JSON.stringify(Array.isArray(v) && v.length === 1 ? v[0] : v) : String(v);
      return `${k}: ${short(text)}`;
    })
    .join(" · ");
}

export interface AgentAsk {
  chat?: string;
  text?: string;
  confirm?: "approve" | "deny";
  /** The table the user is looking at, so "this table" means something. */
  table?: string;
}

/** Sends one turn and calls onEvent for each event until the turn ends (or signal aborts it). */
export async function askAgent(body: AgentAsk, onEvent: (ev: AgentEvent) => void, signal: AbortSignal): Promise<void> {
  const res = await fetch("/api/agent", {
    method: "POST",
    headers: { ...authHeaders(), "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok || !res.body) {
    const text = await res.text();
    let msg = `HTTP ${res.status}`;
    try {
      msg = (JSON.parse(text) as { error?: string }).error ?? msg;
    } catch {
      /* not JSON */
    }
    throw new ApiError(res.status, msg);
  }
  const parse = createSseParser();
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  for (;;) {
    const { value, done } = await reader.read();
    if (done) return;
    for (const m of parse(value)) onEvent(JSON.parse(m.data) as AgentEvent);
  }
}
