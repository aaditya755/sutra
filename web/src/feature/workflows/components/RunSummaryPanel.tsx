import { Link } from "react-router-dom";
import { AlarmClock, ArrowRight, Cpu, GitBranch, Hourglass, Info, Layers, Mail, PauseCircle, Timer, Zap, type LucideIcon } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Stat } from "@/components/ui/Stat";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { Countdown } from "@/components/Countdown";
import { RelativeTime } from "@/components/RelativeTime";
import { useNow } from "@/hooks/useNow";
import { durationBetween, formatAttempts, formatBytes, formatDateTime, formatDuration, formatNumber, toMs } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Blocker, PendingActivity, Run, RunSummary } from "@/types/sutra.types";
import { isOpen, workflowLink } from "../status";
import { deadlineKind, deadlineNear } from "../diagnostics";

/** Compact local date-time: "Nov 26, 11:02:14" (adds the year when it isn't this year). */
export function shortDateTime(value?: string | null): string {
  const ms = toMs(value);
  if (ms === null) return "—";
  const d = new Date(ms);
  const sameYear = d.getFullYear() === new Date().getFullYear();
  return d.toLocaleString(undefined, {
    year: sameYear ? undefined : "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

const ACTION_ROWS: [keyof RunSummary["actions"], string][] = [
  ["workflow", "Workflow start"],
  ["activity_attempts", "Activity attempts"],
  ["timers", "Timers"],
  ["signals", "Signals"],
  ["child_workflows", "Child workflows"],
  ["local_steps", "Local steps"],
];

/**
 * The run's key facts in one strip: when it started and ended, how long it
 * took, where it runs, how big its history is and how many actions it used.
 */
export function RunSummaryStrip({ run, summary, side }: { run: Run; summary?: RunSummary; /** Sits beside the Waiting-on panel on wide screens. */ side?: boolean }) {
  const now = useNow(5_000);
  const parentId = summary?.parent_workflow_id;
  return (
    <Card
      className={cn(
        "grid grid-cols-2 gap-x-6 gap-y-4 p-4 sm:grid-cols-3 sm:p-5 lg:grid-cols-5",
        side ? "@[85rem]:grid-cols-3" : "@[110rem]:grid-cols-9",
      )}
      aria-label="Run summary"
    >
      <Stat label="Start" value={shortDateTime(run.created_at)} title={formatDateTime(run.created_at)} />
      <Stat
        label="End"
        value={run.closed_at ? shortDateTime(run.closed_at) : isOpen(run.status) ? "Still running" : "—"}
        title={formatDateTime(run.closed_at)}
        valueClassName={run.closed_at ? undefined : "text-info"}
      />
      <Stat label="Duration" value={formatDuration(durationBetween(run.created_at, run.closed_at, now))} />
      <Stat label="Run ID" value={run.run_id} mono copy={run.run_id} title={run.run_id} />
      <Stat label="Workflow type" value={run.workflow_type} title={run.workflow_type} />
      <Stat
        label="Queue"
        mono
        value={
          <Link className="text-primary hover:underline" to={`/console/queues?queue=${encodeURIComponent(run.queue)}`}>
            {run.queue}
          </Link>
        }
      />
      <Stat
        label="Parent workflow"
        mono={!!parentId}
        title={parentId}
        value={
          parentId ? (
            <Link className="text-primary hover:underline" to={workflowLink(parentId, run.parent_run_id)}>
              {parentId}
            </Link>
          ) : (
            <span className="text-muted-foreground">None</span>
          )
        }
      />
      <Stat
        label="History size"
        value={summary ? `${formatNumber(summary.event_count)} events · ${formatBytes(summary.history_bytes)}` : <span className="text-muted-foreground">…</span>}
        title="Events in this run, and the bytes the run, its steps, signals and events take in Postgres."
      />
      {run.deadline && (
        <Stat
          label={`Deadline · ${deadlineKind(run) === "execution" ? "execution timeout" : "run timeout"}`}
          title={formatDateTime(run.deadline)}
          valueClassName={isOpen(run.status) && deadlineNear(run, now) ? "text-destructive" : undefined}
          value={
            isOpen(run.status) ? (
              <Countdown to={run.deadline} prefix="times out in " due="passed - closing as Timed out" />
            ) : (
              shortDateTime(run.deadline)
            )
          }
        />
      )}
      {run.execution_deadline && run.execution_deadline !== run.deadline && (
        <Stat label="Execution deadline" value={shortDateTime(run.execution_deadline)} title={`${formatDateTime(run.execution_deadline)} - the whole workflow, across continue-as-new`} />
      )}
      {run.run_timeout && <Stat label="Run timeout" value={run.run_timeout} mono title="Each run (including continue-as-new runs) gets this long" />}
      {run.scheduled_for && <Stat label="Scheduled for" value={shortDateTime(run.scheduled_for)} title={`Schedule fire time ${formatDateTime(run.scheduled_for)}`} />}
      {run.backfill_id && (
        <Stat
          label="Backfill"
          mono
          title={run.backfill_id}
          value={
            run.schedule_id ? (
              <Link className="text-primary hover:underline" to={`/console/schedules/${encodeURIComponent(run.schedule_id)}?backfill=${encodeURIComponent(run.backfill_id)}`}>
                {run.backfill_id.slice(0, 8)}
              </Link>
            ) : (
              run.backfill_id.slice(0, 8)
            )
          }
        />
      )}
      <div className="min-w-0">
        <p className="text-xs font-medium text-muted-foreground">Actions</p>
        {summary ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                className="mt-0.5 inline-flex items-center gap-1 rounded text-xs font-medium tabular-nums underline decoration-dotted underline-offset-4 focus-ring"
                aria-label={`About ${summary.actions.total} actions: show the breakdown`}
              >
                ≈ {formatNumber(summary.actions.total)}
                <Info className="h-3 w-3 text-muted-foreground" />
              </button>
            </TooltipTrigger>
            <TooltipContent side="bottom" className="w-60 p-3">
              <p className="mb-2 font-medium">Estimated actions (Temporal-comparable)</p>
              <dl className="space-y-1">
                {ACTION_ROWS.map(([k, label]) => (
                  <div key={k} className="flex justify-between gap-3">
                    <dt className="opacity-80">{label}</dt>
                    <dd className="tabular-nums">{formatNumber(summary.actions[k])}</dd>
                  </div>
                ))}
                <div className="flex justify-between gap-3 border-t border-background/20 pt-1 font-medium">
                  <dt>Total</dt>
                  <dd className="tabular-nums">{formatNumber(summary.actions.total)}</dd>
                </div>
              </dl>
            </TooltipContent>
          </Tooltip>
        ) : (
          <Skeleton className="mt-1 h-4 w-12" />
        )}
      </div>
    </Card>
  );
}

const BLOCKER_ICON: Record<string, LucideIcon> = {
  activity: Zap,
  timer: Timer,
  child: GitBranch,
  workflow_task: Cpu,
  concurrency: Layers,
  idle: Mail,
};

/** What the countdown means for this blocker. */
function untilLabel(b: Blocker): string {
  if (b.kind === "activity") {
    if (b.state === "RETRY_WAIT") return "Next retry";
    if (b.state === "STARTED" || b.state === "CANCEL_REQUESTED") return "Lease expires";
    return "Ready";
  }
  if (b.kind === "timer") return "Fires";
  if (b.kind === "workflow_task") return "Next try";
  return "Until";
}

const STATE_VARIANT: Record<string, "warning" | "info" | "slate" | "destructive" | "thread"> = {
  RETRY_WAIT: "warning",
  STARTED: "info",
  RUNNING: "info",
  SCHEDULED: "slate",
  READY: "slate",
  WAITING: "thread",
  CANCEL_REQUESTED: "destructive",
  IDLE: "slate",
};

export function stateLabel(state?: string): string {
  if (!state) return "";
  if (state === "RETRY_WAIT") return "Waiting to retry";
  return state.charAt(0) + state.slice(1).toLowerCase().replace(/_/g, " ");
}

const SHOWN = 3;

/**
 * "Waiting on": the things an open run is blocked by right now, each with
 * its plain-English sentence and a live countdown to what happens next.
 */
export function WaitingOnPanel({
  summary,
  stepLink,
  pendingLink,
}: {
  summary: RunSummary;
  stepLink: (seq: number) => string;
  pendingLink: string;
}) {
  const now = useNow(5_000);
  const blockers = summary.blockers ?? [];
  const run = summary.run;
  const showDeadline = isOpen(run.status) && deadlineNear(run, now);
  if (!isOpen(run.status) || (blockers.length === 0 && !showDeadline)) return null;
  const pendingBySeq = new Map<number, PendingActivity>((summary.pending_activities ?? []).map((p) => [p.seq, p]));
  const shown = blockers.slice(0, SHOWN);
  return (
    <section
      aria-labelledby="waiting-on-heading"
      className="overflow-hidden rounded-xl border border-thread/40 bg-card shadow-card"
    >
      <div className="flex flex-wrap items-center gap-2 border-b border-l-4 border-b-border border-l-thread bg-thread/[0.06] px-4 py-2.5 sm:px-5">
        <Hourglass className="h-4 w-4 text-thread-strong dark:text-thread" aria-hidden />
        <h2 id="waiting-on-heading" className="font-display text-[15px] font-semibold">
          Waiting on
        </h2>
        <span className="text-xs text-muted-foreground">Why this run is still open, and what happens next</span>
      </div>
      <ul className="divide-y">
        {showDeadline && run.deadline && (
          <li className="flex flex-col gap-3 bg-destructive/[0.05] px-4 py-3.5 sm:flex-row sm:items-center sm:px-5">
            <div className="flex min-w-0 flex-1 gap-3">
              <span className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-destructive/12 text-destructive">
                <AlarmClock className="h-4 w-4" />
              </span>
              <div className="min-w-0">
                <p className="text-sm font-semibold">
                  {Date.parse(run.deadline) <= now ? "Deadline passed" : "Deadline is close"}
                  <span className="ml-2 font-normal text-muted-foreground">
                    {deadlineKind(run) === "execution" ? "execution timeout (whole workflow)" : `run timeout${run.run_timeout ? ` of ${run.run_timeout}` : ""}`}
                  </span>
                </p>
                <p className="mt-1 max-w-[90ch] text-sm leading-6 text-foreground/90">
                  If the run is still open at {formatDateTime(run.deadline)}, Sutra closes it as <strong>Timed out</strong>. Running activities are abandoned.
                </p>
              </div>
            </div>
            <div className="pl-12 text-left sm:pl-0 sm:text-right">
              <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">Times out</p>
              <Countdown to={run.deadline} className="font-display text-xl font-semibold text-destructive" due="now" />
            </div>
          </li>
        )}
        {shown.map((b, i) => {
          const Icon = BLOCKER_ICON[b.kind] ?? Hourglass;
          const p = b.kind === "activity" && b.seq !== undefined ? pendingBySeq.get(b.seq) : undefined;
          return (
            <li key={`${b.kind}-${b.seq ?? i}`} className="flex flex-col gap-3 px-4 py-3.5 sm:flex-row sm:items-center sm:px-5">
              <div className="flex min-w-0 flex-1 gap-3">
                <span className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-thread/15 text-thread-strong dark:text-thread">
                  <Icon className="h-4 w-4" />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    {b.name && <span className="min-w-0 max-w-full truncate font-mono text-sm font-semibold">{b.name}</span>}
                    {b.seq !== undefined && <span className="font-mono text-[11px] text-muted-foreground">#{b.seq}</span>}
                    {b.state && <Badge variant={STATE_VARIANT[b.state] ?? "neutral"}>{stateLabel(b.state)}</Badge>}
                    {p && (
                      <Badge variant={p.attempt > 1 ? "warning" : "neutral"} className="font-mono" title="Attempt / maximum attempts">
                        attempt {formatAttempts(p.attempt, p.max_attempts)}
                      </Badge>
                    )}
                    {p?.queue_paused && (
                      <Badge variant="destructive">
                        <PauseCircle /> queue paused
                      </Badge>
                    )}
                  </div>
                  <p className="mt-1 max-w-[90ch] text-sm leading-6 text-foreground/90">{b.detail}</p>
                  {p?.current_retry_interval_ms ? (
                    <p className="text-xs text-muted-foreground">
                      Retry interval now {formatDuration(p.current_retry_interval_ms)}
                      {p.last_attempt_failed_at && (
                        <>
                          {" "}· last attempt failed <RelativeTime value={p.last_attempt_failed_at} />
                        </>
                      )}
                    </p>
                  ) : b.since ? (
                    <p className="text-xs text-muted-foreground">
                      Since <RelativeTime value={b.since} />
                    </p>
                  ) : null}
                </div>
              </div>
              <div className="flex items-center gap-4 pl-12 sm:pl-0">
                {b.until && (
                  <div className="text-left sm:text-right">
                    <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">{untilLabel(b)}</p>
                    <Countdown to={b.until} className="font-display text-xl font-semibold" />
                    {run.deadline && Date.parse(b.until) > Date.parse(run.deadline) && (
                      <p className="text-[11px] text-destructive">after the deadline - the run times out first</p>
                    )}
                  </div>
                )}
                {b.seq !== undefined && (
                  <Link
                    to={stepLink(b.seq)}
                    className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-primary hover:bg-accent"
                  >
                    View step <ArrowRight className="h-3.5 w-3.5" />
                  </Link>
                )}
              </div>
            </li>
          );
        })}
      </ul>
      {blockers.length > SHOWN && (
        <Link to={pendingLink} className={cn("block border-t px-5 py-2 text-xs font-medium text-primary hover:bg-accent")}>
          And {blockers.length - SHOWN} more - see all pending activities
        </Link>
      )}
    </section>
  );
}
