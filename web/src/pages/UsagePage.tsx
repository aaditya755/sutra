import { useMemo, useState } from "react";
import { ArrowDownRight, ArrowUpRight, Database, Info, Minus, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { PageContainer } from "@/components/ui/PageContainer";
import { PageHeader } from "@/components/ui/PageHeader";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { SectionCard } from "@/components/SectionCard";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { formatBytes, formatDateTime, formatDuration, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import { ACTION_METRICS, USAGE_METRICS, type UsageResponse } from "@/types/sutra.types";
import { useNamespace } from "@/feature/namespace/namespaceStore";
import { useUsage } from "@/feature/usage/hooks";
import { ActionsChart } from "@/feature/usage/components/ActionsChart";
import { LimitsPanel } from "@/feature/usage/components/LimitsPanel";
import { ACTION_GROUPS, METRIC_INFO, daySpan, fillDays, formatMBHours, groupValues, percentChange, previousMonth, thisMonth } from "@/feature/usage/usage";

type Period = "this" | "previous" | "custom";

const rangeLabel = (from: string, to: string) => {
  const f = (d: string) => new Date(`${d}T00:00:00Z`).toLocaleDateString(undefined, { timeZone: "UTC", month: "short", day: "numeric", year: "numeric" });
  return from === to ? f(from) : `${f(from)} – ${f(to)}`;
};

export default function UsagePage() {
  useDocumentTitle("Usage");
  const ns = useNamespace();
  const [period, setPeriod] = useState<Period>("this");
  const [custom, setCustom] = useState(() => thisMonth());
  const range = period === "this" ? thisMonth() : period === "previous" ? previousMonth() : custom;
  const customError =
    period === "custom" && (!custom.from || !custom.to || custom.to < custom.from || daySpan(custom.from, custom.to) > 367)
      ? "Pick a start and end date, at most 366 days apart."
      : null;
  const usage = useUsage(customError ? undefined : range.from, customError ? undefined : range.to);
  const data = customError ? undefined : usage.data;

  return (
    <PageContainer width="wide">
      <PageHeader
        eyebrow={
          <>
            Namespace <span className="font-mono normal-case tracking-normal">{ns}</span>
          </>
        }
        title="Usage"
        description="Actions and storage this namespace used, counted per UTC day. Actions are comparable to Temporal Cloud actions."
        actions={
          <Button variant="outline" size="sm" onClick={() => usage.refetch()} disabled={usage.isFetching}>
            <RefreshCw className={cn(usage.isFetching && "animate-spin")} /> Refresh
          </Button>
        }
      />

      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          label="Date range"
          value={period}
          onChange={setPeriod}
          options={[
            { value: "this", label: "This month" },
            { value: "previous", label: "Previous month" },
            { value: "custom", label: "Custom" },
          ]}
        />
        {period === "custom" && (
          <div className="flex flex-wrap items-center gap-2">
            <Input type="date" aria-label="From date" className="h-8 w-[9.5rem]" value={custom.from} max={custom.to}
              onChange={(e) => setCustom((c) => ({ ...c, from: e.target.value }))} />
            <span className="text-xs text-muted-foreground">to</span>
            <Input type="date" aria-label="To date" className="h-8 w-[9.5rem]" value={custom.to} min={custom.from}
              onChange={(e) => setCustom((c) => ({ ...c, to: e.target.value }))} />
          </div>
        )}
        <span className="text-xs text-muted-foreground">{customError ?? `${rangeLabel(range.from, range.to)} · UTC`}</span>
      </div>

      {usage.isError && !data ? (
        <ErrorCard title="Usage couldn't be loaded" error={usage.error} onRetry={() => usage.refetch()} />
      ) : !data ? (
        <div className="space-y-6">
          <Skeleton className="h-28 w-full rounded-xl" />
          <Skeleton className="h-72 w-full rounded-xl" />
        </div>
      ) : (
        <UsageBody data={data} />
      )}
    </PageContainer>
  );
}

function UsageBody({ data }: { data: UsageResponse }) {
  const days = useMemo(() => fillDays(data.days ?? [], data.from, data.to), [data]);
  const groupTotals = groupValues(data.totals ?? {});
  const change = percentChange(data.actions, data.previous_actions);
  const peak = days.reduce((best, d) => (d.actions > best.actions ? d : best), days[0] ?? { day: "", actions: 0, metrics: {} });

  return (
    <>
      <Card className="grid gap-x-8 gap-y-5 p-5 lg:grid-cols-[minmax(14rem,auto)_1fr]">
        <div>
          <p className="text-xs font-medium text-muted-foreground">Total actions</p>
          <p className="mt-1 font-display text-4xl font-semibold tracking-tight">{formatNumber(data.actions)}</p>
          <p className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
            <Delta change={change} />
            <span>
              vs {formatNumber(data.previous_actions)} in {rangeLabel(data.previous_from, data.previous_to)}
            </span>
          </p>
        </div>
        <dl className="grid grid-cols-2 gap-x-6 gap-y-3 sm:grid-cols-3 @[100rem]:grid-cols-6">
          {ACTION_GROUPS.map((g, i) => (
            <div key={g.key} className="min-w-0">
              <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
                <span className="inline-block h-2.5 w-2.5 shrink-0 rounded-[3px]" style={{ background: g.color }} aria-hidden />
                <span className="truncate">{g.label}</span>
              </dt>
              <dd className="mt-0.5 font-display text-lg font-semibold tabular-nums">{formatNumber(groupTotals[i])}</dd>
            </div>
          ))}
        </dl>
      </Card>

      {/* Very wide screens: the chart and the metrics table side by side. */}
      <div className="grid items-start gap-6 @[120rem]:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
      <SectionCard
        title="Actions per day"
        actions={peak && peak.actions > 0 ? <span className="text-xs text-muted-foreground">Busiest day {peak.day}: {formatNumber(peak.actions)}</span> : undefined}
      >
        {data.actions === 0 ? (
          <p className="py-10 text-center text-sm text-muted-foreground">No actions in this date range.</p>
        ) : (
          <ActionsChart days={days} />
        )}
        <p className="mt-4 flex items-start gap-1.5 text-xs text-muted-foreground">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          Counts are flushed in batches, so new activity shows up here within {formatDuration(data.flush_interval_ms)}. Days are UTC.
        </p>
      </SectionCard>

      <SectionCard title="All metrics" padded={false} className="@container">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Metric</TableHead>
              <TableHead className="hidden @2xl:table-cell">What it counts</TableHead>
              <TableHead className="text-right">Total</TableHead>
              <TableHead className="hidden text-right @md:table-cell">Daily average</TableHead>
              <TableHead className="text-right">vs previous</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {USAGE_METRICS.map((m) => {
              const info = METRIC_INFO[m];
              const total = data.totals?.[m] ?? 0;
              const fmt = info.mbHours ? formatMBHours : info.bytes ? formatBytes : formatNumber;
              return (
                <TableRow key={m}>
                  <TableCell className="whitespace-normal">
                    <span className="font-medium">{info.label}</span>
                    {ACTION_METRICS.includes(m) && <span className="ml-2 rounded bg-thread/15 px-1.5 py-0.5 text-[10px] font-medium text-thread-strong dark:text-thread">action</span>}
                    <span className="block font-mono text-[11px] text-muted-foreground">{m}</span>
                  </TableCell>
                  <TableCell className="hidden whitespace-normal text-xs text-muted-foreground md:table-cell">{info.description}</TableCell>
                  <TableCell className="text-right tabular-nums">{fmt(total)}</TableCell>
                  <TableCell className="hidden text-right tabular-nums text-muted-foreground @md:table-cell">
                    {fmt(days.length ? Math.round(total / days.length) : 0)}
                  </TableCell>
                  <TableCell className="text-right" title={data.previous_totals ? `${fmt(data.previous_totals[m] ?? 0)} in ${rangeLabel(data.previous_from, data.previous_to)}` : undefined}>
                    {data.previous_totals ? (
                      total === 0 && !data.previous_totals[m] ? (
                        <span className="text-xs text-muted-foreground">—</span>
                      ) : (
                        <Delta change={percentChange(total, data.previous_totals[m] ?? 0)} />
                      )
                    ) : (
                      <span className="text-xs text-muted-foreground">—</span>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </SectionCard>
      </div>

      <LimitsPanel />

      <section className="space-y-3" aria-labelledby="storage-heading">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h2 id="storage-heading" className="flex items-center gap-2 font-display text-lg font-semibold">
            <Database className="h-4 w-4 text-muted-foreground" /> Storage now
          </h2>
          {data.storage && (
            <span className="text-xs text-muted-foreground" title={formatDateTime(data.storage.measured_at)}>
              Measured <RelativeTime value={data.storage.measured_at} />
            </span>
          )}
        </div>
        {data.storage ? (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            <StorageTile label="Active bytes" value={formatBytes(data.storage.active_bytes)} hint="Open runs" />
            <StorageTile label="Retained bytes" value={formatBytes(data.storage.retained_bytes)} hint="Closed runs kept for retention" />
            <StorageTile label="Open runs" value={formatNumber(data.storage.open_runs)} />
            <StorageTile label="Closed runs" value={formatNumber(data.storage.closed_runs)} hint="Not yet archived" />
            <StorageTile label="History events" value={formatNumber(data.storage.events)} />
          </div>
        ) : (
          <p className="rounded-xl border border-dashed p-5 text-sm text-muted-foreground">Storage has not been measured yet.</p>
        )}
      </section>
    </>
  );
}

function Delta({ change }: { change: number | null }) {
  if (change === null) return <span className="rounded bg-muted px-1.5 py-0.5 text-xs font-medium">new</span>;
  const Icon = change > 0.5 ? ArrowUpRight : change < -0.5 ? ArrowDownRight : Minus;
  return (
    <span className="inline-flex items-center gap-0.5 rounded bg-muted px-1.5 py-0.5 text-xs font-medium tabular-nums text-foreground">
      <Icon className="h-3.5 w-3.5" aria-hidden />
      {change > 0 ? "+" : ""}
      {Math.abs(change) >= 100 ? Math.round(change).toLocaleString() : change.toFixed(1)}%
    </span>
  );
}

function StorageTile({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <Card className="p-4">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <p className="mt-1 font-display text-xl font-semibold tabular-nums">{value}</p>
      {hint && <p className="mt-0.5 text-[11px] text-muted-foreground">{hint}</p>}
    </Card>
  );
}
