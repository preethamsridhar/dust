import { useCallback, useEffect, useState } from "react";
import { api } from "../lib/api.ts";
import { timeAgo } from "../lib/signals.ts";
import { DAYS, draftOf, EVERY_OPTIONS, runLine, taskBody, untilNext, type AgentTask, type TaskDraft, type TaskList, type TaskRun } from "../lib/tasks.ts";
import { Clock, Loader2, Pencil, Play, Plus, Trash2 } from "./icons.tsx";
import { Badge, Button, cx, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

type Step = { type: string; name?: string; title?: string; status?: string; error?: string; text?: string };

/** One run's steps: the tools it ran or was refused, and what the agent said. */
function RunLog({ run }: { run: TaskRun }) {
  let steps: Step[] = [];
  try {
    steps = JSON.parse(run.log ?? "[]") as Step[];
  } catch {
    /* an unreadable log shows no steps */
  }
  return (
    <ol className="mt-2 space-y-1 border-l border-stone-200 pl-3 text-xs" aria-label="Run steps">
      {steps.map((s, i) =>
        s.type === "tool" ? (
          <li key={i} className="flex flex-wrap items-center gap-1.5">
            <Badge tone={s.status === "done" ? "green" : s.status === "refused" ? "amber" : "red"}>{s.status === "refused" ? "not allowed" : s.status}</Badge>
            <span className="text-stone-700">{s.title}</span>
            {s.error && <span className="text-stone-500">{s.error}</span>}
          </li>
        ) : (
          <li key={i} className={cx(s.type === "error" ? "text-red-700" : "text-stone-700")}>
            {s.type === "error" ? s.error : s.text}
          </li>
        ),
      )}
    </ol>
  );
}

function TaskForm({ task, tools, timeZone, onSaved, onCancel }: { task: AgentTask | null; tools: TaskList["approvalTools"]; timeZone: string; onSaved: () => void; onCancel: () => void }) {
  const [d, setD] = useState<TaskDraft>(() => draftOf(task));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<TaskDraft>) => setD((x) => ({ ...x, ...patch }));
  const save = async () => {
    const body = taskBody(d);
    if ("error" in body) return setError(body.error);
    setBusy(true);
    setError("");
    try {
      await (task ? api.updateAgentTask(task.id, body) : api.createAgentTask(body));
      onSaved();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };
  return (
    <div role="group" aria-label={task ? "Edit task" : "New task"} className="rounded-lg border border-stone-200 p-3">
      <ErrorText>{error}</ErrorText>
      <Field label="Task name">
        <input className={inputClass} value={d.name} placeholder="Morning triage" onChange={(e) => set({ name: e.target.value })} />
      </Field>
      <Field label="What should Ask Dust do?" hint="Written as you would ask in the chat. It ends each run with a short report.">
        <textarea
          className={cx(inputClass, "min-h-[84px] py-2")}
          value={d.instruction}
          placeholder="Look at the new rows in Inbound, add a one-line summary of each company, and tell me which look like a fit."
          onChange={(e) => set({ instruction: e.target.value })}
        />
      </Field>
      <div className="grid grid-cols-3 gap-3">
        <Field label="Repeat">
          <Select value={d.every} onChange={(v) => set({ every: v as TaskDraft["every"] })} aria-label="Repeat" options={EVERY_OPTIONS} />
        </Field>
        {d.every === "week" && (
          <Field label="On">
            <Select value={String(d.day)} onChange={(v) => set({ day: Number(v) })} aria-label="Day" options={DAYS.map((name, i) => ({ value: String(i), label: name }))} />
          </Field>
        )}
        <Field label={d.every === "hour" ? "Minutes past" : "At"} hint={`Server time (${timeZone}).`}>
          <input type="time" aria-label="Time" className={inputClass} value={d.at} onChange={(e) => set({ at: e.target.value })} />
        </Field>
      </div>
      <fieldset className="mb-3">
        <legend className="mb-1 text-xs font-medium text-stone-700">May do without asking</legend>
        <p className="mb-2 text-xs text-stone-500">No one is there to approve a step. Anything not ticked is refused, and the run reports what it would have done.</p>
        <div className="grid grid-cols-2 gap-x-3 gap-y-1">
          {tools.map((t) => (
            <label key={t.name} className="flex items-center gap-2 text-xs text-stone-700">
              <input
                type="checkbox"
                checked={d.allowed.includes(t.name)}
                onChange={(e) => set({ allowed: e.target.checked ? [...d.allowed, t.name] : d.allowed.filter((x) => x !== t.name) })}
              />
              {t.title}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="flex justify-end gap-2">
        <Button onClick={onCancel}>Cancel</Button>
        <Button variant="primary" onClick={() => void save()} disabled={busy}>
          {busy && <Loader2 size={13} className="animate-spin" />}
          {task ? "Save task" : "Create task"}
        </Button>
      </div>
    </div>
  );
}

/** Scheduled tasks: instructions Ask Dust carries out on a schedule, with no one watching. */
export function TasksDialog({ onClose, onRan }: { onClose: () => void; onRan: () => void }) {
  const [list, setList] = useState<TaskList | null>(null);
  const [editing, setEditing] = useState<AgentTask | "new" | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      const l = await api.agentTasks();
      setList(l);
      return l;
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return null;
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  // While a run is going, look again every 2 seconds; when it ends, the tables may have changed.
  const running = list?.tasks.some((t) => t.running) ?? false;
  useEffect(() => {
    if (!running) return;
    const id = setInterval(() => {
      void load().then((l) => {
        if (l && !l.tasks.some((t) => t.running)) onRan();
      });
    }, 2000);
    return () => clearInterval(id);
  }, [running, load, onRan]);

  const act = async (fn: () => Promise<unknown>) => {
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
    await load();
  };
  const toggle = (t: AgentTask) => {
    const body = taskBody({ ...draftOf(t), enabled: !t.enabled });
    if ("error" in body) return setError(body.error);
    void act(() => api.updateAgentTask(t.id, body));
  };

  return (
    <Dialog wide title="Scheduled tasks" onClose={onClose} footer={<Button onClick={onClose}>Close</Button>}>
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        Ask Dust can work on its own: say what to do and when, and it runs on that schedule with the same tools as the chat. Steps that would wait for your
        yes are refused unless you allow them.
      </p>
      {!list ? (
        <p className="text-sm text-stone-400">Loading…</p>
      ) : (
        <div className="space-y-2">
          {list.tasks.length === 0 && editing === null && <p className="text-sm text-stone-500">No tasks yet.</p>}
          {list.tasks.map((t) =>
            editing !== "new" && editing?.id === t.id ? (
              <TaskForm key={t.id} task={t} tools={list.approvalTools} timeZone={list.timeZone} onCancel={() => setEditing(null)} onSaved={() => void load().then(() => setEditing(null))} />
            ) : (
              <div key={t.id} role="group" aria-label={`Task: ${t.name}`} className="rounded-lg border border-stone-200 p-3">
                <div className="flex items-center gap-2">
                  <Clock size={14} className="text-stone-500" />
                  <span className="text-sm font-medium">{t.name}</span>
                  <span className="text-xs text-stone-500">
                    {t.every} · {t.enabled ? `next ${untilNext(t.nextRunAt)}` : "paused"}
                  </span>
                  <div className="ml-auto flex items-center gap-1">
                    <Button size="sm" variant="ghost" disabled={t.running} onClick={() => void act(() => api.runAgentTask(t.id))}>
                      {t.running ? <Loader2 size={13} className="animate-spin" /> : <Play size={13} />} {t.running ? "Running" : "Run now"}
                    </Button>
                    <Button size="sm" variant="ghost" onClick={() => toggle(t)}>
                      {t.enabled ? "Pause" : "Resume"}
                    </Button>
                    <button aria-label={`Edit ${t.name}`} onClick={() => setEditing(t)} className="grid h-7 w-7 place-items-center rounded-md text-stone-500 hover:bg-stone-100">
                      <Pencil size={13} />
                    </button>
                    <button aria-label={`Delete ${t.name}`} onClick={() => void act(() => api.deleteAgentTask(t.id))} className="grid h-7 w-7 place-items-center rounded-md text-stone-500 hover:bg-stone-100">
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>
                <p className="mt-1 line-clamp-2 text-xs text-stone-600">{t.instruction}</p>
                {t.lastRun && (
                  <div className="mt-2 text-xs">
                    <button className="flex w-full items-start gap-2 text-left" aria-expanded={open === t.id} onClick={() => setOpen(open === t.id ? null : t.id)}>
                      <Badge tone={t.lastRun.status === "done" ? "green" : "red"}>{t.lastRun.status === "done" ? "Last run" : "Last run failed"}</Badge>
                      <span className="text-stone-400">{timeAgo(new Date(t.lastRun.finishedAt).toISOString())}</span>
                      <span className="flex-1 text-stone-700">{runLine(t.lastRun)}</span>
                    </button>
                    {open === t.id && <RunLog run={t.lastRun} />}
                  </div>
                )}
              </div>
            ),
          )}
          {editing === "new" ? (
            <TaskForm task={null} tools={list.approvalTools} timeZone={list.timeZone} onCancel={() => setEditing(null)} onSaved={() => void load().then(() => setEditing(null))} />
          ) : (
            <Button onClick={() => setEditing("new")}>
              <Plus size={13} /> New task
            </Button>
          )}
        </div>
      )}
    </Dialog>
  );
}
