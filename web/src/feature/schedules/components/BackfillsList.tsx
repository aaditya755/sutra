import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, History, XCircle } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { formatDateTime, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Backfill } from "@/types/sutra.types";
import { useBackfillActions, useBackfills } from "../hooks";
import { backfillProgress } from "../backfill";

const STATUS: Record<string, { label: string; variant: "info" | "success" | "warning" | "neutral" }> = {
  RUNNING: { label: "Running", variant: "info" },
  COMPLETED: { label: "Completed", variant: "success" },
  CANCELED: { label: "Canceled", variant: "warning" },
};

const inZone = (iso: string | undefined, tz: string) =>
  iso ? new Date(iso).toLocaleString(undefined, { timeZone: tz, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "—";

/** Workflows list filtered to one backfill's runs (they carry the tag sutra.backfill=<id>). */
export const backfillRunsLink = (id: string) => `/console/workflows?tag=${encodeURIComponent(`sutra.backfill=${id}`)}`;

/** The schedule's backfills with live progress; RUNNING ones refresh every 3 seconds. */
export function BackfillsList({ scheduleId, tz, highlight }: { scheduleId: string; tz: string; highlight?: string }) {
  const q = useBackfills(scheduleId);
  const actions = useBackfillActions(scheduleId);
  const [cancel, setCancel] = useState<Backfill | null>(null);
  const highlightRef = useRef<HTMLLIElement | null>(null);
  useEffect(() => {
    if (highlight && q.data) highlightRef.current?.scrollIntoView({ block: "center", behavior: "smooth" });
  }, [highlight, q.data]);

  if (q.isLoading) return <TableSkeleton rows={2} />;
  if (q.isError) return <ErrorCard title="Backfills couldn't be loaded" error={q.error} onRetry={() => q.refetch()} />;
  const list = q.data ?? [];
  if (list.length === 0) {
    return (
      <div className="flex items-center gap-3 px-5 py-6 text-sm text-muted-foreground">
        <span className="flex h-9 w-9 items-center justify-center rounded-full bg-thread/12 text-thread-strong dark:text-thread">
          <History className="h-4 w-4" />
        </span>
        No backfills yet. Use Backfill to start this schedule's workflow for past fire times.
      </div>
    );
  }
  return (
    <>
      <div className="grid grid-cols-[7rem_minmax(13rem,1fr)_minmax(16rem,1.4fr)_minmax(9rem,0.7fr)_minmax(10rem,0.9fr)_auto] gap-4 border-b bg-muted/40 px-5 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
        <span>Status</span>
        <span>Fire times ({tz})</span>
        <span>Progress</span>
        <span>Handled up to</span>
        <span>Created</span>
        <span className="w-48" />
      </div>
      <ul className="divide-y">
        {list.map((b) => {
          const st = STATUS[b.status] ?? { label: b.status, variant: "neutral" as const };
          const pct = backfillProgress(b);
          const running = b.status === "RUNNING";
          const hl = highlight === b.id;
          return (
            <li
              key={b.id}
              ref={hl ? highlightRef : undefined}
              className={cn(
                "grid grid-cols-[7rem_minmax(13rem,1fr)_minmax(16rem,1.4fr)_minmax(9rem,0.7fr)_minmax(10rem,0.9fr)_auto] items-center gap-4 px-5 py-3 text-xs",
                hl && "bg-thread/[0.07] shadow-[inset_3px_0_0_var(--thread)]",
              )}
            >
              <span>
                <Badge variant={st.variant} animated={running}>
                  {st.label}
                </Badge>
              </span>
              <span className="min-w-0">
                <span className="block tabular-nums">
                  {inZone(b.start_at, tz)} → {inZone(b.end_at, tz)}
                </span>
                <span className="block truncate text-muted-foreground" title={b.note}>
                  {b.max_concurrent} at a time{b.skip_existing ? " · skips existing" : " · re-runs existing"}
                  {b.note ? ` · ${b.note}` : ""}
                </span>
              </span>
              <span className="min-w-0">
                <span className="flex h-2 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuenow={Math.round(pct * 100)} aria-valuemin={0} aria-valuemax={100} aria-label="Backfill progress">
                  <span className="h-full bg-success" style={{ width: `${b.total ? (b.started / b.total) * 100 : 0}%` }} />
                  <span className="h-full bg-slate/40" style={{ width: `${b.total ? (b.skipped / b.total) * 100 : 0}%` }} />
                </span>
                <span className="mt-1 block tabular-nums text-muted-foreground">
                  <span className="font-medium text-foreground">{formatNumber(b.started)}</span> started · {formatNumber(b.skipped)} skipped ·{" "}
                  <span className={cn(b.open > 0 && "font-medium text-info")}>{formatNumber(b.open)} open</span> / {formatNumber(b.total)}
                </span>
              </span>
              <span className="tabular-nums" title={formatDateTime(b.cursor_at)}>
                {b.cursor_at ? inZone(b.cursor_at, tz) : running ? "Not started" : "—"}
                {b.finished_at && (
                  <span className="block text-muted-foreground">
                    finished <RelativeTime value={b.finished_at} />
                  </span>
                )}
              </span>
              <span className="min-w-0">
                <RelativeTime value={b.created_at} />
                <span className="block truncate text-muted-foreground" title={b.created_by}>
                  by {b.created_by || "—"}
                </span>
              </span>
              <span className="flex w-48 items-center justify-end gap-1">
                <Button variant="ghost" size="xs" asChild>
                  <Link to={backfillRunsLink(b.id)}>
                    View runs <ArrowRight />
                  </Link>
                </Button>
                {running && (
                  <Button permission="schedules.manage" variant="destructiveOutline" size="xs" onClick={() => setCancel(b)}>
                    <XCircle /> Cancel
                  </Button>
                )}
              </span>
            </li>
          );
        })}
      </ul>
      <ConfirmDialog
        open={!!cancel}
        title="Cancel this backfill?"
        description={`No more runs start for it. ${cancel?.open ? `The ${cancel.open} run(s) already open keep going; cancel or terminate them from the workflows list if needed.` : "Runs already started are not touched."}`}
        confirmLabel="Cancel backfill"
        tone="danger"
        loading={actions.cancel.isPending}
        onConfirm={() => cancel && actions.cancel.mutate(cancel.id, { onSuccess: () => setCancel(null) })}
        onCancel={() => setCancel(null)}
      />
    </>
  );
}
