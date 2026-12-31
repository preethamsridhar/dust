import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fastest } from "../../../packages/core/test/timing.ts";
import { type AgentEvent, type AgentState, applyAgentEvent, askAgent, describeInput, emptyAgent, userSays } from "../src/lib/agent.ts";

const run = (s: AgentState, events: AgentEvent[]) => events.reduce((acc, ev) => applyAgentEvent(acc, ev), s);

describe("the agent chat", () => {
  it("shows the message, each tool as it runs and ends, and the answer", async () => {
    const events: AgentEvent[] = [
      { type: "chat", id: "chat_1" },
      { type: "tool", id: "t1", name: "list_tables", title: "List tables", status: "running", input: {} },
      { type: "tool", id: "t1", name: "list_tables", title: "List tables", status: "done" },
      { type: "text", text: "You have one table." },
      { type: "done" },
    ];
    const { value, ms } = await fastest(() => run(userSays(emptyAgent, "What tables do I have?"), events));
    expect(ms).toBeLessThan(5);
    expect(value).toEqual({
      chat: "chat_1",
      busy: false,
      waiting: false,
      changed: false,
      items: [
        { kind: "user", text: "What tables do I have?" },
        { kind: "tool", id: "t1", title: "List tables", status: "done", detail: "" },
        { kind: "text", text: "You have one table." },
      ],
    });
    expect(userSays(emptyAgent, "Hi").busy).toBe(true);
  });

  it("marks the tables changed when a tool that writes finishes, and shows failures", () => {
    const s = run(emptyAgent, [
      { type: "tool", id: "a", name: "read_rows", title: "Read rows", status: "running", input: { table: "Nope" } },
      { type: "tool", id: "a", name: "read_rows", title: "Read rows", status: "error", error: 'no table "Nope"' },
    ]);
    expect(s.changed).toBe(false);
    expect(s.items).toEqual([{ kind: "tool", id: "a", title: "Read rows", status: "error", detail: "table: Nope", error: 'no table "Nope"' }]);
    const w = run(s, [
      { type: "tool", id: "b", name: "write_rows", title: "Write rows", status: "running", input: { table: "Leads" } },
      { type: "tool", id: "b", name: "write_rows", title: "Write rows", status: "done" },
    ]);
    expect(w.changed).toBe(true);
  });

  it("waits for the user's answer to a step that needs it, and errors end the turn", () => {
    const s = run(userSays(emptyAgent, "Merge the duplicates"), [
      { type: "chat", id: "chat_2" },
      { type: "confirm", id: "c1", name: "merge_duplicates", title: "Merge duplicate rows", input: { table: "People", columns: ["Email"] } },
      { type: "done" },
    ]);
    expect(s.waiting).toBe(true);
    expect(s.items.at(-1)).toEqual({ kind: "confirm", id: "c1", title: "Merge duplicate rows", detail: "table: People · columns: Email" });
    const e = run(s, [{ type: "error", error: "Overloaded" }, { type: "done" }]);
    expect(e.items.at(-1)).toEqual({ kind: "error", text: "Overloaded" });
    expect(e.busy).toBe(false);
  });

  it("sums up a tool's input on one line", () => {
    expect(describeInput({ table: "Leads", columns: ["Email", "Website"], mode: "all", wait_seconds: 30 })).toBe("table: Leads · columns: Email, Website · mode: all · wait_seconds: 30");
    expect(describeInput({ query: "x".repeat(200) })).toBe(`query: ${"x".repeat(79)}…`);
    expect(describeInput({ rows: [{ Email: "ada@acme.example" }] })).toBe('rows: {"Email":"ada@acme.example"}');
    expect(describeInput(undefined)).toBe("");
    expect(describeInput({ table: "tbl_1", columns: ["Email"] }, { tbl_1: "Agent leads" })).toBe("table: Agent leads · columns: Email");
  });
});

describe("askAgent", () => {
  beforeEach(() => vi.stubGlobal("localStorage", { getItem: () => null }));
  afterEach(() => vi.unstubAllGlobals());

  it("streams the events as they come, even split across chunks", async () => {
    const enc = new TextEncoder();
    const chunks = ['data: {"type":"chat","id":"chat_1"}\n\ndata: {"type":"te', 'xt","text":"Hi."}\n\n: still working\n\n', 'data: {"type":"done"}\n\n'];
    // A fresh stream for every call: fastest() calls it several times and keeps the quickest.
    const fetchMock = vi.fn(async () => {
      const body = new ReadableStream({
        start(c) {
          for (const ch of chunks) c.enqueue(enc.encode(ch));
          c.close();
        },
      });
      return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
    });
    vi.stubGlobal("fetch", fetchMock);
    const { value: got, ms } = await fastest(async () => {
      const events: AgentEvent[] = [];
      await askAgent({ text: "Hi", table: "tbl_1" }, (ev) => events.push(ev), new AbortController().signal);
      return events;
    });
    expect(ms).toBeLessThan(50);
    expect(got).toEqual([{ type: "chat", id: "chat_1" }, { type: "text", text: "Hi." }, { type: "done" }]);
    expect(fetchMock).toHaveBeenCalledWith("/api/agent", expect.objectContaining({ method: "POST", body: JSON.stringify({ text: "Hi", table: "tbl_1" }) }));
  });

  it("throws what the server said when it refuses", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ error: "No Anthropic API key: add one in Settings" }), { status: 400 })));
    await expect(askAgent({ text: "Hi" }, () => undefined, new AbortController().signal)).rejects.toThrow("No Anthropic API key");
  });
});
