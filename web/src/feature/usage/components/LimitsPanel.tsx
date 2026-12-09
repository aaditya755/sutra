import { Link } from "react-router-dom";
import { ArrowRight, Gauge } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { RelativeTime } from "@/components/RelativeTime";
import { formatBytes, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import { useAccess } from "@/feature/auth/permissions";
import { useNamespaceLimits } from "@/feature/settings/hooks";
import { LIMIT_CODE_LABEL, effectiveBurst, hasLimits, limitLevel, rejectedToday, usePercent } from "@/feature/settings/limits";
import type { NamespaceLimitCode } from "@/types/sutra.types";

/** Current use against this namespace's limits (docs/concepts/namespace-limits.md). */
export function LimitsPanel() {
  const status = useNamespaceLimits();
  const canManage = useAccess("settings.manage");
  const st = status.data;
  const settingsLink = canManage ? (
    <Button variant="ghost" size="xs" asChild>
      <Link to="/console/settings">Change limits <ArrowRight /></Link>
    </Button>
  ) : null;

  return (
    <section className="space-y-3" aria-labelledby="limits-heading">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="limits-heading" className="flex items-center gap-2 font-display text-lg font-semibold">
          <Gauge className="h-4 w-4 text-muted-foreground" /> Limits
        </h2>
        {settingsLink}
      </div>
      {status.isLoading ? (
        <Skeleton className="h-24 w-full rounded-xl" />
      ) : !st ? (
        <p className="rounded-xl border border-dashed p-5 text-sm text-muted-foreground">Limits couldn't be loaded.</p>
      ) : !hasLimits(st.limits) && rejectedToday(st) === 0 ? (
        <p className="rounded-xl border border-dashed p-5 text-sm text-muted-foreground">
          No limits are set: new runs in this namespace are never refused. Open runs now: {formatNumber(st.open_runs)}.
        </p>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
          <UseTile label="Open runs" used={st.open_runs} limit={st.limits.max_open_runs} fmt={formatNumber} hint="Queued + running (incl. blocked)" />
          <UseTile
            label="Storage"
            used={st.storage_bytes ?? null}
            limit={st.limits.max_storage_bytes}
            fmt={formatBytes}
            hint={st.storage_measured_at ? <>Measured <RelativeTime value={st.storage_measured_at} /> (hourly)</> : "Not measured yet"}
          />
          <Card className="p-4">
            <p className="text-xs font-medium text-muted-foreground">Start rate</p>
            {st.limits.max_start_rate === null ? (
              <p className="mt-1 font-display text-xl font-semibold">No limit</p>
            ) : (
              <>
                <p className="mt-1 font-display text-xl font-semibold tabular-nums">{formatNumber(st.limits.max_start_rate)} / s</p>
                <p className="mt-0.5 text-[11px] text-muted-foreground">Burst {formatNumber(effectiveBurst(st.limits))}, across all servers</p>
              </>
            )}
          </Card>
          <Card className="p-4">
            <p className="text-xs font-medium text-muted-foreground">Starts refused today (UTC)</p>
            <p className={cn("mt-1 font-display text-xl font-semibold tabular-nums", rejectedToday(st) > 0 && "text-warning")}>
              {formatNumber(rejectedToday(st))}
            </p>
            <ul className="mt-0.5 space-y-0.5 text-[11px] text-muted-foreground">
              {(Object.keys(LIMIT_CODE_LABEL) as NamespaceLimitCode[])
                .filter((c) => (st.starts_rejected_today?.[c] ?? 0) > 0)
                .map((c) => (
                  <li key={c}>
                    {LIMIT_CODE_LABEL[c]}: <span className="tabular-nums">{formatNumber(st.starts_rejected_today?.[c])}</span>
                  </li>
                ))}
            </ul>
          </Card>
        </div>
      )}
    </section>
  );
}

function UseTile({ label, used, limit, fmt, hint }: {
  label: string;
  used: number | null;
  limit: number | null;
  fmt: (n: number | null | undefined) => string;
  hint: React.ReactNode;
}) {
  const pct = usePercent(used, limit);
  const level = limitLevel(pct);
  const bar = level === "full" ? "bg-destructive" : level === "warn" ? "bg-warning" : "bg-success";
  return (
    <Card className="p-4">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <p className="mt-1 font-display text-xl font-semibold tabular-nums">
        {fmt(used)}
        <span className="ml-1 text-sm font-normal text-muted-foreground">{limit === null ? "· no limit" : `of ${fmt(limit)}`}</span>
      </p>
      {pct !== null && (
        <div
          className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-muted"
          role="meter"
          aria-label={`${label} used`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.min(100, Math.round(pct))}
        >
          <div className={cn("h-full rounded-full", bar)} style={{ width: `${Math.min(100, pct)}%` }} />
        </div>
      )}
      <p className="mt-1 text-[11px] text-muted-foreground">
        {level === "full" ? <span className="font-medium text-destructive">At the limit: new runs are refused. </span> : null}
        {hint}
      </p>
    </Card>
  );
}
