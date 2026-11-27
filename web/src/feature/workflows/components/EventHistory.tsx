import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import {
  ArrowDownWideNarrow,
  ArrowUpNarrowWide,
  Braces,
  ChevronDown,
  Cpu,
  GitBranch,
  Hourglass,
  ListTree,
  Mail,
  Rows3,
  Tag,
  Timer,
  TimerOff,
  Workflow,
  Zap,
  type LucideIcon,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { DataPagination } from "@/components/ui/DataPagination";
import { Segmented } from "@/components/ui/segmented";
import { SelectField } from "@/components/ui/select";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { Countdown } from "@/components/Countdown";
import { ErrorCard } from "@/components/ErrorCard";
import { JsonView } from "@/components/JsonView";
import { RelativeTime } from "@/components/RelativeTime";
import { useNow } from "@/hooks/useNow";
import { durationBetween, formatAttempts, formatDateTime, formatDuration, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { HistoryEvent, PendingActivity, Run, Step, StepKind } from "@/types/sutra.types";
import { useEvents } from "../hooks";
import { CATEGORY_LABEL, CATEGORY_TYPES, FAILURE_TYPES, attemptsThinned, thinnedAttemptsNote, eventCategory, eventChips, eventLabel, eventOutcome, type EventCategory, type EventChip } from "../diagnostics";
import { STATUS_LABEL, isOpen, workflowLink } from "../status";
import { StepStatusBadge } from "./RunStatusBadge";
import { shortDateTime, stateLabel } from "./RunSummaryPanel";

const CATEGORY_ICON: Record<EventCategory, LucideIcon> = {
  workflow: Workflow,
  workflow_task: Cpu,
  activity: Zap,
  timer: Timer,
  signal: Mail,
  child: GitBranch,
  local: Cpu,
  other: Tag,
};

/** Icon colours per category; text stays in the normal ink. */
const CATEGORY_TINT: Record<EventCategory, string> = {
  workflow: "bg-primary/10 text-primary",
  workflow_task: "bg-slate/15 text-slate",
  activity: "bg-info/12 text-info",
  timer: "bg-thread/18 text-thread-strong dark:text-thread",
  signal: "bg-violet/12 text-violet",
  child: "bg-verified/15 text-verified",
  local: "bg-slate/15 text-slate",
  other: "bg-muted text-muted-foreground",
};

const STEP_ICON: Record<StepKind, LucideIcon> = { activity: Zap, timer: Timer, local: Cpu, signal: Mail, child: GitBranch };
const STEP_CATEGORY: Record<StepKind, EventCategory> = { activity: "activity", timer: "timer", local: "local", signal: "signal", child: "child" };

type Mode = "all" | "compact" | "json";
type Filter = "all" | "failures" | EventCategory;

const FILTER_OPTIONS: { value: Filter; label: string }[] = [
  { value: "all", label: "All event types" },
  { value: "failures", label: "Failures only" },
  ...(Object.keys(CATEGORY_LABEL) as EventCategory[]).map((c) => ({ value: c as Filter, label: `${CATEGORY_LABEL[c]} events` })),
];

function typesFor(f: Filter): string[] | undefined {
  if (f === "all") return undefined;
  if (f === "failures") return FAILURE_TYPES;
  return CATEGORY_TYPES[f];
}

/**
 * The run's event history, like Temporal's: every recorded event in order,
 * a compact one-row-per-step view, or the raw JSON. Pages come from the
 * server with a cursor, so very long histories stay fast.
 */
export function EventHistory({
  run,
  steps,
  pending,
  stepLink,
  pendingLink,
}: {
  run: Run;
  steps: Step[];
  pending: PendingActivity[];
  stepLink: (seq: number) => string;
  pendingLink: string;
}) {
  const live = isOpen(run.status);
  const [mode, setMode] = useState<Mode>("all");
  const [order, setOrder] = useState<"asc" | "desc">("asc");
  const [filter, setFilter] = useState<Filter>("all");
  const [pageSize, setPageSize] = useState(50);
  const [page, setPage] = useState(0);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [open, setOpen] = useState<Set<number>>(new Set());

  const reset = () => {
    setPage(0);
    setCursors([""]);
  };
  const types = typesFor(filter);
  const query = useEvents(
    run.workflow_id,
    run.run_id,
    { cursor: cursors[page] || undefined, limit: pageSize, order, types },
    live,
    mode !== "compact",
  );
  const data = query.data;
  const events = data?.events ?? [];
  const next = data?.next;
  const attemptCap = data?.attempt_event_cap;

  const goTo = (p: number) => {
    if (p > page && next) {
      setCursors((prev) => {
        const copy = prev.slice(0, page + 1);
        copy[page + 1] = next;
        return copy;
      });
    }
    setPage(p);
    setOpen(new Set());
  };

  const toggle = (id: number) =>
    setOpen((prev) => {
      const n = new Set(prev);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  return (
    <section className="space-y-3" aria-label="Event history">
      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          label="Event history view"
          value={mode}
          onChange={setMode}
          options={[
            { value: "all", label: "All", icon: Rows3 },
            { value: "compact", label: "Compact", icon: ListTree },
            { value: "json", label: "JSON", icon: Braces },
          ]}
        />
        {mode !== "compact" && (
          <>
            <Segmented
              label="Order"
              iconOnly
              value={order}
              onChange={(o) => {
                setOrder(o);
                reset();
              }}
              options={[
                { value: "asc", label: "Oldest first", icon: ArrowUpNarrowWide },
                { value: "desc", label: "Newest first", icon: ArrowDownWideNarrow },
              ]}
            />
            <SelectField
              label="Event type filter"
              value={filter}
              onChange={(f) => {
                setFilter(f);
                reset();
              }}
              options={FILTER_OPTIONS}
              className="h-8 w-44"
            />
          </>
        )}
        <span className="ml-auto text-xs text-muted-foreground">
          {data ? `${formatNumber(data.total)} events` : null}
          {live ? " · live" : null}
        </span>
      </div>

      {mode === "compact" ? (
        <CompactView run={run} steps={steps} pending={pending} stepLink={stepLink} />
      ) : query.isError ? (
        <ErrorCard title="Events couldn't be loaded" error={query.error} onRetry={() => query.refetch()} />
      ) : !data ? (
        <TableSkeleton rows={6} />
      ) : (
        <>
          {mode === "json" ? (
            <JsonView value={events} label={`Events on this page (${events.length})`} maxHeight="max-h-[70vh]" />
          ) : (
            <Card className="overflow-hidden">
              <div className="hidden grid-cols-[2.5rem_9.5rem_minmax(10rem,13rem)_minmax(0,1fr)_1rem] gap-3 border-b bg-muted/40 px-4 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground md:grid">
                <span>#</span>
                <span>Time</span>
                <span>Event</span>
                <span>Details</span>
                <span />
              </div>
              <ol className="divide-y">
                {page === 0 && filter === "all" && pending.map((p) => <PendingRow key={`p${p.seq}`} p={p} link={pendingLink} cap={attemptCap} />)}
                {events.length === 0 && (
                  <li className="px-4 py-8 text-center text-sm text-muted-foreground">No events match this filter.</li>
                )}
                {events.map((e) => (
                  <EventRow key={e.id} e={e} runStart={run.created_at} expanded={open.has(e.id)} onToggle={() => toggle(e.id)} stepLink={stepLink} />
                ))}
              </ol>
            </Card>
          )}
          <DataPagination
            page={page}
            pageSize={pageSize}
            rowsOnPage={events.length}
            totalCount={filter === "all" ? data.total : undefined}
            hasNext={!!next}
            isFetching={query.isFetching && query.isPlaceholderData}
            sizes={[25, 50, 100, 250]}
            onPageChange={goTo}
            onPageSizeChange={(n) => {
              setPageSize(n);
              reset();
            }}
          />
        </>
      )}
    </section>
  );
}

/** Event types that get their own icon instead of the category's. */
const TYPE_ICON: Record<string, LucideIcon> = { WorkflowTimedOut: TimerOff };

function CategoryIcon({ category, failed, type }: { category: EventCategory; failed?: boolean; type?: string }) {
  const Icon = (type && TYPE_ICON[type]) || CATEGORY_ICON[category];
  return (
    <span
      className={cn("flex h-6 w-6 shrink-0 items-center justify-center rounded-md", failed ? "bg-destructive/12 text-destructive" : CATEGORY_TINT[category])}
      title={CATEGORY_LABEL[category]}
    >
      <Icon className="h-3.5 w-3.5" />
    </span>
  );
}

function sinceStart(at: string, runStart: string): string {
  const d = durationBetween(runStart, at);
  return d === null ? "" : `+${formatDuration(d)}`;
}

function EventRow({
  e,
  runStart,
  expanded,
  onToggle,
  stepLink,
  showStepLink = true,
}: {
  e: HistoryEvent;
  runStart: string;
  expanded: boolean;
  onToggle: () => void;
  stepLink: (seq: number) => string;
  showStepLink?: boolean;
}) {
  const category = eventCategory(e.type);
  const outcome = eventOutcome(e);
  const chips = eventChips(e);
  const child = chips.find((c) => c.workflowId);
  return (
    <li className={cn(expanded && "bg-muted/30")}>
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={expanded}
        className="grid w-full grid-cols-[minmax(0,1fr)_1rem] items-start gap-x-3 gap-y-1.5 px-4 py-2.5 text-left hover:bg-accent/50 md:grid-cols-[2.5rem_9.5rem_minmax(10rem,13rem)_minmax(0,1fr)_1rem] @[85rem]:grid-cols-[3rem_11rem_15rem_minmax(0,1fr)_1rem] md:items-center"
      >
        {/* Narrow screens: number, time and type share the first line. */}
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 md:contents">
          <span className="font-mono text-xs tabular-nums text-muted-foreground">{e.number}</span>
          <span className="min-w-0 text-xs tabular-nums" title={formatDateTime(e.at)}>
            {shortDateTime(e.at)}
            <span className="ml-1.5 text-muted-foreground md:block md:ml-0 md:text-[11px]">{sinceStart(e.at, runStart)}</span>
          </span>
          <span className="flex min-w-0 basis-full items-center gap-2 md:basis-auto">
            <CategoryIcon category={category} failed={outcome === "failure"} type={e.type} />
            <span className={cn("min-w-0 truncate text-[13px] font-medium", outcome === "failure" && "text-destructive")} title={e.type}>
              {eventLabel(e.type)}
            </span>
          </span>
          <span className="flex min-w-0 basis-full flex-wrap gap-1 md:basis-auto">
            {chips.map((c, i) => (
              <Chip key={i} c={c} />
            ))}
          </span>
        </span>
        <ChevronDown className={cn("h-4 w-4 self-center text-muted-foreground transition-transform", expanded && "rotate-180")} aria-hidden />
      </button>
      {expanded && (
        <div className="space-y-2 px-4 pb-4">
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            {showStepLink && e.seq !== undefined && e.seq !== null && (
              <Link to={stepLink(e.seq)} className="text-xs font-medium text-primary hover:underline">
                Open step #{e.seq} in the timeline
              </Link>
            )}
            {child?.workflowId && (
              <Link to={workflowLink(child.workflowId, child.runId)} className="text-xs font-medium text-primary hover:underline">
                Open child workflow {child.workflowId}
              </Link>
            )}
          </div>
          <JsonView value={e} maxHeight="max-h-80" />
        </div>
      )}
    </li>
  );
}

const CHIP_TONE: Record<NonNullable<EventChip["tone"]>, string> = {
  neutral: "bg-muted text-foreground/80",
  warning: "bg-warning/12 text-warning dark:bg-warning/20",
  destructive: "bg-destructive/10 text-destructive dark:bg-destructive/20",
  info: "bg-info/10 text-info dark:bg-info/20",
  thread: "bg-thread/15 text-thread-strong dark:text-thread",
};

function Chip({ c }: { c: EventChip }) {
  const value = c.at ? (
    <Countdown to={c.at} due={shortDateTime(c.at)} />
  ) : (
    c.value
  );
  return (
    <span
      className={cn("inline-flex max-w-full items-baseline gap-1 rounded px-1.5 py-0.5 text-[11px] leading-4", CHIP_TONE[c.tone ?? "neutral"])}
      title={c.title ?? (c.at ? formatDateTime(c.at) : c.value)}
    >
      <span className="shrink-0 opacity-70">{c.label}</span>
      <span className="min-w-0 truncate font-mono">{value}</span>
    </span>
  );
}

/** Temporal's "Pending Activity" row, pinned to the top of the list. */
function PendingRow({ p, link, cap }: { p: PendingActivity; link: string; cap?: number }) {
  const note = attemptsThinned(p.attempt, cap) ? thinnedAttemptsNote(cap) : null;
  const retrying = p.state === "RETRY_WAIT";
  return (
    <li className="border-l-4 border-l-thread bg-thread/[0.06]">
      <Link to={link} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5 hover:bg-thread/10">
        <span className="flex h-6 w-6 items-center justify-center rounded-md bg-thread/20 text-thread-strong dark:text-thread">
          <Hourglass className="h-3.5 w-3.5" />
        </span>
        <span className="text-[11px] font-semibold uppercase tracking-wide text-thread-strong dark:text-thread">Pending activity</span>
        <span className="min-w-0 truncate font-mono text-[13px] font-medium">{p.name}</span>
        <span className="font-mono text-[11px] text-muted-foreground">#{p.seq}</span>
        <Badge variant={retrying ? "warning" : p.state === "STARTED" ? "info" : "slate"}>{stateLabel(p.state)}</Badge>
        <span className="text-xs">
          <span className="font-medium uppercase tracking-wide text-muted-foreground">Attempt </span>
          <span className="font-mono font-semibold">{formatAttempts(p.attempt, p.max_attempts)}</span>
        </span>
        {retrying && (
          <span className="text-xs">
            <span className="font-medium uppercase tracking-wide text-muted-foreground">Next retry </span>
            <Countdown to={p.next_attempt_at ?? p.ready_at} className="font-mono font-semibold text-warning" />
          </span>
        )}
        {p.last_failure && (
          <span className="min-w-0 basis-full truncate font-mono text-xs text-destructive md:basis-auto" title={`${p.last_failure.type}: ${p.last_failure.message}`}>
            {p.last_failure.type ? `${p.last_failure.type}: ` : ""}
            {p.last_failure.message}
          </span>
        )}
        {note && <span className="basis-full text-[11px] text-muted-foreground">{note}</span>}
      </Link>
    </li>
  );
}

/** One row per step: what it was, how it ended, how many attempts, how long. */
function CompactView({ run, steps, pending, stepLink }: { run: Run; steps: Step[]; pending: PendingActivity[]; stepLink: (seq: number) => string }) {
  const now = useNow(5_000);
  const pendingBySeq = useMemo(() => new Map(pending.map((p) => [p.seq, p])), [pending]);
  const runOpen = isOpen(run.status);
  const [open, setOpen] = useState<number | null>(null);
  return (
    <Card className="overflow-hidden">
      <div className="hidden grid-cols-[minmax(0,1fr)_8rem_7rem_6.5rem_7rem_1rem] gap-3 border-b bg-muted/40 px-4 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground md:grid">
        <span>Step</span>
        <span>Outcome</span>
        <span>Attempts</span>
        <span>Duration</span>
        <span>Started</span>
        <span />
      </div>
      <ol className="divide-y">
        <li className="flex items-center gap-2 px-4 py-2.5 text-sm">
          <CategoryIcon category="workflow" />
          <span className="font-medium">Workflow started</span>
          <span className="text-xs text-muted-foreground">
            {run.workflow_type} · {shortDateTime(run.created_at)}
          </span>
        </li>
        {steps.length === 0 && <li className="px-4 py-6 text-center text-sm text-muted-foreground">No steps yet.</li>}
        {steps.map((s) => {
          const p = pendingBySeq.get(s.seq);
          const Icon = STEP_ICON[s.kind] ?? Zap;
          const multi = (p?.attempt ?? s.attempt) > 1;
          const took = s.started_at || s.closed_at ? durationBetween(multi ? s.scheduled_at : (s.started_at ?? s.scheduled_at), s.closed_at, now) : null;
          const expanded = open === s.seq;
          const attempts = p ? formatAttempts(p.attempt, p.max_attempts) : s.kind === "activity" ? String(s.attempt || 1) : "—";
          return (
            <li key={s.seq} className={cn(expanded && "bg-muted/30")}>
              <button
                type="button"
                aria-expanded={expanded}
                onClick={() => setOpen(expanded ? null : s.seq)}
                className="grid w-full grid-cols-[minmax(0,1fr)_auto_1rem] items-center gap-x-3 gap-y-1 px-4 py-2.5 text-left hover:bg-accent/50 md:grid-cols-[minmax(0,1fr)_8rem_7rem_6.5rem_7rem_1rem]"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <span className={cn("flex h-6 w-6 shrink-0 items-center justify-center rounded-md", CATEGORY_TINT[STEP_CATEGORY[s.kind] ?? "other"])}>
                    <Icon className="h-3.5 w-3.5" />
                  </span>
                  <span className="font-mono text-[11px] text-muted-foreground">#{s.seq}</span>
                  <span className="min-w-0 truncate font-mono text-[13px] font-medium">{s.name || s.kind}</span>
                </span>
                <span className="justify-self-end md:col-auto md:justify-self-start">
                  {p ? <Badge variant={p.state === "RETRY_WAIT" ? "warning" : "info"}>{stateLabel(p.state)}</Badge> : <StepStatusBadge status={s.status} />}
                </span>
                <span className={cn("pl-8 text-xs tabular-nums md:pl-0", (p?.attempt ?? s.attempt) > 1 && "font-medium text-warning")}>
                  <span className="text-muted-foreground md:hidden">attempts </span>
                  {attempts}
                </span>
                <span className="text-right text-xs tabular-nums md:text-left">
                  {took === null ? (s.kind === "timer" && s.fire_at ? <>fires <RelativeTime value={s.fire_at} /></> : "waiting") : formatDuration(took)}
                  {!s.closed_at && took !== null ? " so far" : ""}
                </span>
                <span className="hidden text-xs text-muted-foreground md:block" title={formatDateTime(s.started_at ?? s.scheduled_at)}>
                  <RelativeTime value={s.started_at ?? s.scheduled_at} />
                </span>
                <ChevronDown className={cn("col-start-3 row-start-1 h-4 w-4 text-muted-foreground transition-transform md:col-start-6", expanded && "rotate-180")} aria-hidden />
              </button>
              {expanded && (
                <div className="space-y-2 px-4 pb-4">
                  <StepEvents run={run} seq={s.seq} stepLink={stepLink} limit={10} />
                  <Link to={stepLink(s.seq)} className="text-xs font-medium text-primary hover:underline">
                    Open step #{s.seq} in the timeline
                  </Link>
                </div>
              )}
            </li>
          );
        })}
        <li className="flex items-center gap-2 px-4 py-2.5 text-sm">
          <CategoryIcon category="workflow" failed={run.status === "FAILED" || run.status === "TIMED_OUT"} type={run.status === "TIMED_OUT" ? "WorkflowTimedOut" : undefined} />
          {runOpen ? (
            <span className="text-muted-foreground">Still running · {formatDuration(durationBetween(run.created_at, null, now))} so far</span>
          ) : (
            <>
              <span className="font-medium">{STATUS_LABEL[run.status] ?? run.status}</span>
              <span className="text-xs text-muted-foreground">
                {shortDateTime(run.closed_at)} · took {formatDuration(durationBetween(run.created_at, run.closed_at))}
              </span>
            </>
          )}
        </li>
      </ol>
    </Card>
  );
}

/**
 * The events of one step (newest first), loaded on their own with ?seq= so a
 * long run's whole history is never fetched to show one step.
 */
export function StepEvents({
  run,
  seq,
  stepLink,
  limit = 50,
  showStepLink = true,
}: {
  run: Run;
  seq: number;
  stepLink: (seq: number) => string;
  limit?: number;
  /** Off inside the timeline, where the step is already open. */
  showStepLink?: boolean;
}) {
  const q = useEvents(run.workflow_id, run.run_id, { seq, limit, order: "desc" }, isOpen(run.status));
  const [open, setOpen] = useState<Set<number>>(new Set());
  if (q.isError) return <ErrorCard title="This step's events couldn't be loaded" error={q.error} onRetry={() => q.refetch()} />;
  if (!q.data) return <p role="status" className="text-xs text-muted-foreground">Loading this step's events…</p>;
  const events = q.data.events ?? [];
  const failures = events.filter((e) => e.type === "ActivityAttemptFailed");
  const lastAttempt = failures[0]?.attempt ?? 0;
  const note = attemptsThinned(lastAttempt + 1, q.data.attempt_event_cap) ? thinnedAttemptsNote(q.data.attempt_event_cap) : null;
  return (
    <div className="rounded-lg border bg-card">
      <p className="border-b px-3 py-1.5 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
        Step #{seq} events · newest first{q.data.next ? ` · latest ${limit}` : ""}
      </p>
      {events.length === 0 ? (
        <p className="px-3 py-3 text-xs text-muted-foreground">No events recorded for this step.</p>
      ) : (
        <ol className="divide-y">
          {events.map((e) => (
            <EventRow
              key={e.id}
              e={e}
              runStart={run.created_at}
              expanded={open.has(e.id)}
              onToggle={() =>
                setOpen((prev) => {
                  const n = new Set(prev);
                  if (n.has(e.id)) n.delete(e.id);
                  else n.add(e.id);
                  return n;
                })
              }
              stepLink={stepLink}
              showStepLink={showStepLink}
            />
          ))}
        </ol>
      )}
      {note && <p className="border-t px-3 py-1.5 text-[11px] text-muted-foreground">{note}</p>}
    </div>
  );
}
