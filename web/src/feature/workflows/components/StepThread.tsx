import { useState } from "react";
import { Link } from "react-router-dom";
import { Check, ChevronDown, Cpu, GitBranch, Mail, Timer, X, Zap, type LucideIcon } from "lucide-react";
import { Stat } from "@/components/ui/Stat";
import { RelativeTime } from "@/components/RelativeTime";
import { ErrorBlock, JsonView } from "@/components/JsonView";
import { useNow } from "@/hooks/useNow";
import { durationBetween, formatDateTime, formatDuration, hasValue } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Run, Step, StepKind, StepStatus } from "@/types/sutra.types";
import { STATUS_LABEL, isOpen, workflowLink } from "../status";
import { StepStatusBadge } from "./RunStatusBadge";

export const KIND: Record<StepKind, { icon: LucideIcon; label: string }> = {
  activity: { icon: Zap, label: "Activity" },
  timer: { icon: Timer, label: "Timer" },
  local: { icon: Cpu, label: "Local step" },
  signal: { icon: Mail, label: "Signal wait" },
  child: { icon: GitBranch, label: "Child workflow" },
};

/** Bead colours by step status. */
const BEAD: Record<StepStatus, string> = {
  SCHEDULED: "border-slate/50 bg-card text-slate border-dashed",
  STARTED: "border-info bg-info/12 text-info",
  COMPLETED: "border-success/70 bg-success/12 text-success",
  FAILED: "border-destructive bg-destructive/12 text-destructive",
  CANCELED: "border-warning bg-warning/12 text-warning",
};

const closed = (s: Step) => s.status === "COMPLETED" || s.status === "FAILED" || s.status === "CANCELED";

/**
 * The run's journal as a thread: one bead per step, top to bottom. The gold
 * thread joins finished steps; it turns dashed where the run is still waiting.
 * Click a step to see its input, output, heartbeat and error.
 */
export function StepThread({ steps, run, childRuns }: { steps: Step[]; run: Run; childRuns?: Run[] }) {
  const now = useNow(5_000);
  const [open, setOpen] = useState<Set<number>>(new Set());
  const toggle = (seq: number) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(seq)) next.delete(seq);
      else next.add(seq);
      return next;
    });
  const childById = new Map((childRuns ?? []).map((r) => [r.run_id, r]));
  const runOpen = isOpen(run.status);

  return (
    <ol className="relative">
      {steps.map((step) => {
        const Kind = KIND[step.kind as StepKind] ?? KIND.activity;
        const expanded = open.has(step.seq);
        const took = step.started_at ? durationBetween(step.started_at, step.closed_at, now) : null;
        const solid = closed(step);
        return (
          <li key={step.seq} className="relative flex gap-3 pb-3 sm:gap-4">
            {/* The thread to the next bead. */}
            <span
              aria-hidden
              className={cn(
                "absolute left-[17px] top-9 bottom-0 w-[2px] sm:left-[19px]",
                solid ? "bg-gradient-to-b from-thread to-thread/50" : "border-l-2 border-dashed border-border bg-transparent",
              )}
            />
            <span
              className={cn(
                "relative z-10 flex h-9 w-9 shrink-0 items-center justify-center rounded-full border-2 shadow-card sm:h-10 sm:w-10",
                BEAD[step.status] ?? BEAD.SCHEDULED,
              )}
              title={`${Kind.label} · ${step.status.toLowerCase()}`}
            >
              {step.status === "STARTED" && <span className="absolute inset-0 animate-ping rounded-full bg-info/20 motion-reduce:animate-none" aria-hidden />}
              <Kind.icon className="h-4 w-4" />
            </span>
            <div className={cn("min-w-0 flex-1 rounded-xl border bg-card shadow-card transition-colors", expanded ? "border-thread/50" : "hover:border-primary/25")}>
              <button
                type="button"
                onClick={() => toggle(step.seq)}
                aria-expanded={expanded}
                className="flex w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2.5 text-left sm:px-4"
              >
                <span className="font-mono text-[11px] tabular-nums text-muted-foreground">#{step.seq}</span>
                <span className="min-w-0 max-w-full truncate font-mono text-[13px] font-medium">{step.name || Kind.label}</span>
                <span className="hidden text-xs text-muted-foreground sm:inline">{Kind.label}</span>
                <StepStatusBadge status={step.status} />
                {step.attempt > 1 && (
                  <span className="rounded-full bg-warning/15 px-1.5 py-0.5 text-[11px] font-medium text-warning">attempt {step.attempt}</span>
                )}
                {step.cancel_requested && step.status !== "CANCELED" && <span className="text-[11px] text-warning">cancel requested</span>}
                <span className="ml-auto flex items-center gap-3 text-xs text-muted-foreground">
                  <span className="tabular-nums">
                    {took === null ? (step.kind === "timer" && step.fire_at ? <>fires <RelativeTime value={step.fire_at} /></> : "waiting") : formatDuration(took)}
                    {!step.closed_at && step.started_at && took !== null ? " so far" : ""}
                  </span>
                  <span className="hidden sm:inline">
                    <RelativeTime value={step.started_at ?? step.scheduled_at} />
                  </span>
                  <ChevronDown className={cn("h-4 w-4 transition-transform", expanded && "rotate-180")} />
                </span>
                {step.error && !expanded && (
                  <span className="basis-full truncate font-mono text-xs text-destructive" title={`${step.error.type}: ${step.error.message}`}>
                    {step.error.type ? `${step.error.type}: ` : ""}
                    {step.error.message}
                  </span>
                )}
              </button>
              {expanded && (
                <div className="border-t px-3 py-4 sm:px-4 animate-in fade-in duration-150">
                  <StepDetail step={step} childRun={step.child_run_id ? childById.get(step.child_run_id) : undefined} />
                </div>
              )}
            </div>
          </li>
        );
      })}
      {/* The end knot: how the run finished, or that it is still going. */}
      <li className="relative flex items-center gap-3 sm:gap-4">
        <span
          className={cn(
            "relative z-10 flex h-9 w-9 shrink-0 items-center justify-center rounded-full sm:h-10 sm:w-10",
            runOpen
              ? "border-2 border-dashed border-border bg-card text-muted-foreground"
              : run.status === "COMPLETED"
                ? "bg-thread text-thread-foreground shadow-[0_0_0_4px_color-mix(in_oklch,var(--thread)_25%,transparent)]"
                : "bg-destructive/15 text-destructive",
          )}
          aria-hidden
        >
          {runOpen ? <span className="h-2 w-2 animate-pulse rounded-full bg-thread" /> : run.status === "COMPLETED" ? <Check className="h-4 w-4" /> : <X className="h-4 w-4" />}
        </span>
        <p className="text-sm text-muted-foreground">
          {runOpen ? (
            run.blocked ? "Blocked - waiting for fixed code." : "Still running - new steps appear here as they happen."
          ) : (
            <>
              <span className="font-medium text-foreground">{STATUS_LABEL[run.status] ?? run.status}</span> <RelativeTime value={run.closed_at} />
            </>
          )}
        </p>
      </li>
    </ol>
  );
}

function StepDetail({ step, childRun }: { step: Step; childRun?: Run }) {
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Stat label="Scheduled" value={formatDateTime(step.scheduled_at)} />
        <Stat label="Started" value={formatDateTime(step.started_at)} />
        <Stat label="Closed" value={formatDateTime(step.closed_at)} />
        {step.kind === "timer" && <Stat label="Fires at" value={formatDateTime(step.fire_at)} />}
        {step.last_heartbeat_at && <Stat label="Last heartbeat" value={<RelativeTime value={step.last_heartbeat_at} />} />}
        {step.signal_id ? <Stat label="Signal ID" value={String(step.signal_id)} mono /> : null}
        {step.child_run_id && (
          <Stat
            label="Child run"
            mono
            value={
              childRun ? (
                <Link className="text-primary hover:underline" to={workflowLink(childRun.workflow_id, childRun.run_id)}>
                  {childRun.workflow_id}
                </Link>
              ) : (
                step.child_run_id
              )
            }
            copy={step.child_run_id}
          />
        )}
        {step.seen_task ? <Stat label="Seen by task" value={`#${step.seen_task}`} /> : null}
      </div>
      {step.error && <ErrorBlock error={step.error} title={step.status === "FAILED" ? "Error" : "Last error"} />}
      <div className="grid gap-4 lg:grid-cols-2">
        <JsonView label="Input" value={step.input} empty="No input" />
        <JsonView label="Output" value={step.output} empty={step.closed_at ? "No output" : "Not finished yet"} />
      </div>
      {hasValue(step.heartbeat) && <JsonView label="Heartbeat details" value={step.heartbeat} />}
    </div>
  );
}
