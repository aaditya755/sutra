import { Link } from "react-router-dom";
import { ArrowRight, CalendarClock, Hourglass, PlayCircle, RefreshCw } from "lucide-react";
import { Button } from "../components/ui/button";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { Skeleton } from "../components/ui/skeleton";
import { StatCard } from "../components/ui/StatCard";
import { ErrorCard } from "../components/ErrorCard";
import { SectionCard } from "../components/SectionCard";
import { STATUS_LABEL, STATUS_TEXT } from "../feature/workflows/status";
import { useStats, useStatsHistory } from "../feature/overview/hooks";
import { GroupCapacity } from "../feature/overview/components/GroupCapacity";
import { QueueHealth } from "../feature/overview/components/QueueHealth";
import { RecentFailures } from "../feature/overview/components/RecentFailures";
import { RetryingActivities } from "../feature/overview/components/RetryingActivities";
import { useNamespace } from "../feature/namespace/namespaceStore";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { useNow } from "../hooks/useNow";
import { formatNumber, formatRelative, formatSeconds } from "../lib/format";
import { cn } from "../lib/utils";
import type { Stats } from "../types/sutra.types";

function Summary({ s }: { s: Stats }) {
  const failed = s.closed_24h.FAILED ?? 0;
  const waiting = s.queues.filter(q => q.workflow_ready + q.activity_ready > 0);
  const oldest = waiting.reduce((max, q) => Math.max(max, q.oldest_ready_seconds), 0);
  const signals = [
    { title: "Blocked workflows", value: s.blocked, note: "Waiting for a code fix", to: "/console/workflows?status=BLOCKED" },
    { title: "Failed runs", value: failed, note: "Closed in the last 24 hours", to: "/console/workflows?status=FAILED" },
    { title: "Queues with waiting tasks", value: waiting.length, note: oldest > 0 ? `Oldest task waiting ${formatSeconds(oldest)}` : "Workflow and activity queues", to: "/console/queues" },
  ];
  return <section className="overflow-hidden rounded-xl border bg-card" aria-labelledby="attention-heading">
    <div className="border-l-4 border-thread px-5 py-3"><h2 id="attention-heading" className="font-display text-lg font-semibold">Operational signals</h2></div>
    <div className="grid divide-y border-t sm:grid-cols-3 sm:divide-x sm:divide-y-0">
      {signals.map(item => <Link key={item.title} to={item.to} className="group flex items-center gap-4 px-5 py-4 hover:bg-accent focus-visible:bg-accent">
        <span className={cn("font-display text-3xl font-semibold tabular-nums", item.value ? "text-foreground" : "text-muted-foreground")}>{formatNumber(item.value)}</span>
        <span className="min-w-0"><strong className="block text-sm">{item.title}</strong><span className="text-xs text-muted-foreground">{item.note}</span></span>
        <ArrowRight className="ml-auto h-4 w-4 shrink-0 text-muted-foreground group-hover:text-primary" />
      </Link>)}
    </div>
  </section>;
}

function OverviewPage() {
  useDocumentTitle("Overview");
  const now = useNow(5_000);
  const ns = useNamespace();
  const stats = useStats();
  const s = stats.data;
  const samples = useStatsHistory(ns, s, stats.dataUpdatedAt);
  const spark = (k: "running" | "queued" | "blocked" | "failed24h" | "completed24h") => samples.map((x) => x[k]);
  const outcomes = ["COMPLETED", "FAILED", "TIMED_OUT", "CANCELED", "TERMINATED", "CONTINUED_AS_NEW"] as const;

  return (
    <PageContainer width="wide">
      <PageHeader
        eyebrow={<>Namespace <span className="font-mono normal-case tracking-normal">{ns}</span></>}
        title="Overview"
        actions={
          <>
            <span className="text-xs text-muted-foreground">Updated {stats.dataUpdatedAt ? formatRelative(stats.dataUpdatedAt, now) : "—"} · every 10s</span>
            <Button variant="outline" size="sm" onClick={() => stats.refetch()} disabled={stats.isFetching}>
              <RefreshCw className={cn(stats.isFetching && "animate-spin")} /> Refresh
            </Button>
          </>
        }
      />

      {stats.isError && !s ? (
        <ErrorCard title="Stats couldn't be loaded" error={stats.error} onRetry={() => stats.refetch()} />
      ) : (
        <>
          {stats.isError && <ErrorCard title="Refresh failed. Showing the last available counts." error={stats.error} onRetry={() => stats.refetch()} />}
          {s ? <Summary s={s} /> : <Skeleton className="h-32 w-full rounded-2xl" />}

          <div className="grid grid-cols-2 gap-3 sm:gap-4 sm:grid-cols-3">
            {!s ? (
              Array.from({ length: 3 }).map((_, i) => <Skeleton key={i} className="h-32 w-full rounded-xl" />)
            ) : (
              <>
                <StatCard label="Running" value={formatNumber(s.open.RUNNING ?? 0)} icon={PlayCircle} tone="info" to="/console/workflows?status=RUNNING" spark={spark("running")} />
                <StatCard label="Queued" value={formatNumber(s.open.QUEUED ?? 0)} icon={Hourglass} tone="neutral" to="/console/workflows?status=QUEUED" hint="Waiting for a slot" spark={spark("queued")} />
                <StatCard label="Schedules" value={formatNumber(s.schedules)} icon={CalendarClock} tone="thread" to="/console/schedules" hint="Includes paused schedules" />
              </>
            )}
          </div>

          {s && <SectionCard title="Run outcomes · last 24 hours" padded={false}>
            <dl className="grid grid-cols-2 gap-4 border-t px-5 py-4 sm:grid-cols-3 lg:grid-cols-6">
              {outcomes.map(status => <div key={status}>
                <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
                  <span aria-hidden className={cn("size-2 shrink-0 rounded-full bg-current", STATUS_TEXT[status])} />
                  {STATUS_LABEL[status]}
                </dt>
                <dd className="mt-1 font-display text-xl font-semibold tabular-nums">{formatNumber(s.closed_24h[status] ?? 0)}</dd>
              </div>)}
            </dl>
          </SectionCard>}

          <div className="grid gap-6 lg:grid-cols-2">
            <SectionCard
              title="Queue health"
              padded={false}
              actions={
                <Button variant="ghost" size="xs" asChild>
                  <Link to="/console/queues">
                    Manage <ArrowRight />
                  </Link>
                </Button>
              }
            >
              {!s ? <Skeleton className="m-5 h-20" /> : <QueueHealth queues={s.queues} />}
            </SectionCard>
            <SectionCard title="Concurrency groups" padded={false}>
              {!s ? <Skeleton className="m-5 h-20" /> : <GroupCapacity groups={s.groups} />}
            </SectionCard>
          </div>

          <div className="grid gap-6 lg:grid-cols-2">
            <SectionCard title="Retrying activities" padded={false}>
              <RetryingActivities />
            </SectionCard>
            <SectionCard
              title="Recent failures"
              padded={false}
              actions={
                <Button variant="ghost" size="xs" asChild>
                  <Link to="/console/workflows?status=FAILED">
                    All failed <ArrowRight />
                  </Link>
                </Button>
              }
            >
              <RecentFailures />
            </SectionCard>
          </div>
        </>
      )}
    </PageContainer>
  );
}

export default OverviewPage;
