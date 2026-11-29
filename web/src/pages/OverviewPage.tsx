import { Link } from "react-router-dom";
import { ArrowRight, CircleCheck, Clock3, ListRestart, Play, CalendarClock, Hourglass, OctagonPause, RefreshCw, TriangleAlert } from "lucide-react";
import { Button } from "../components/ui/button";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { Skeleton } from "../components/ui/skeleton";
import { Sparkline } from "../components/ui/StatCard";
import { ErrorCard } from "../components/ErrorCard";
import { SectionCard } from "../components/SectionCard";
import { STATUS_LABEL, STATUS_TEXT } from "../feature/workflows/status";
import { useStats, useStatsHistory, type StatsSample } from "../feature/overview/hooks";
import { SLOW_QUEUE_SECONDS } from "../feature/queues/components/QueuesTable";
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

const OUTCOMES = ["COMPLETED", "FAILED", "TIMED_OUT", "CANCELED", "TERMINATED", "CONTINUED_AS_NEW"] as const;

function Workload({ stats, samples }: { stats: Stats; samples: StatsSample[] }) {
  const metrics = [
    { label: "Running", icon: Play, value: stats.open.RUNNING ?? 0, to: "/console/workflows?status=RUNNING", note: "Workflows in progress", trend: "running", stroke: "var(--info)" },
    { label: "Queued", icon: Hourglass, value: stats.open.QUEUED ?? 0, to: "/console/workflows?status=QUEUED", note: "Waiting for a slot", trend: "queued", stroke: "var(--thread)" },
    { label: "Blocked", icon: OctagonPause, value: stats.blocked, to: "/console/workflows?status=BLOCKED", note: "Waiting for a code fix", trend: "blocked", stroke: "var(--warning)" },
    { label: "Schedules", icon: CalendarClock, value: stats.schedules, to: "/console/schedules", note: "Includes paused schedules" },
  ] as const;

  return (
    <section aria-label="Current workload" className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border bg-border @2xl:grid-cols-4">
      {metrics.map(metric => {
        const values = "trend" in metric ? samples.map(sample => sample[metric.trend]) : [];
        const changing = values.some(value => value !== values[0]);
        return (
          <Link key={metric.label} to={metric.to} title={metric.note} className="group flex min-w-0 items-center gap-3 bg-card px-4 py-3 hover:bg-accent focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring">
            <metric.icon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
            <span className="min-w-0">
              <span className="block text-xs text-muted-foreground">{metric.label}</span>
              <strong className="font-display text-2xl font-semibold leading-tight tabular-nums">{formatNumber(metric.value)}</strong>
            </span>
            {changing && "trend" in metric && <Sparkline values={values} stroke={metric.stroke} className="ml-auto h-5 w-12 shrink-0 max-sm:hidden" />}
          </Link>
        );
      })}
    </section>
  );
}

function outcomeLink(status: typeof OUTCOMES[number]) {
  return `/console/workflows?status=${status}&closed=24h&order=closed_desc`;
}

function Attention({ stats }: { stats: Stats }) {
  const slow = stats.queues.filter(q => q.workflow_ready + q.activity_ready > 0 && q.oldest_ready_seconds > SLOW_QUEUE_SECONDS);
  const oldest = slow.reduce<(typeof slow)[number] | undefined>((prior, q) => !prior || q.oldest_ready_seconds > prior.oldest_ready_seconds ? q : prior, undefined);
  const signals = [
    { count: stats.blocked, icon: OctagonPause, label: "Blocked workflows", detail: "Waiting for a code fix", to: "/console/workflows?status=BLOCKED" },
    { count: stats.closed_24h.TIMED_OUT ?? 0, icon: Hourglass, label: "Timed-out runs", detail: "Last 24 hours", to: outcomeLink("TIMED_OUT") },
    { count: stats.closed_24h.FAILED ?? 0, icon: ListRestart, label: "Failed runs", detail: "Last 24 hours", to: outcomeLink("FAILED") },
    { count: slow.length, icon: Clock3, label: "Queues waiting over 5 min", detail: oldest ? `Oldest wait ${formatSeconds(oldest.oldest_ready_seconds)}` : "", to: oldest ? `/console/queues?queue=${encodeURIComponent(oldest.name)}` : "/console/queues" },
  ].filter(signal => signal.count > 0);
  return (
    <section aria-labelledby="attention-title" className="overflow-hidden rounded-xl border bg-card">
      <h2 id="attention-title" className="flex items-center gap-2 border-b px-5 py-3 font-display text-base font-semibold">
        {signals.length ? <TriangleAlert className="size-4 text-warning" /> : <CircleCheck className="size-4 text-success" />}
        Needs attention
      </h2>
      {signals.length ? <ul className="divide-y">{signals.map(signal => (
        <li key={signal.label}>
          <Link to={signal.to} className="group flex items-center gap-3 px-5 py-2.5 hover:bg-accent focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring">
            <signal.icon aria-hidden className="size-4 shrink-0 text-warning" />
            <span className="min-w-0 flex-1"><strong className="block text-sm font-medium">{signal.label}</strong><span className="block text-xs text-muted-foreground">{signal.detail}</span></span>
            <strong className="font-display text-xl tabular-nums">{formatNumber(signal.count)}</strong>
            <ArrowRight aria-hidden className="size-3.5 text-muted-foreground group-hover:text-primary" />
          </Link>
        </li>
      ))}</ul> : <p className="px-5 py-4 text-sm text-muted-foreground">No blocked workflows or long queue waits. No failures or timeouts in the last 24 hours.</p>}
    </section>
  );
}

function Outcomes({ stats }: { stats: Stats }) {
  const total = OUTCOMES.reduce((sum, status) => sum + (stats.closed_24h[status] ?? 0), 0);
  return (
    <section aria-labelledby="outcomes-title" className="rounded-xl border bg-card px-5 py-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="outcomes-title" className="font-display text-base font-semibold">Run outcomes</h2>
        <span className="text-xs text-muted-foreground">Last 24 hours</span>
      </div>
      <div className="mt-2 flex items-baseline gap-2"><strong className="font-display text-3xl font-semibold tracking-tight tabular-nums">{formatNumber(total)}</strong><span className="text-sm text-muted-foreground">closed runs</span></div>
      <div aria-hidden className="my-3 flex h-2 overflow-hidden rounded-full bg-muted">
        {OUTCOMES.map(status => <span key={status} className={cn("bg-current", STATUS_TEXT[status])} style={{ width: total ? `${100 * (stats.closed_24h[status] ?? 0) / total}%` : "0%" }} />)}
      </div>
      <div className="grid grid-cols-2 gap-x-4 gap-y-1 @4xl:grid-cols-3">
        {OUTCOMES.map(status => <Link key={status} to={outcomeLink(status)} className="flex items-center gap-1.5 rounded py-1 text-xs hover:underline focus-visible:outline-ring">
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full bg-current", STATUS_TEXT[status])} />
          <span className="text-muted-foreground">{STATUS_LABEL[status]}</span>
          <strong className="ml-auto tabular-nums">{formatNumber(stats.closed_24h[status] ?? 0)}</strong>
        </Link>)}
      </div>
    </section>
  );
}

function Capacity({ stats }: { stats: Stats }) {
  const waiting = stats.queues.filter(queue => queue.workflow_ready + queue.activity_ready > 0);
  const oldest = waiting.reduce((max, queue) => Math.max(max, queue.oldest_ready_seconds), 0);
  const paused = stats.queues.filter(queue => queue.paused).length;
  const saturated = stats.groups.filter(group => group.max_running > 0 && group.running >= group.max_running).length;

  return (
    <div className="grid items-start gap-4 @4xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
      <SectionCard
        title="Queue health"
        headerClassName="min-h-13"
        padded={false}
        actions={<Button variant="ghost" size="xs" asChild><Link to="/console/queues">View queues <ArrowRight /></Link></Button>}
      >
        <p className="min-h-10 border-b bg-muted/25 px-4 py-2.5 text-xs text-muted-foreground sm:px-5">
          <strong className="font-medium text-foreground">{formatNumber(stats.queues.length)} queues</strong>
          <span> · {formatNumber(waiting.length)} with waiting tasks · {formatNumber(paused)} paused</span>
          {oldest > 0 && <span> · Oldest task waiting {formatSeconds(oldest)}</span>}
        </p>
        <QueueHealth queues={stats.queues} />
      </SectionCard>
      <SectionCard title="Concurrency groups" headerClassName="min-h-13" padded={false}>
        <p className="min-h-10 border-b bg-muted/25 px-4 py-2.5 text-xs text-muted-foreground sm:px-5">
          <strong className="font-medium text-foreground">{formatNumber(stats.groups.length)} groups</strong>
          <span> · {formatNumber(saturated)} at capacity</span>
        </p>
        <GroupCapacity groups={stats.groups} />
      </SectionCard>
    </div>
  );
}

function OverviewPage() {
  useDocumentTitle("Overview");
  const now = useNow(5_000);
  const ns = useNamespace();
  const stats = useStats();
  const data = stats.data;
  const samples = useStatsHistory(ns, data, stats.dataUpdatedAt);

  return (
    <PageContainer width="wide">
      <PageHeader
        title="Overview"
        actions={
          <>
            <span className="text-xs text-muted-foreground">{stats.dataUpdatedAt ? `Updated ${formatRelative(stats.dataUpdatedAt, now)}` : "Refreshes every 10s"}</span>
            <Button variant="outline" size="sm" onClick={() => stats.refetch()} disabled={stats.isFetching}>
              <RefreshCw className={cn(stats.isFetching && "motion-safe:animate-spin")} /> Refresh
            </Button>
          </>
        }
      />

      {stats.isError && <ErrorCard title={data ? "Refresh failed. Showing the last available counts." : "Stats couldn't be loaded"} error={stats.error} onRetry={() => stats.refetch()} />}
      {data ? (
        <>
          <div className="grid gap-4 @4xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
            <Attention stats={data} />
            <Outcomes stats={data} />
          </div>
          <Workload stats={data} samples={samples} />
          <Capacity stats={data} />
        </>
      ) : !stats.isError && <Skeleton className="h-28 w-full rounded-xl" />}

      <div className="grid items-start gap-4 @4xl:grid-cols-2">
        <SectionCard title="Retrying activities" padded={false}>
          <RetryingActivities />
        </SectionCard>
        <SectionCard
          title="Recent failures"
          padded={false}
          actions={<Button variant="ghost" size="xs" asChild><Link to="/console/workflows?status=FAILED">View failed runs <ArrowRight /></Link></Button>}
        >
          <RecentFailures />
        </SectionCard>
      </div>
    </PageContainer>
  );
}

export default OverviewPage;
