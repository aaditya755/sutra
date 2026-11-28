/**
 * Pure helpers for the run diagnostics screens: event categories and chips,
 * and the time-axis (Gantt) layout. No React and no path aliases, so the
 * node tests can import this file directly.
 */
import type { HistoryEvent, Step } from "../../types/sutra.types";

export type EventCategory = "workflow" | "workflow_task" | "activity" | "timer" | "signal" | "child" | "local" | "other";

export const CATEGORY_LABEL: Record<EventCategory, string> = {
  workflow: "Workflow",
  workflow_task: "Workflow task",
  activity: "Activity",
  timer: "Timer",
  signal: "Signal",
  child: "Child workflow",
  local: "Local step",
  other: "Other",
};

/** Which group an event type belongs to; decides its icon and colour. */
export function eventCategory(type: string): EventCategory {
  if (type.startsWith("WorkflowTask")) return "workflow_task";
  if (type.startsWith("ChildWorkflow")) return "child";
  if (type.startsWith("Workflow")) return "workflow";
  if (type.startsWith("Activity")) return "activity";
  if (type.startsWith("Timer")) return "timer";
  if (type.startsWith("Signal")) return "signal";
  if (type === "LocalStepRecorded") return "local";
  return "other";
}

/** Event types per category, for the type filter (sent as ?type=A,B). */
export const CATEGORY_TYPES: Record<EventCategory, string[]> = {
  workflow: [
    "WorkflowStarted",
    "WorkflowDequeued",
    "WorkflowCancelRequested",
    "WorkflowCompleted",
    "WorkflowFailed",
    "WorkflowCanceled",
    "WorkflowTerminated",
    "WorkflowTimedOut",
    "WorkflowContinuedAsNew",
  ],
  workflow_task: [
    "WorkflowTaskCompleted",
    "WorkflowTaskFailed",
    "WorkflowTaskTimedOut",
    "WorkflowTaskReleased",
    "WorkflowTaskRetryRequested",
  ],
  activity: [
    "ActivityScheduled",
    "ActivityAttemptFailed",
    "ActivityCompleted",
    "ActivityFailed",
    "ActivityTimedOut",
    "ActivityCancelRequested",
    "ActivityCanceled",
    "ActivityReleased",
  ],
  timer: ["TimerStarted", "TimerFired", "TimerCanceled"],
  signal: ["SignalReceived", "SignalConsumed"],
  child: [
    "ChildWorkflowStarted",
    "ChildWorkflowStartFailed",
    "ChildWorkflowCompleted",
    "ChildWorkflowFailed",
    "ChildWorkflowCancelRequested",
  ],
  local: ["LocalStepRecorded"],
  other: ["VersionRecorded", "TagsUpdated", "StateUpdated"],
};

export const FAILURE_TYPES = [
  "WorkflowFailed",
  "WorkflowTerminated",
  "WorkflowTimedOut",
  "WorkflowTaskFailed",
  "WorkflowTaskTimedOut",
  "ActivityAttemptFailed",
  "ActivityFailed",
  "ActivityTimedOut",
  "ChildWorkflowStartFailed",
  "ChildWorkflowFailed",
];

const SUCCESS_TYPES = new Set(["WorkflowCompleted", "ActivityCompleted", "ChildWorkflowCompleted", "TimerFired"]);

/** "failure" for failed/timed-out events, "success" for completions, else "neutral". */
export function eventOutcome(e: Pick<HistoryEvent, "type" | "details">): "failure" | "success" | "neutral" {
  if (FAILURE_TYPES.includes(e.type)) return "failure";
  if (e.type === "LocalStepRecorded" && e.details?.error) return "failure";
  if (SUCCESS_TYPES.has(e.type)) return "success";
  return "neutral";
}

/** "ActivityAttemptFailed" -> "Activity attempt failed". */
export function eventLabel(type: string): string {
  const words = type.replace(/([a-z])([A-Z])/g, "$1 $2").split(" ");
  return words.map((w, i) => (i === 0 ? w : w.toLowerCase())).join(" ");
}

export type ChipTone = "neutral" | "warning" | "destructive" | "info" | "thread";
export interface EventChip {
  label: string;
  value: string;
  tone?: ChipTone;
  /** The full value, for a tooltip (errors are cut short in the chip). */
  title?: string;
  /** A timestamp the UI may render as a live relative time. */
  at?: string;
  /** A workflow to link to. */
  workflowId?: string;
  runId?: string;
}

const str = (v: unknown): string | undefined => (typeof v === "string" && v ? v : typeof v === "number" ? String(v) : undefined);

function errorText(v: unknown): string | undefined {
  if (!v || typeof v !== "object") return undefined;
  const e = v as { type?: string; message?: string };
  if (!e.type && !e.message) return undefined;
  return e.type ? `${e.type}: ${e.message ?? ""}` : (e.message ?? "");
}

/** The short facts shown beside an event row, most useful first. */
export function eventChips(e: HistoryEvent): EventChip[] {
  const d = e.details ?? {};
  const chips: EventChip[] = [];
  const name = str(d.name);
  if (name) chips.push({ label: "name", value: name });
  if (e.seq !== undefined && e.seq !== null) chips.push({ label: "step", value: `#${e.seq}` });
  if (e.attempt !== undefined && e.attempt !== null && (e.attempt > 1 || e.type.includes("Attempt") || e.type.includes("Failed")))
    chips.push({ label: "attempt", value: String(e.attempt), tone: e.attempt > 1 ? "warning" : "neutral" });
  const err = errorText(d.error);
  if (err) chips.push({ label: "error", value: err.length > 240 ? `${err.slice(0, 237)}…` : err, title: err, tone: "destructive" });
  // "retry in" carries the next attempt's time as its tooltip; a separate
  // "next retry" chip is only added when the delay is missing.
  const next = str(d.next_attempt_at);
  if (typeof d.retry_in_ms === "number") chips.push({ label: "retry in", value: msShort(d.retry_in_ms), tone: "warning", title: next ? `Next attempt at ${next}` : undefined });
  else if (next) chips.push({ label: "next retry", value: next, at: next, tone: "warning" });
  if (e.worker) chips.push({ label: "worker", value: e.worker });
  const childId = str(d.child_workflow_id);
  if (childId) chips.push({ label: "child", value: childId, workflowId: childId, runId: str(d.child_run_id), tone: "info" });
  const wfType = str(d.workflow_type);
  if (wfType) chips.push({ label: "type", value: wfType });
  const queue = str(d.queue);
  if (queue && !childId) chips.push({ label: "queue", value: queue });
  const duration = str(d.duration);
  if (duration) chips.push({ label: "duration", value: duration, tone: "thread" });
  const status = str(d.status);
  if (status && e.type !== "WorkflowStarted") chips.push({ label: "status", value: status });
  // Close events: unfinished work dropped when the run closed.
  if (typeof d.abandoned_activities === "number" && d.abandoned_activities > 0)
    chips.push({ label: "abandoned activities", value: String(d.abandoned_activities), tone: "warning", title: "Activities still unfinished when the run closed" });
  if (typeof d.abandoned_timers === "number" && d.abandoned_timers > 0)
    chips.push({ label: "abandoned timers", value: String(d.abandoned_timers), tone: "warning", title: "Timers still pending when the run closed" });
  // WorkflowTimedOut: when the deadline was and how late the sweep closed it.
  const deadline = str(d.deadline);
  if (deadline) chips.push({ label: "deadline", value: deadline, title: `Deadline ${deadline}`, tone: e.type === "WorkflowTimedOut" ? "destructive" : "neutral" });
  if (typeof d.late_ms === "number") chips.push({ label: "closed after", value: msShort(d.late_ms) });
  const reason = str(d.reason);
  if (reason) chips.push({ label: "reason", value: reason });
  if (typeof d.commands === "number") chips.push({ label: "commands", value: String(d.commands) });
  const sig = str(d.signal_id);
  if (sig) chips.push({ label: "signal", value: `#${sig}` });
  const change = str(d.change_id);
  if (change) chips.push({ label: "version", value: `${change} = ${str(d.version) ?? "?"}` });
  const key = str(d.concurrency_key);
  if (key) chips.push({ label: "key", value: key });
  return chips;
}

function msShort(ms: number): string {
  if (ms < 1000) return `${ms}ms`;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return s % 60 ? `${m}m ${s % 60}s` : `${m}m`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
}

/**
 * Why a step that retried many times has fewer failure events than attempts.
 * Null when every attempt is kept (cap 0).
 */
export function thinnedAttemptsNote(cap: number | undefined | null): string | null {
  if (!cap || cap <= 0) return null;
  return `Failed attempts 1–${cap} and every 100th are kept in history; the current attempt is always shown above.`;
}

/** True when a step on this attempt has had failures left out of the history. */
export function attemptsThinned(attempt: number, cap: number | undefined | null): boolean {
  return !!cap && cap > 0 && attempt - 1 > cap;
}

/** Which limit a run's deadline comes from: the whole workflow's, or this run's own. */
export function deadlineKind(run: { deadline?: string; execution_deadline?: string }): "execution" | "run" | null {
  if (!run.deadline) return null;
  if (run.execution_deadline && Date.parse(run.execution_deadline) <= Date.parse(run.deadline)) return "execution";
  return "run";
}

/**
 * True when an open run's deadline is close enough to call out: already passed,
 * or less than max(15 minutes, 10% of the run's whole time budget) left.
 */
export function deadlineNear(run: { deadline?: string; created_at: string }, now: number): boolean {
  if (!run.deadline) return false;
  const end = Date.parse(run.deadline);
  const budget = Math.max(0, end - Date.parse(run.created_at));
  return end - now < Math.max(15 * 60_000, budget * 0.1);
}

// ---- time axis ----

export interface GanttRow {
  seq: number;
  name: string;
  kind: Step["kind"];
  status: Step["status"];
  attempt: number;
  /** Fractions 0..1 of the visible window; null when outside it. */
  scheduled: number;
  started: number | null;
  end: number;
  open: boolean;
  /** Failed and released attempts inside the window. */
  attemptEvents: { number: number; x: number; kind: "failed" | "released" }[];
  /** Attempt events before the window starts. */
  earlierAttempts: number;
}

export interface GanttLayout {
  start: number;
  end: number;
  rows: GanttRow[];
  ticks: { x: number; at: number; label: string }[];
  /** Fraction of "now" on the axis, for open runs. */
  now: number | null;
}

const TICK_STEPS = [
  1, 2, 5, 10, 20, 50, 100, 200, 500,
  1_000, 2_000, 5_000, 10_000, 15_000, 30_000, 60_000, 120_000, 300_000, 600_000, 900_000, 1_800_000, 3_600_000, 7_200_000,
  10_800_000, 21_600_000, 43_200_000, 86_400_000, 172_800_000, 604_800_000, 1_209_600_000, 2_592_000_000, 5_184_000_000, 7_776_000_000,
];

/** A tick step that gives at most `maxTicks` ticks over `span` ms. */
export function tickStep(span: number, maxTicks = 7): number {
  for (const s of TICK_STEPS) if (span / s <= maxTicks) return s;
  return Math.ceil(span / maxTicks / 2_592_000_000) * 2_592_000_000;
}

/** Tick label: clock time for short spans, dates for long ones. */
export function tickLabel(at: number, step: number, utc = false): string {
  const d = new Date(at);
  const opts: Intl.DateTimeFormatOptions = utc ? { timeZone: "UTC" } : {};
  if (step >= 86_400_000) return d.toLocaleDateString(undefined, { ...opts, month: "short", day: "numeric" });
  if (step >= 3_600_000) return d.toLocaleString(undefined, { ...opts, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  if (step >= 60_000) return d.toLocaleTimeString(undefined, { ...opts, hour: "2-digit", minute: "2-digit" });
  return d.toLocaleTimeString(undefined, { ...opts, hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

const ms = (v?: string | null) => (v ? Date.parse(v) : NaN);

/**
 * Lays the steps out on a shared time axis. `window` limits the axis to the
 * last N ms (for very long runs); otherwise it spans the whole run.
 */
export function buildGantt(opts: {
  steps: Step[];
  attemptEvents: HistoryEvent[];
  runStart: string;
  runEnd?: string | null;
  now: number;
  window?: number | null;
  /** About how many tick labels fit; grows with the chart's width. */
  maxTicks?: number;
}): GanttLayout {
  const runStart = ms(opts.runStart);
  const runEnd = opts.runEnd ? ms(opts.runEnd) : opts.now;
  const end = Math.max(runEnd, runStart);
  const start = opts.window ? Math.max(runStart, end - opts.window) : runStart;
  const span = Math.max(1, end - start);
  const frac = (t: number) => (t - start) / span;
  const clamp = (x: number) => Math.min(1, Math.max(0, x));

  const bySeq = new Map<number, GanttRow["attemptEvents"]>();
  const before = new Map<number, number>();
  for (const event of opts.attemptEvents) {
    if (event.seq == null || (event.type !== "ActivityAttemptFailed" && event.type !== "ActivityReleased")) continue;
    const at = ms(event.at);
    if (!Number.isFinite(at) || at > end) continue;
    if (at < start) {
      before.set(event.seq, (before.get(event.seq) ?? 0) + 1);
      continue;
    }
    const list = bySeq.get(event.seq) ?? [];
    list.push({ number: event.number, x: frac(at), kind: event.type === "ActivityReleased" ? "released" : "failed" });
    bySeq.set(event.seq, list);
  }

  const rows: GanttRow[] = [];
  for (const s of opts.steps) {
    const sched = ms(s.scheduled_at);
    const closed = s.closed_at ? ms(s.closed_at) : NaN;
    const stepEnd = Number.isFinite(closed) ? closed : end;
    if (stepEnd < start) continue; // finished before the window
    const started = s.started_at ? ms(s.started_at) : NaN;
    rows.push({
      seq: s.seq,
      name: s.name,
      kind: s.kind,
      status: s.status,
      attempt: s.attempt,
      scheduled: clamp(frac(sched)),
      started: Number.isFinite(started) ? clamp(frac(started)) : null,
      end: clamp(frac(stepEnd)),
      open: !Number.isFinite(closed),
      attemptEvents: bySeq.get(s.seq) ?? [],
      earlierAttempts: before.get(s.seq) ?? 0,
    });
  }

  const step = tickStep(span, opts.maxTicks);
  const ticks: GanttLayout["ticks"] = [];
  const showMilliseconds = step < 1_000;
  const first = showMilliseconds ? start : Math.ceil(start / step) * step;
  for (let t = first; t <= end; t += step) {
    ticks.push({ x: frac(t), at: t, label: showMilliseconds ? `${t - start} ms` : tickLabel(t, step) });
  }

  return { start, end, rows, ticks, now: opts.runEnd ? null : clamp(frac(opts.now)) };
}
