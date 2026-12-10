import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Play, CalendarClock, Hourglass, OctagonPause, RefreshCw } from "lucide-react";
import { Button } from "../components/ui/button";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { Skeleton } from "../components/ui/skeleton";
import { Sparkline } from "../components/ui/StatCard";
import { ErrorCard } from "../components/ErrorCard";
import { useState } from "react";
import { SectionCard } from "../components/SectionCard";
import { STATUS_LABEL, STATUS_TEXT } from "../feature/workflows/status";
import { useStats, useStatsHistory, type StatsSample } from "../feature/overview/hooks";
import { REFRESH_MS } from "../constants/api";
import { GroupCapacity } from "../feature/overview/components/GroupCapacity";
import { QueueHealth } from "../feature/overview/components/QueueHealth";
import { RecentFailures } from "../feature/overview/components/RecentFailures";
import { RetryingActivities } from "../feature/overview/components/RetryingActivities";
import { useNamespace } from "../feature/namespace/namespaceStore";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { useNow } from "../hooks/useNow";
import { formatNumber, formatRelative } from "../lib/format";
import { cn } from "../lib/utils";
import type { Stats } from "../types/sutra.types";

const OUTCOMES = ["COMPLETED", "FAILED", "TIMED_OUT", "CANCELED", "TERMINATED", "CONTINUED_AS_NEW"] as const;

function Workload({ stats, samples }: { stats: Stats; samples: StatsSample[] }) {
  const metrics = [
    { label: "Running workflows", icon: Play, value: stats.open.RUNNING ?? 0, to: "/console/workflows?status=RUNNING", note: "Workflows in progress", trend: "running", stroke: "var(--info)" },
    { label: "Queued workflows", icon: Hourglass, value: stats.open.QUEUED ?? 0, to: "/console/workflows?status=QUEUED", note: "Waiting for a slot", trend: "queued", stroke: "var(--thread)" },
    { label: "Blocked workflows", icon: OctagonPause, value: stats.blocked, to: "/console/workflows?status=BLOCKED", note: "Waiting for a code fix", trend: "blocked", stroke: "var(--warning)" },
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

function Outcomes({ stats }: { stats: Stats }) {
  const [expanded, setExpanded] = useState(false);
  const total = OUTCOMES.reduce((sum, status) => sum + (stats.closed_24h[status] ?? 0), 0);
  const visible = OUTCOMES.filter(status => expanded || (stats.closed_24h[status] ?? 0) > 0);
  return (
    <SectionCard title="Run outcomes" actions={<span className="text-xs text-muted-foreground">Last 24 hours</span>} padded={false}>
      <div className="px-5 py-4">
        <div className="flex flex-wrap items-baseline gap-2"><strong className="font-display text-4xl font-semibold tracking-tight tabular-nums">{formatNumber(total)}</strong><span className="text-sm text-muted-foreground">closed runs</span></div>
        <div aria-hidden className="my-4 flex h-3 overflow-hidden rounded-full bg-muted">
          {OUTCOMES.map(status => <span key={status} className={cn("bg-current", STATUS_TEXT[status])} style={{ width: total ? `${100 * (stats.closed_24h[status] ?? 0) / total}%` : "0%" }} />)}
        </div>
        {total === 0 && <p className="text-sm text-muted-foreground">No runs closed during this period.</p>}
        {visible.map(status => {
          const count = stats.closed_24h[status] ?? 0;
          return <Link key={status} to={outcomeLink(status)} className="group flex items-center gap-2 border-b py-2 text-sm hover:text-primary">
            <span aria-hidden className={cn("size-2 rounded-full bg-current", STATUS_TEXT[status])} />
            {STATUS_LABEL[status]}
            <strong className="ml-auto tabular-nums">{formatNumber(count)}</strong>
            <span className="w-14 text-right text-xs tabular-nums text-muted-foreground">{total ? `${(100 * count / total).toFixed(1)}%` : "—"}</span>
            <ArrowRight aria-hidden className="size-3.5 text-muted-foreground" />
          </Link>;
        })}
        {OUTCOMES.some(status => !stats.closed_24h[status]) && <button type="button" aria-expanded={expanded} className="mt-3 text-xs font-medium text-primary hover:underline" onClick={() => setExpanded(!expanded)}>{expanded ? "Hide zero counts" : "Show all outcomes"}</button>}
      </div>
    </SectionCard>
  );
}

function Capacity({ stats }: { stats: Stats }) {
  const queued = stats.groups.reduce((sum, group) => sum + group.queued, 0);
  const saturated = stats.groups.filter(group => group.max_running > 0 && group.running >= group.max_running).length;
  return (
    <details className="rounded-xl border bg-card">
      <summary className="cursor-pointer rounded-xl px-5 py-3 text-sm">
        <strong className="font-display">Concurrency groups</strong>
        <span className="ml-2 text-xs text-muted-foreground">{formatNumber(stats.groups.length)} groups · {formatNumber(saturated)} at capacity · {formatNumber(queued)} runs waiting</span>
      </summary>
      <GroupCapacity groups={stats.groups} />
    </details>
  );
}

function OverviewPage() {
  useDocumentTitle("Overview");
  const now = useNow(5_000);
  const ns = useNamespace();
  const queryClient = useQueryClient();
  const stats = useStats();
  const data = stats.data;
  const samples = useStatsHistory(ns, data, stats.dataUpdatedAt);

  return (
    <PageContainer width="wide">
      <PageHeader
        title="Overview"
        actions={
          <>
            <span className="text-xs text-muted-foreground">{stats.dataUpdatedAt ? `Updated ${formatRelative(stats.dataUpdatedAt, now)}` : `Refreshes every ${REFRESH_MS.overviewStats / 1000}s`}</span>
            <Button variant="outline" size="sm" onClick={() => {
              void stats.refetch();
              void queryClient.invalidateQueries({ queryKey: ["workflows", ns, "list"] });
              void queryClient.invalidateQueries({ queryKey: ["pending-activities", ns] });
            }} disabled={stats.isFetching}>
              <RefreshCw className={cn(stats.isFetching && "motion-safe:animate-spin")} /> Refresh
            </Button>
          </>
        }
      />

      {stats.isError && <ErrorCard title={data ? "Refresh failed. Showing the last available counts." : "Stats couldn't be loaded"} error={stats.error} onRetry={() => stats.refetch()} />}
      {data ? (
        <>
          <Workload stats={data} samples={samples} />
          <div className="grid items-start gap-4 @4xl:grid-cols-[minmax(0,1.7fr)_minmax(0,1fr)]">
            <SectionCard title="Queue backlog" padded={false} actions={<Button variant="ghost" size="xs" asChild><Link to="/console/queues">Manage queues <ArrowRight /></Link></Button>}>
              <QueueHealth queues={data.queues} />
            </SectionCard>
            <div className="grid gap-4">
              <Outcomes stats={data} />
              <Capacity stats={data} />
            </div>
          </div>
        </>
      ) : !stats.isError && <Skeleton className="h-28 w-full rounded-xl" />}

      <div className="grid items-start gap-4 @4xl:grid-cols-2">
        <SectionCard title="Retrying activities" padded={false}>
          <RetryingActivities />
        </SectionCard>
        <SectionCard
          title="Recent failures"
          padded={false}
          actions={<Button variant="ghost" size="xs" asChild><Link to="/console/workflows?status=FAILED&order=closed_desc">View failed runs <ArrowRight /></Link></Button>}
        >
          <RecentFailures />
        </SectionCard>
      </div>
    </PageContainer>
  );
}

export default OverviewPage;
