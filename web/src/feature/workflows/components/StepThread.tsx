import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { Check, ChevronDown, Cpu, GitBranch, Mail, Timer, X, Zap, type LucideIcon } from "lucide-react";
import { useStep } from "../hooks";
import { ErrorCard } from "@/components/ErrorCard";
import { Input } from "@/components/ui/input";
import { DataPagination } from "@/components/ui/DataPagination";
import { Segmented } from "@/components/ui/segmented";
import { useClientPagination } from "@/hooks/useClientPagination";
import { Stat } from "@/components/ui/Stat";
import { RelativeTime } from "@/components/RelativeTime";
import { ErrorBlock, JsonView } from "@/components/JsonView";
import { useNow } from "@/hooks/useNow";
import { durationBetween, formatDateTime, formatDuration, hasValue } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { HistoryPendingActivity, Run, Step, StepKind, StepStatus } from "@/types/sutra.types";
import { STATUS_LABEL, isOpen, workflowLink } from "../status";
import { StepStatusBadge } from "./RunStatusBadge";
import { StepEvents } from "./EventHistory";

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
export function StepThread({ steps, run, childRuns, pendingActivities, focusSeq }: { pendingActivities?: Record<number, HistoryPendingActivity>; steps: Step[]; run: Run; childRuns?: Run[]; /** Open this step, page to it and scroll it into view. */ focusSeq?: number }) {
  const now = useNow(5_000);
  const [open, setOpen] = useState<Set<number>>(() => new Set(focusSeq !== undefined ? [focusSeq] : []));
  const focusRef = useRef<HTMLLIElement | null>(null);
  const focused = useRef(false);
  const [filter, setFilter] = useState<"all" | "pending" | "errors">("all");
  const [search, setSearch] = useState("");
  const pending = (s: Step) => isOpen(run.status) && !closed(s);
  const pendingCount = steps.filter(pending).length;
  const errorCount = steps.filter(s => s.error || s.status === "FAILED").length;
  const filtered = useMemo(() => {
    const term = search.trim().toLowerCase();
    return steps.filter(s => (filter !== "pending" || (isOpen(run.status) && !closed(s))) &&
      (filter !== "errors" || s.error || s.status === "FAILED") &&
      (!term || [s.name, s.kind, s.error?.type, s.error?.message, "#" + s.seq].some(v => v?.toLowerCase().includes(term))));
  }, [steps, filter, search, run.status]);
  const paging = useClientPagination(filtered);
  const focusIndex = focusSeq === undefined ? -1 : filtered.findIndex((s) => s.seq === focusSeq);
  const { pageSize, setPage } = paging;
  // Jump once to the page holding the linked step, then scroll to it.
  useEffect(() => {
    if (focused.current || focusIndex < 0) return;
    setPage(Math.floor(focusIndex / pageSize));
    const t = setTimeout(() => {
      focusRef.current?.scrollIntoView({ block: "center", behavior: "smooth" });
      focused.current = true;
    }, 50);
    return () => clearTimeout(t);
  }, [focusIndex, pageSize, setPage]);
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
    <section className="space-y-4" aria-label="Execution history">
      <div className="space-y-3 border-b pb-4">
        <div className="flex flex-wrap items-baseline justify-between gap-1">
          <h2 className="font-display text-xl font-semibold">Execution history</h2>
          <span className="text-xs text-muted-foreground">{steps.length} {steps.length === 1 ? "step" : "steps"}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Segmented label="Filter execution history" value={filter}
            options={[{value:"all",label:"All steps"}, {value:"pending",label:`Pending (${pendingCount})`}, {value:"errors",label:`With errors (${errorCount})`}]}
            onChange={value => { setFilter(value); paging.resetPage(); }} />
          <Input aria-label="Search execution history" placeholder="Search name, step # or error" className="h-8 min-w-40 flex-1"
            value={search} onChange={e => { setSearch(e.target.value); paging.resetPage(); }} />
        </div>
      </div>
      {filtered.length === 0 && <p role="status" className="rounded-lg border border-dashed p-5 text-sm text-muted-foreground">No steps match this view.</p>}
      <ol className="relative">
      {paging.pageItems.map((step) => {
        const Kind = KIND[step.kind as StepKind] ?? KIND.activity;
        const expanded = open.has(step.seq);
        const took = step.started_at || step.closed_at ? durationBetween(step.started_at ?? step.scheduled_at, step.closed_at, now) : null;
        const solid = closed(step);
        return (
          <li key={step.seq} ref={step.seq === focusSeq ? focusRef : undefined} className="relative flex scroll-mt-24 gap-3 pb-3 sm:gap-4">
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
                  <StepDetail run={run} pending={pendingActivities?.[step.seq]} step={step} childRun={step.child_run_id ? childById.get(step.child_run_id) : undefined} />
                </div>
              )}
            </div>
          </li>
        );
      })}
      {/* The end knot: how the run finished, or that it is still going. */}
      {filter === "all" && !search.trim() && paging.page * paging.pageSize + paging.pageItems.length >= steps.length && <li className="relative flex items-center gap-3 sm:gap-4">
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
      </li>}
    </ol>
    {filtered.length > 25 && <DataPagination {...paging} rowsOnPage={paging.pageItems.length}
      onPageChange={paging.setPage} onPageSizeChange={paging.setPageSize} />}
    </section>
  );
}

function StepDetail({ step: summary, run, childRun, pending }: { pending?: HistoryPendingActivity; step: Step; run: Run; childRun?: Run }) {
  const detail = useStep(run.workflow_id, run.run_id, summary.seq, isOpen(run.status));
  if (detail.isError) return <ErrorCard title="Step details couldn’t be loaded" error={detail.error} onRetry={() => detail.refetch()} />;
  if (!detail.data) return <p role="status" className="text-sm text-muted-foreground">Loading step details…</p>;
  const step = detail.data;
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        {pending && <>
          <Stat label="Assigned worker" value={pending.worker || "Awaiting pickup"} full />
          <Stat label="Eligible from" value={formatDateTime(pending.ready_at)} full />
          {pending.schedule_deadline && <Stat label="Overall deadline" value={formatDateTime(pending.schedule_deadline)} full />}
          {pending.attempt_deadline && <Stat label="Attempt deadline" value={formatDateTime(pending.attempt_deadline)} full />}
          {pending.lease_expires_at && <Stat label="Lease expires" value={formatDateTime(pending.lease_expires_at)} full />}
        </>}
        <Stat label="Scheduled" full value={formatDateTime(step.scheduled_at)} />
        <Stat label="Started" full value={formatDateTime(step.started_at)} />
        <Stat label="Closed" full value={formatDateTime(step.closed_at)} />
        {step.kind === "timer" && <Stat label="Fires at" full value={formatDateTime(step.fire_at)} />}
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
      {step.activity_options && (
        <section className="rounded-lg bg-muted/50 p-3">
          <h3 className="mb-3 text-sm font-semibold">Activity settings</h3>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
            <Stat label="Queue" value={step.activity_options.queue} full />
            <Stat label="Attempt" value={String(step.attempt)} />
            {step.activity_options.start_to_close && <Stat label="Attempt timeout" value={step.activity_options.start_to_close} />}
            {step.activity_options.schedule_to_close && <Stat label="Total time limit" value={step.activity_options.schedule_to_close} />}
            {step.activity_options.heartbeat_timeout && <Stat label="Heartbeat timeout" value={step.activity_options.heartbeat_timeout} />}
          </div>
          {step.activity_options.retry_policy && <details className="mt-3 text-xs"><summary className="cursor-pointer">Retry policy</summary><JsonView value={step.activity_options.retry_policy} /></details>}
        </section>
      )}
      {step.error && <ErrorBlock error={step.error} title={step.status === "FAILED" ? "Error" : "Last error"} />}
      <div className="grid gap-4 lg:grid-cols-2">
        <JsonView label="Input" value={step.input} empty="No input" />
        <JsonView label="Output" value={step.output} empty={step.closed_at ? "No output" : "Not finished yet"} />
      </div>
      {hasValue(step.heartbeat) && <JsonView label="Heartbeat details" value={step.heartbeat} />}
      <StepEvents run={run} seq={step.seq} stepLink={() => ""} limit={20} showStepLink={false} />
    </div>
  );
}
