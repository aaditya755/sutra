import { Link } from "react-router-dom";
import { ArrowRight, Ban, CalendarClock, CheckCircle2, Hourglass, PlayCircle, RefreshCw, XCircle } from "lucide-react";
import { Button } from "../components/ui/button";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { Skeleton } from "../components/ui/skeleton";
import { StatCard } from "../components/ui/StatCard";
import { ErrorCard } from "../components/ErrorCard";
import { SectionCard } from "../components/SectionCard";
import { useStats, useStatsHistory } from "../feature/overview/hooks";
import { GroupCapacity } from "../feature/overview/components/GroupCapacity";
import { QueueHealth } from "../feature/overview/components/QueueHealth";
import { RecentFailures } from "../feature/overview/components/RecentFailures";
import { useNamespace } from "../feature/namespace/namespaceStore";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { useNow } from "../hooks/useNow";
import { formatNumber, formatRelative, plural } from "../lib/format";
import { cn } from "../lib/utils";
import type { Stats } from "../types/sutra.types";

function Summary({ s }: { s: Stats }) {
  const running = s.open.RUNNING ?? 0;
  const queued = s.open.QUEUED ?? 0;
  const done = s.closed_24h.COMPLETED ?? 0;
  const failed = s.closed_24h.FAILED ?? 0;
  const can = s.closed_24h.CONTINUED_AS_NEW ?? 0;
  const healthy = s.blocked === 0 && failed === 0;
  return (
    <div className="relative overflow-hidden rounded-2xl bg-sidebar p-6 text-sidebar-foreground shadow-lift sm:p-7">
      <svg className="pointer-events-none absolute -right-10 top-0 hidden h-full w-[42%] opacity-45 lg:block" viewBox="0 0 400 200" preserveAspectRatio="none" aria-hidden>
        <path d="M0 140 C 60 40, 110 40, 160 110 S 260 180, 310 90 S 380 20, 420 60" fill="none" stroke="var(--thread)" strokeWidth="2" strokeLinecap="round" opacity="0.7" />
        {[160, 310].map((x, i) => (
          <circle key={x} cx={x} cy={i ? 90 : 110} r="7" fill={i ? "none" : "var(--thread)"} stroke="var(--thread)" strokeWidth="2" />
        ))}
      </svg>
      <div className="pointer-events-none absolute inset-0 bg-[radial-gradient(70%_120%_at_100%_0%,oklch(0.55_0.2_280/30%),transparent_60%)]" aria-hidden />
      <div className="relative">
        <p className="eyebrow text-thread">Right now</p>
        <p className="mt-2 font-display text-2xl font-semibold leading-tight tracking-tight text-white sm:text-[2rem]">
          {formatNumber(running)} running <span className="text-white/35">·</span> {formatNumber(queued)} queued{" "}
          <span className="text-white/35">·</span>{" "}
          <span className={cn(s.blocked > 0 && "text-thread")}>{formatNumber(s.blocked)} blocked</span>
        </p>
        <p className="mt-2 max-w-xl text-sm leading-6 text-sidebar-muted">
          In the last 24 hours: {plural(done, "run")} completed, {failed} failed{can ? `, ${can} continued as new` : ""}.{" "}
          {healthy ? "Nothing needs a look." : s.blocked > 0 ? "Blocked runs need a code fix, then Retry now." : "Check the recent failures below."}
        </p>
        <div className="mt-4 flex flex-wrap gap-2">
          <Button variant="thread" size="sm" asChild>
            <Link to="/console/workflows">
              Browse workflows <ArrowRight />
            </Link>
          </Button>
          {s.blocked > 0 && (
            <Button size="sm" variant="outline" className="border-white/15 bg-white/5 text-white hover:bg-white/10 hover:text-white" asChild>
              <Link to="/console/workflows?status=BLOCKED">See blocked runs</Link>
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}

function OverviewPage() {
  useDocumentTitle("Overview");
  const now = useNow(5_000);
  const ns = useNamespace();
  const stats = useStats();
  const s = stats.data;
  const samples = useStatsHistory(ns, s, stats.dataUpdatedAt);
  const spark = (k: "running" | "queued" | "blocked" | "failed24h" | "completed24h") => samples.map((x) => x[k]);
  const failed24h = s?.closed_24h.FAILED ?? 0;

  return (
    <PageContainer width="xl">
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
          {s ? <Summary s={s} /> : <Skeleton className="h-44 w-full rounded-2xl" />}

          <div className="grid grid-cols-2 gap-3 sm:gap-4 md:grid-cols-3 xl:grid-cols-6">
            {!s ? (
              Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-32 w-full rounded-xl" />)
            ) : (
              <>
                <StatCard label="Running" value={formatNumber(s.open.RUNNING ?? 0)} icon={PlayCircle} tone="info" to="/console/workflows?status=RUNNING" spark={spark("running")} />
                <StatCard label="Queued" value={formatNumber(s.open.QUEUED ?? 0)} icon={Hourglass} tone="neutral" to="/console/workflows?status=QUEUED" hint="Waiting for a slot" spark={spark("queued")} />
                <StatCard
                  label="Blocked"
                  value={formatNumber(s.blocked)}
                  icon={Ban}
                  tone={s.blocked > 0 ? "warning" : "neutral"}
                  emphasis={s.blocked > 0}
                  to="/console/workflows?status=BLOCKED"
                  hint={s.blocked > 0 ? "Code changed - needs a fix" : "None"}
                  spark={s.blocked > 0 ? spark("blocked") : undefined}
                />
                <StatCard label="Failed · 24h" value={formatNumber(failed24h)} icon={XCircle} tone={failed24h > 0 ? "destructive" : "neutral"} to="/console/workflows?status=FAILED" spark={spark("failed24h")} />
                <StatCard label="Completed · 24h" value={formatNumber(s.closed_24h.COMPLETED ?? 0)} icon={CheckCircle2} tone="success" to="/console/workflows?status=COMPLETED" spark={spark("completed24h")} />
                <StatCard label="Schedules" value={formatNumber(s.schedules)} icon={CalendarClock} tone="thread" to="/console/schedules" hint="Active schedules" />
              </>
            )}
          </div>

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
        </>
      )}
    </PageContainer>
  );
}

export default OverviewPage;
