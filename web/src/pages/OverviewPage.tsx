import { Link } from "react-router-dom";
import { ArrowRight, RefreshCw } from "lucide-react";
import { Button } from "../components/ui/button";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { Skeleton } from "../components/ui/skeleton";
import { Sparkline } from "../components/ui/StatCard";
import { ErrorCard } from "../components/ErrorCard";
import { SectionCard } from "../components/SectionCard";
import { STATUS_LABEL, STATUS_TEXT } from "../feature/workflows/status";
import { useStats, useStatsHistory, type StatsSample } from "../feature/overview/hooks";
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
    { label: "Running", value: stats.open.RUNNING ?? 0, to: "/console/workflows?status=RUNNING", note: "Workflows in progress", trend: "running", stroke: "var(--info)" },
    { label: "Queued", value: stats.open.QUEUED ?? 0, to: "/console/workflows?status=QUEUED", note: "Waiting for a slot", trend: "queued", stroke: "var(--thread)" },
    { label: "Blocked", value: stats.blocked, to: "/console/workflows?status=BLOCKED", note: "Waiting for a code fix", trend: "blocked", stroke: "var(--warning)" },
    { label: "Schedules", value: stats.schedules, to: "/console/schedules", note: "Includes paused schedules" },
  ] as const;

  return (
    <section aria-label="Current workload" className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border bg-border @2xl:grid-cols-4">
      {metrics.map(metric => (
        <Link key={metric.label} to={metric.to} className="group relative min-w-0 overflow-hidden bg-card px-4 py-3 hover:bg-accent/60 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:px-5">
          <span className="flex items-center justify-between gap-2 text-sm font-medium text-muted-foreground">
            {metric.label}
            <ArrowRight aria-hidden className="size-4 shrink-0 group-hover:text-primary" />
          </span>
          <span className={cn("relative z-10 mt-1 block font-display text-3xl font-semibold tracking-tight tabular-nums", metric.label === "Blocked" && metric.value > 0 && "text-warning")}>
            {formatNumber(metric.value)}
          </span>
          <span className="relative z-10 mt-1 block text-xs text-muted-foreground">{metric.note}</span>
          {"trend" in metric && <Sparkline values={samples.map(sample => sample[metric.trend])} stroke={metric.stroke} className="pointer-events-none absolute right-4 top-11 w-1/3 opacity-80 max-sm:hidden" />}
        </Link>
      ))}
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
          <Workload stats={data} samples={samples} />
          <SectionCard title="Run outcomes in the last 24 hours" padded={false}>
            <dl className="grid grid-cols-2 gap-x-4 gap-y-3 px-4 py-3 @xl:grid-cols-3 @4xl:grid-cols-6 sm:px-5">
              {OUTCOMES.map(status => (
                <div key={status}>
                  <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <span aria-hidden className={cn("size-2 shrink-0 rounded-full bg-current", STATUS_TEXT[status])} />
                    {STATUS_LABEL[status]}
                  </dt>
                  <dd className="mt-0.5 font-display text-xl font-semibold tabular-nums">{formatNumber(data.closed_24h[status] ?? 0)}</dd>
                </div>
              ))}
            </dl>
          </SectionCard>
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
