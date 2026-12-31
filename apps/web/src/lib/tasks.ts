// Scheduled agent tasks: Ask Dust carrying out an instruction on a schedule, with no one watching.

export type TaskEvery = "hour" | "day" | "weekday" | "week";

export interface TaskSchedule {
  every: TaskEvery;
  /** "09:00"; for every hour, only the minutes count. */
  at: string;
  /** Every week: 0 Sunday to 6 Saturday. */
  day?: number;
}

export interface TaskRun {
  id?: number;
  status: "done" | "error";
  /** The agent's last words, or why the run failed. */
  summary: string;
  startedAt: number;
  finishedAt: number;
  /** The steps, as JSON: tools run or refused, and what the agent said. */
  log?: string;
}

export interface AgentTask {
  id: string;
  name: string;
  instruction: string;
  schedule: TaskSchedule;
  /** The schedule in words: "Every weekday at 09:00". */
  every: string;
  /** Steps that would wait for a yes that the task may take on its own. */
  allowed: string[];
  enabled: boolean;
  /** Unix ms; 0 when paused. */
  nextRunAt: number;
  running: boolean;
  lastRun: TaskRun | null;
}

/** GET /api/agent-tasks */
export interface TaskList {
  tasks: AgentTask[];
  /** The steps a task can be allowed to take without a yes. */
  approvalTools: { name: string; title: string }[];
  /** The server's time zone, which schedules use. */
  timeZone: string;
}

/** The form, as typed. */
export interface TaskDraft {
  name: string;
  instruction: string;
  every: TaskEvery;
  at: string;
  day: number;
  allowed: string[];
  enabled: boolean;
}

export interface TaskBody {
  name: string;
  instruction: string;
  schedule: TaskSchedule;
  allowed: string[];
  enabled: boolean;
}

export const EVERY_OPTIONS: { value: TaskEvery; label: string }[] = [
  { value: "hour", label: "Every hour" },
  { value: "day", label: "Every day" },
  { value: "weekday", label: "Every weekday" },
  { value: "week", label: "Every week" },
];

export const DAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

export function draftOf(t: AgentTask | null): TaskDraft {
  if (!t) return { name: "", instruction: "", every: "weekday", at: "09:00", day: 1, allowed: [], enabled: true };
  return { name: t.name, instruction: t.instruction, every: t.schedule.every, at: t.schedule.at, day: t.schedule.day ?? 1, allowed: t.allowed, enabled: t.enabled };
}

/** The request to send, or what to fix first. */
export function taskBody(d: TaskDraft): TaskBody | { error: string } {
  const name = d.name.trim();
  const instruction = d.instruction.trim();
  if (!name) return { error: "Name the task." };
  if (!instruction) return { error: "Say what the task should do." };
  if (!/^\d{1,2}:\d{2}$/.test(d.at)) return { error: "Pick a time." };
  const at = d.every === "hour" ? `00:${d.at.slice(-2)}` : d.at;
  const schedule: TaskSchedule = d.every === "week" ? { every: d.every, at, day: d.day } : { every: d.every, at };
  return { name, instruction, schedule, allowed: d.allowed, enabled: d.enabled };
}

/** When the next run is: "in 30 min", "in 3 h", "in 2 days", "due now", or "paused". */
export function untilNext(nextRunAt: number, now = Date.now()): string {
  if (!nextRunAt) return "paused";
  const s = (nextRunAt - now) / 1000;
  if (s <= 0) return "due now";
  if (s < 3600) return `in ${Math.max(1, Math.round(s / 60))} min`;
  if (s < 48 * 3600) return `in ${Math.floor(s / 3600)} h`;
  return `in ${Math.floor(s / 86400)} days`;
}

/** A run in one line: its report and how long it took, or why it failed. */
export function runLine(r: Pick<TaskRun, "status" | "summary" | "startedAt" | "finishedAt">): string {
  if (r.status === "error") return `Failed: ${r.summary}`;
  const took = Math.max(0, Math.round((r.finishedAt - r.startedAt) / 1000));
  const took_ = took < 120 ? `${took} s` : `${Math.round(took / 60)} min`;
  return `${r.summary || "Finished without a report."} (took ${took_})`;
}
