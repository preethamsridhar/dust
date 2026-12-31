import { useEffect, useRef, useState } from "react";
import { type AgentAsk, type AgentState, applyAgentEvent, askAgent, changesTables, emptyAgent, userAnswers, userSays } from "../lib/agent.ts";
import { Check, CircleAlert, Clock, Loader2, Send, Sparkles, Square, X } from "./icons.tsx";
import { Button, cx } from "./ui.tsx";

const EXAMPLES = ["What tables do I have?", "Find duplicate emails in this table", "Add a column with each company's domain"];

/**
 * Ask Dust: a chat with Claude that works through Dust's own tools. Steps that delete or merge,
 * spend money or reach outside Dust wait here for Approve or Decline.
 */
export function AgentPanel({
  tableId,
  tableNames,
  hidden,
  onClose,
  onChanged,
  onOpenTasks,
}: {
  tableId: string | null;
  tableNames: Record<string, string>;
  hidden: boolean;
  onClose: () => void;
  onChanged: () => void;
  /** Opens Scheduled tasks; only for admins, since tasks run with access to every table. */
  onOpenTasks?: () => void;
}) {
  const [state, setState] = useState<AgentState>(emptyAgent);
  const [draft, setDraft] = useState("");
  const abort = useRef<AbortController | null>(null);
  const list = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (!hidden) input.current?.focus();
  }, [hidden]);
  useEffect(() => () => abort.current?.abort(), []);
  useEffect(() => {
    const el = list.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [state.items]);

  const send = async (body: AgentAsk) => {
    const ctl = new AbortController();
    abort.current = ctl;
    let changed = false;
    try {
      await askAgent({ ...body, chat: state.chat ?? undefined, table: tableId ?? undefined }, (ev) => {
        changed ||= changesTables(ev);
        setState((s) => applyAgentEvent(s, ev, tableNames));
      }, ctl.signal);
    } catch (err) {
      const text = ctl.signal.aborted ? "Stopped." : err instanceof Error ? err.message : String(err);
      setState((s) => ({ ...s, busy: false, items: [...s.items, { kind: "error", text }] }));
    } finally {
      if (abort.current === ctl) abort.current = null;
      if (changed) onChanged();
    }
  };

  const ask = (text: string) => {
    const t = text.trim();
    if (!t || state.busy) return;
    setDraft("");
    setState((s) => userSays(s, t));
    void send({ text: t });
  };

  const answer = (a: "approve" | "deny") => {
    if (state.busy) return;
    setState((s) => userAnswers(s, a));
    void send({ confirm: a });
  };

  return (
    <aside aria-label="Ask Dust" hidden={hidden} className="my-2 mr-2 flex w-[360px] shrink-0 flex-col overflow-hidden rounded-xl border border-stone-200/80 bg-white shadow-[0_1px_3px_rgba(28,25,23,0.05)]">
      <header className="flex items-center gap-2 border-b border-stone-200 px-4 py-2.5">
        <Sparkles size={15} className="text-accent" />
        <h2 className="text-sm font-semibold">Ask Dust</h2>
        {onOpenTasks && (
          <button onClick={onOpenTasks} aria-label="Scheduled tasks" title="Scheduled tasks: Ask Dust on a schedule" className="grid h-7 w-7 place-items-center rounded-md text-stone-500 hover:bg-stone-100">
            <Clock size={14} />
          </button>
        )}
        {state.items.length > 0 && !state.busy && (
          <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setState(emptyAgent)}>
            New chat
          </Button>
        )}
        <button onClick={onClose} aria-label="Close Ask Dust" className={cx("grid h-7 w-7 place-items-center rounded-md text-stone-500 hover:bg-stone-100", (state.items.length === 0 || state.busy) && "ml-auto")}>
          <X size={15} />
        </button>
      </header>

      <div ref={list} role="log" aria-label="Chat" aria-live="polite" className="flex flex-1 flex-col gap-2.5 overflow-y-auto px-4 py-3 text-[13px] leading-relaxed">
        {state.items.length === 0 && (
          <div className="mt-6 text-stone-600">
            <p className="mb-3">Ask in plain words: Dust reads your tables, adds and runs columns, imports and finds duplicates for you. Anything that deletes, spends credits or leaves Dust waits for your yes.</p>
            <div className="flex flex-col items-start gap-1.5">
              {EXAMPLES.map((ex) => (
                <button key={ex} onClick={() => ask(ex)} className="rounded-md border border-stone-200 px-2 py-1 text-left text-xs text-stone-700 hover:bg-stone-50">
                  {ex}
                </button>
              ))}
            </div>
          </div>
        )}
        {state.items.map((it, i) => {
          switch (it.kind) {
            case "user":
              return (
                <p key={i} className="self-end rounded-lg bg-stone-100 px-3 py-1.5 whitespace-pre-wrap text-stone-900">
                  {it.text}
                </p>
              );
            case "text":
              return (
                <p key={i} className="whitespace-pre-wrap text-stone-800">
                  {it.text}
                </p>
              );
            case "tool":
              return (
                <div key={i} className="flex items-start gap-1.5 text-xs text-stone-500" title={it.error ?? it.detail}>
                  {it.status === "running" ? <Loader2 size={13} className="mt-0.5 shrink-0 animate-spin" /> : it.status === "done" ? <Check size={13} className="mt-0.5 shrink-0 text-emerald-600" /> : <CircleAlert size={13} className="mt-0.5 shrink-0 text-red-600" />}
                  <span className="min-w-0">
                    <span className="font-medium text-stone-700">{it.title}</span>
                    {it.detail && <span className="block truncate">{it.detail}</span>}
                    {it.error && <span className="block text-red-700">{it.error}</span>}
                  </span>
                </div>
              );
            case "confirm":
              return (
                <div key={i} role="group" aria-label={`Approve: ${it.title}`} className="rounded-lg border border-amber-200 bg-amber-50/60 p-3">
                  <p className="text-xs font-medium text-amber-900">Dust wants to: {it.title}</p>
                  {it.detail && <p className="mt-1 text-xs break-words text-stone-700">{it.detail}</p>}
                  {it.answer ? (
                    <p className="mt-2 text-xs text-stone-500">{it.answer === "approve" ? "Approved." : "Declined."}</p>
                  ) : (
                    <div className="mt-2 flex gap-1.5">
                      <Button size="sm" variant="primary" disabled={state.busy} onClick={() => answer("approve")}>
                        Approve
                      </Button>
                      <Button size="sm" disabled={state.busy} onClick={() => answer("deny")}>
                        Decline
                      </Button>
                    </div>
                  )}
                </div>
              );
            case "error":
              return (
                <p key={i} role="alert" className="text-xs text-red-700">
                  {it.text}
                </p>
              );
          }
        })}
        {state.busy && !state.items.some((it) => it.kind === "tool" && it.status === "running") && (
          <div className="flex items-center gap-1.5 text-xs text-stone-500">
            <Loader2 size={13} className="animate-spin" /> Thinking…
          </div>
        )}
      </div>

      <form
        className="border-t border-stone-200 p-3"
        onSubmit={(e) => {
          e.preventDefault();
          ask(draft);
        }}
      >
        <div className="flex items-end gap-1.5 rounded-lg border border-stone-300 bg-white px-2 py-1.5 focus-within:border-stone-500">
          <textarea
            ref={input}
            aria-label="Message"
            rows={2}
            value={draft}
            placeholder={state.waiting ? "Or say what to do instead…" : "Ask Dust to do something…"}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                ask(draft);
              }
            }}
            className="max-h-40 min-h-[2.5rem] flex-1 resize-none bg-transparent text-[13px] outline-none placeholder:text-stone-400"
          />
          {state.busy ? (
            <button type="button" aria-label="Stop" title="Stop" onClick={() => abort.current?.abort()} className="grid h-7 w-7 place-items-center rounded-md bg-stone-200 text-stone-700 hover:bg-stone-300">
              <Square size={12} />
            </button>
          ) : (
            <button type="submit" aria-label="Send message" title="Send (Enter)" disabled={!draft.trim()} className="grid h-7 w-7 place-items-center rounded-md bg-stone-900 text-white hover:bg-stone-700 disabled:opacity-40">
              <Send size={13} />
            </button>
          )}
        </div>
      </form>
    </aside>
  );
}
