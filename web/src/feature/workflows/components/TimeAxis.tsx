import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { Cpu, GitBranch, Mail, Timer, Zap, type LucideIcon } from "lucide-react";
import { DataPagination } from "@/components/ui/DataPagination";
import { useClientPagination } from "@/hooks/useClientPagination";
import { Card } from "@/components/ui/card";
import { Segmented } from "@/components/ui/segmented";
import { Countdown } from "@/components/Countdown";
import { useNow } from "@/hooks/useNow";
import { formatAttempts, formatDateTime, formatDuration, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { PendingActivity, Run, Step, StepKind } from "@/types/sutra.types";
import { useEvents } from "../hooks";
import { attemptsThinned, buildGantt, thinnedAttemptsNote, type GanttRow } from "../diagnostics";
import { STEP_LABEL, isOpen } from "../status";
import { shortDateTime } from "./RunSummaryPanel";

const KIND_ICON: Record<StepKind, LucideIcon> = { activity: Zap, timer: Timer, local: Cpu, signal: Mail, child: GitBranch };

const WINDOWS = [
  { value: "all", label: "Whole run", ms: null },
  { value: "7d", label: "Last 7 days", ms: 7 * 86_400_000 },
  { value: "24h", label: "Last 24h", ms: 86_400_000 },
  { value: "1h", label: "Last hour", ms: 3_600_000 },
] as const;
type WindowKey = (typeof WINDOWS)[number]["value"];

const ROWS_PER_PAGE = 15;
const MAX_ATTEMPT_EVENTS = 1000;

type Tone = "queued" | "done" | "failed" | "canceled" | "running" | "retry" | "waiting";

/** Bar fill per tone. Status colours, always paired with the legend's words. */
const FILL: Record<Tone, string> = {
  queued: "bg-muted-foreground/40",
  done: "bg-success",
  failed: "bg-destructive",
  canceled: "bg-warning",
  running: "bg-info",
  retry: "bg-warning/70 bg-[repeating-linear-gradient(135deg,transparent_0_4px,color-mix(in_oklch,var(--card)_45%,transparent)_4px_7px)]",
  waiting: "bg-thread/70",
};

function toneOf(r: GanttRow, p?: PendingActivity): Tone {
  if (p?.state === "RETRY_WAIT") return "retry";
  if (r.status === "FAILED") return "failed";
  if (r.status === "CANCELED") return "canceled";
  if (r.kind === "timer" || r.kind === "signal") return "waiting";
  if (r.status === "COMPLETED") return "done";
  return r.started === null ? "queued" : "running";
}

const pct = (x: number) => `${(x * 100).toFixed(3)}%`;

/**
 * The run's steps on a shared time axis: a thin "queued" bar from scheduled
 * to started, a solid bar for the latest attempt, separate markers for
 * failures and releases, and a "now" line for open runs. Long runs can zoom to the last day or hour.
 */
export function TimeAxis({ run, steps, pending, stepLink }: { run: Run; steps: Step[]; pending: PendingActivity[]; stepLink: (seq: number) => string }) {
  const live = isOpen(run.status);
  const now = useNow(live ? 5_000 : 60_000);
  const [win, setWin] = useState<WindowKey>("all");
  const [hover, setHover] = useState<{ seq: number; x: number } | null>(null);

  const history = useEvents(run.workflow_id, run.run_id, { types: ["ActivityAttemptFailed", "ActivityReleased"], limit: MAX_ATTEMPT_EVENTS, order: "desc" }, live);
  const attemptEvents = history.data?.events;
  const truncated = !!history.data?.next;
  const cap = history.data?.attempt_event_cap;

  const runSpan = (run.closed_at ? Date.parse(run.closed_at) : now) - Date.parse(run.created_at);
  const windows = WINDOWS.filter((w) => w.ms === null || w.ms < runSpan * 0.9);
  const active = windows.find((w) => w.value === win) ?? windows[0];

  // More tick labels on wider charts: roughly one per 120px of track.
  const trackRef = useRef<HTMLDivElement | null>(null);
  const [trackWidth, setTrackWidth] = useState(700);
  useEffect(() => {
    const el = trackRef.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setTrackWidth(e.contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const maxTicks = Math.max(3, Math.min(16, Math.floor(trackWidth / 120)));
  const layout = useMemo(
    () => buildGantt({ steps, attemptEvents: attemptEvents ?? [], runStart: run.created_at, runEnd: run.closed_at, now, window: active.ms, maxTicks }),
    [steps, attemptEvents, run.created_at, run.closed_at, now, active.ms, maxTicks],
  );
  const pendingBySeq = useMemo(() => new Map(pending.map((p) => [p.seq, p])), [pending]);
  const paging = useClientPagination(layout.rows, ROWS_PER_PAGE);
  const rows = paging.pageItems;
  const visible = new Set<LegendKey>();
  const thinned = rows.some((r) => attemptsThinned(pendingBySeq.get(r.seq)?.attempt ?? r.attempt, cap));

  for (const row of rows) {
    visible.add(toneOf(row, pendingBySeq.get(row.seq)));
    if (row.started !== null && row.started > row.scheduled) {
      visible.add(hadEarlierAttempts(row, pendingBySeq.get(row.seq)) ? "earlier" : "queued");
    }
    for (const event of row.attemptEvents) visible.add(event.kind === "failed" ? "failedAttempt" : "released");
  }

  return (
    <Card>
      <div className="flex flex-wrap items-center justify-between gap-x-5 gap-y-2 border-b px-4 py-3">
        <div className="flex items-baseline gap-2">
          <span className="text-xs text-muted-foreground">Elapsed</span>
          <span className="text-sm font-semibold tabular-nums">{formatDuration(Math.max(0, runSpan))}</span>
        </div>
        {windows.length > 1 && (
          <Segmented label="Time window" value={active.value} onChange={(v) => { setWin(v); paging.resetPage(); setHover(null); }} options={windows.map((w) => ({ value: w.value, label: w.label }))} />
        )}
        <Legend visible={visible} />
      </div>

      <div className="relative px-4 pb-4 pt-2" onMouseLeave={() => setHover(null)}>
        {/* Axis */}
        <div className="grid grid-cols-1 gap-x-3 sm:grid-cols-[13rem_minmax(0,1fr)] @[85rem]:grid-cols-[18rem_minmax(0,1fr)]">
          <div className="hidden sm:block" />
          <div ref={trackRef} className="relative h-7 border-b" aria-hidden>
            {layout.ticks.map((t, i) => (
              <span
                key={t.at}
                className={cn(
                  "absolute bottom-1 whitespace-nowrap text-[10px] tabular-nums text-muted-foreground",
                  // Keep the edge labels inside the track; drop crowded middles on phones.
                  t.x > 0.85 ? "-translate-x-full" : t.x > 0.08 ? "-translate-x-1/2" : "",
                  i % 2 === 1 && "max-sm:hidden",
                )}
                style={{ left: pct(t.x) }}
              >
                {t.label}
              </span>
            ))}
          </div>
        </div>

        <ol className="mt-1" aria-label="Steps on a time axis">
          {rows.map((r) => {
            const p = pendingBySeq.get(r.seq);
            const tone = toneOf(r, p);
            const Icon = KIND_ICON[r.kind] ?? Zap;
            const earlier = hadEarlierAttempts(r, p);
            const barStart = r.started ?? r.scheduled;
            const step = steps.find((s) => s.seq === r.seq);
            return (
              <li key={r.seq} className="grid grid-cols-1 items-center gap-x-3 border-b border-dashed border-border/70 py-1.5 last:border-b-0 sm:grid-cols-[13rem_minmax(0,1fr)] @[85rem]:grid-cols-[18rem_minmax(0,1fr)]">
                <Link to={stepLink(r.seq)} className="flex min-w-0 items-center gap-1.5 text-xs hover:text-primary">
                  <Icon className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden />
                  <span className="font-mono text-[11px] text-muted-foreground">#{r.seq}</span>
                  <span className="min-w-0 truncate font-mono font-medium">{r.name || r.kind}</span>
                </Link>
                <div
                  className="relative h-7 rounded-md bg-muted/40 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  tabIndex={0}
                  aria-label={`${r.name} ${step ? STEP_LABEL[step.status] : ""}`}
                  onFocus={() => setHover({ seq: r.seq, x: (barStart + r.end) / 2 })}
                  onBlur={() => setHover(null)}
                  onMouseMove={(ev) => {
                    const box = ev.currentTarget.getBoundingClientRect();
                    setHover({ seq: r.seq, x: (ev.clientX - box.left) / box.width });
                  }}
                >
                  {layout.ticks.map((t) => (
                    <span key={t.at} aria-hidden className="absolute inset-y-0 w-px bg-border/60" style={{ left: pct(t.x) }} />
                  ))}
                  {r.started !== null && r.started > r.scheduled && (
                    <span
                      aria-hidden
                      className={cn("absolute top-1/2 -translate-y-1/2", earlier ? "border-t-2 border-dashed border-muted-foreground/50" : "h-1 rounded-full bg-muted-foreground/40")}
                      style={{ left: pct(r.scheduled), width: `max(2px, ${pct(r.started - r.scheduled)})` }}
                    />
                  )}
                  <span
                    aria-hidden
                    className={cn("absolute top-1/2 h-2.5 -translate-y-1/2 rounded-full", FILL[tone], tone === "queued" && "h-1")}
                    style={{ left: `min(${pct(barStart)}, calc(100% - 4px))`, width: `max(4px, ${pct(r.end - barStart)})` }}
                  />
                  {r.attemptEvents.map((event) => (
                    <span
                      key={event.number}
                      aria-hidden
                      className={cn("absolute top-0 -translate-x-1/2 rounded-full ring-1 ring-card", event.kind === "failed" ? "h-2.5 w-[2px] bg-destructive" : "size-2 border-2 border-info bg-card")}
                      style={{ left: pct(event.x) }}
                    />
                  ))}
                  {layout.now !== null && (
                    <span aria-hidden className="absolute -inset-y-1.5 w-0 border-l-2 border-dashed border-thread" style={{ left: pct(layout.now) }} />
                  )}
                  {hover?.seq === r.seq && (
                    <RowTip r={r} step={step} p={p} x={hover.x} />
                  )}
                </div>
              </li>
            );
          })}
        </ol>

        {rows.length === 0 && <p className="py-6 text-center text-sm text-muted-foreground">No steps in this time window.</p>}
        <div className="mt-3 space-y-1 text-[11px] text-muted-foreground">
          {layout.now !== null && (
            <p>
              <span className="mr-1 inline-block h-3 w-0 border-l-2 border-dashed border-thread align-middle" /> now · axis from{" "}
              {formatDateTime(layout.start)} to {formatDateTime(layout.end)}
            </p>
          )}
          {truncated && <p>Showing the latest {formatNumber(MAX_ATTEMPT_EVENTS)} attempt events.</p>}
          {thinned && <p>{thinnedAttemptsNote(cap)}</p>}
        </div>
      </div>
      {layout.rows.length > ROWS_PER_PAGE && (
        <DataPagination
          {...paging}
          label="Time axis pagination"
          rowsOnPage={rows.length}
          onPageChange={page => { paging.setPage(page); setHover(null); }}
          className="justify-end border-t px-4 py-2"
        />
      )}
    </Card>
  );
}

function RowTip({ r, step, p, x }: { r: GanttRow; step?: Step; p?: PendingActivity; x: number }) {
  const earlier = hadEarlierAttempts(r, p);
  return (
    <div
      role="tooltip"
      className={cn(
        "pointer-events-none absolute top-7 z-20 w-72 max-w-full rounded-lg border bg-popover p-3 text-xs text-popover-foreground shadow-lift max-sm:!left-0 max-sm:!translate-x-0",
        x > 0.55 ? "-translate-x-full" : "",
      )}
      style={{ left: pct(Math.min(1, Math.max(0, x))) }}
    >
      <p className="mb-1.5 truncate font-mono font-semibold">
        #{r.seq} {r.name}
      </p>
      <dl className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-2 gap-y-0.5">
        <dt className="text-muted-foreground">Status</dt>
        <dd>{p?.state === "RETRY_WAIT" ? "Waiting to retry" : step ? STEP_LABEL[step.status] : r.status}</dd>
        <dt className="text-muted-foreground">Scheduled</dt>
        <dd className="tabular-nums">{shortDateTime(step?.scheduled_at)}</dd>
        <dt className="text-muted-foreground">{earlier ? "Latest start" : "Started"}</dt>
        <dd className="tabular-nums">{shortDateTime(step?.started_at)}</dd>
        <dt className="text-muted-foreground">Closed</dt>
        <dd className="tabular-nums">{step?.closed_at ? shortDateTime(step.closed_at) : "Still open"}</dd>
        {step && (
          <>
            <dt className="text-muted-foreground">{earlier ? "Latest attempt" : "Duration"}</dt>
            <dd className="tabular-nums">
              {formatDuration((step.closed_at ? Date.parse(step.closed_at) : Date.now()) - Date.parse(step.started_at ?? step.scheduled_at))}
              {step.closed_at ? "" : " so far"}
            </dd>
          </>
        )}
        <dt className="text-muted-foreground">Attempts</dt>
        <dd className="tabular-nums">{p ? formatAttempts(p.attempt, p.max_attempts) : formatNumber(r.attempt || 1)}</dd>
        {earlier && (
          <>
            <dt className="text-muted-foreground">Earlier events</dt>
            <dd className="tabular-nums">
              {formatNumber(r.attemptEvents.filter((event) => event.kind === "failed").length)} failed,{" "}
              {formatNumber(r.attemptEvents.filter((event) => event.kind === "released").length)} released
              {r.earlierAttempts ? `, ${formatNumber(r.earlierAttempts)} outside this window` : ""}
            </dd>
          </>
        )}
        {p?.state === "RETRY_WAIT" && (
          <>
            <dt className="text-muted-foreground">Next retry</dt>
            <dd>
              <Countdown to={p.next_attempt_at ?? p.ready_at} />
            </dd>
          </>
        )}
      </dl>
    </div>
  );
}

function hadEarlierAttempts(row: GanttRow, pending?: PendingActivity): boolean {
  return (pending?.attempt ?? row.attempt) > 1 || row.attemptEvents.length > 0 || row.earlierAttempts > 0;
}

const legend = [
  { key: "queued", label: "Queued", swatch: "h-1 w-4 bg-muted-foreground/40" },
  { key: "running", label: "Running", swatch: `h-2 w-4 ${FILL.running}` },
  { key: "done", label: "Completed", swatch: `h-2 w-4 ${FILL.done}` },
  { key: "waiting", label: "Waiting", swatch: `h-2 w-4 ${FILL.waiting}` },
  { key: "retry", label: "Waiting to retry", swatch: `h-2 w-4 ${FILL.retry}` },
  { key: "failed", label: "Failed", swatch: `h-2 w-4 ${FILL.failed}` },
  { key: "canceled", label: "Canceled", swatch: `h-2 w-4 ${FILL.canceled}` },
  { key: "earlier", label: "Earlier attempts", swatch: "w-4 border-t-2 border-dashed border-muted-foreground/50" },
  { key: "failedAttempt", label: "Failed attempt", swatch: "h-3 w-[2px] bg-destructive" },
  { key: "released", label: "Released by worker", swatch: "size-2 border-2 border-info" },
] as const;
type LegendKey = (typeof legend)[number]["key"];

function Legend({ visible }: { visible: Set<LegendKey> }) {
  if (visible.size === 0) return null;
  return (
    <ul className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground" aria-label="Timeline legend">
      {legend.filter((item) => visible.has(item.key)).map((item) => (
        <li key={item.key} className="flex items-center gap-1.5">
          <span className={cn("inline-block rounded-full", item.swatch)} aria-hidden />
          {item.label}
        </li>
      ))}
    </ul>
  );
}
