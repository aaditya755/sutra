import { Link } from "react-router-dom";
import { ArrowRight, CheckCircle2, PauseCircle, Zap } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/EmptyState";
import { PagedList } from "@/components/ui/PagedList";
import { Stat } from "@/components/ui/Stat";
import { Countdown } from "@/components/Countdown";
import { ErrorBlock, JsonView } from "@/components/JsonView";
import { RelativeTime } from "@/components/RelativeTime";
import { formatAttempts, formatBytes, formatDateTime, formatDuration, hasValue } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { PendingActivity } from "@/types/sutra.types";
import { stateLabel } from "./RunSummaryPanel";

const STATE_VARIANT: Record<string, "warning" | "info" | "slate" | "destructive"> = {
  RETRY_WAIT: "warning",
  STARTED: "info",
  SCHEDULED: "slate",
  CANCEL_REQUESTED: "destructive",
};

/** The pending activities of one run, one card each, newest step last. */
export function PendingActivities({ items, stepLink, closed }: { items: PendingActivity[]; stepLink: (seq: number) => string; closed: boolean }) {
  if (items.length === 0) {
    return (
      <EmptyState
        icon={closed ? <CheckCircle2 /> : <Zap />}
        title="No pending activities"
        description={closed ? "This run is closed, so nothing is waiting." : "Every activity this run scheduled has finished. Activities show up here while they wait, run or retry."}
      />
    );
  }
  return (
    <PagedList
      items={items}
      label="Pending activities"
      pageSize={6}
      renderPage={pageItems => (
        <div className={cn("mb-4 grid items-start gap-4", pageItems.length > 1 && "@[85rem]:grid-cols-2 @[150rem]:grid-cols-3")}>
          {pageItems.map(p => <PendingActivityCard key={p.seq} p={p} stepLink={stepLink(p.seq)} />)}
        </div>
      )}
    />
  );
}

export function PendingActivityCard({ p, stepLink }: { p: PendingActivity; stepLink?: string }) {
  const retrying = p.state === "RETRY_WAIT";
  const running = p.state === "STARTED" || p.state === "CANCEL_REQUESTED";
  return (
    <Card className="@container overflow-hidden">
      <div className="flex flex-col gap-3 border-b px-4 py-3 sm:flex-row sm:items-center sm:px-5">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <Zap className="h-4 w-4 shrink-0 text-info" aria-hidden />
          <span className="min-w-0 max-w-full truncate font-mono text-sm font-semibold">{p.name || "Activity"}</span>
          <span className="font-mono text-[11px] text-muted-foreground">#{p.seq}</span>
          {p.state && <Badge variant={STATE_VARIANT[p.state] ?? "neutral"}>{stateLabel(p.state)}</Badge>}
          {p.cancel_requested && p.state !== "CANCEL_REQUESTED" && <Badge variant="destructive">cancel requested</Badge>}
        </div>
        <div className="flex flex-wrap items-end gap-x-6 gap-y-2">
          <div>
            <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">Attempt</p>
            <p className="font-display text-xl font-semibold tabular-nums">{formatAttempts(p.attempt, p.max_attempts)}</p>
          </div>
          {retrying && (
            <div>
              <p className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">Next retry</p>
              <Countdown to={p.next_attempt_at ?? p.ready_at} className="font-display text-xl font-semibold text-warning" />
            </div>
          )}
          {stepLink && (
            <Link to={stepLink} className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-primary hover:bg-accent">
              View step <ArrowRight className="h-3.5 w-3.5" />
            </Link>
          )}
        </div>
      </div>

      <div className="space-y-4 px-4 py-4 sm:px-5">
        {p.queue_paused && (
          <Alert variant="warning">
            <PauseCircle />
            <AlertTitle>Queue “{p.queue}” is paused</AlertTitle>
            <AlertDescription>No worker will pick this activity up until the queue is resumed on the Queues page.</AlertDescription>
          </Alert>
        )}
        {p.last_failure && <ErrorBlock error={p.last_failure} title={retrying ? "Last failure" : "Previous failure"} />}

        <div className="grid grid-cols-2 gap-x-6 gap-y-4 @xl:grid-cols-3 @3xl:grid-cols-4 @6xl:grid-cols-6">
          <Stat label="Queue" value={p.queue ?? "—"} mono />
          {p.current_retry_interval_ms !== undefined && <Stat label="Current retry interval" value={formatDuration(p.current_retry_interval_ms)} />}
          <Stat label={running ? "Worker (now)" : "Last worker"} value={(running ? p.worker : undefined) ?? p.last_worker ?? (p.state === "SCHEDULED" ? "Awaiting pickup" : "—")} mono full />
          <Stat label="Last started" value={<RelativeTime value={p.last_started_at} empty="Not started yet" />} title={formatDateTime(p.last_started_at)} />
          {p.last_attempt_failed_at && <Stat label="Last attempt failed" value={<RelativeTime value={p.last_attempt_failed_at} />} title={formatDateTime(p.last_attempt_failed_at)} />}
          <Stat label="Scheduled" value={<RelativeTime value={p.scheduled_at} />} title={formatDateTime(p.scheduled_at)} />
          {!retrying && p.state === "SCHEDULED" && <Stat label="Ready from" value={<RelativeTime value={p.ready_at} />} title={formatDateTime(p.ready_at)} />}
          {(p.last_heartbeat_at || p.heartbeat_timeout_ms) && (
            <Stat
              label="Last heartbeat"
              value={<RelativeTime value={p.last_heartbeat_at} empty="None yet" />}
              title={p.heartbeat_timeout_ms ? `Heartbeat timeout ${formatDuration(p.heartbeat_timeout_ms)}` : undefined}
            />
          )}
          {p.heartbeat_timeout_ms ? <Stat label="Heartbeat timeout" value={formatDuration(p.heartbeat_timeout_ms)} /> : null}
          {p.lease_expires_at && <Stat label="Lease expires" value={<Countdown to={p.lease_expires_at} due="expired" />} title={formatDateTime(p.lease_expires_at)} />}
          {p.attempt_deadline && <Stat label="Attempt deadline" value={<Countdown to={p.attempt_deadline} due="passed" />} title={formatDateTime(p.attempt_deadline)} />}
          {p.schedule_deadline && <Stat label="Overall deadline" value={<Countdown to={p.schedule_deadline} due="passed" />} title={formatDateTime(p.schedule_deadline)} />}
        </div>

        {hasValue(p.heartbeat_details) ? (
          <JsonView label="Heartbeat details" value={p.heartbeat_details} maxHeight="max-h-48" />
        ) : p.heartbeat_bytes ? (
          <p className="text-xs text-muted-foreground">Heartbeat details are {formatBytes(p.heartbeat_bytes)}; open the step to see them.</p>
        ) : null}
      </div>
    </Card>
  );
}
