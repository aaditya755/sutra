import { Link } from "react-router-dom";
import { CheckCircle2, ChevronRight } from "lucide-react";
import { ErrorCard } from "@/components/ErrorCard";
import { Skeleton } from "@/components/ui/skeleton";
import { Countdown } from "@/components/Countdown";
import { formatAttempts } from "@/lib/format";
import { useNamespacePendingActivities } from "../../workflows/hooks";
import { workflowLink } from "../../workflows/status";

const QUERY = { state: "RETRY_WAIT", limit: 5 };

/** Activities waiting to retry right now, each linking to its run's pending tab. */
export function RetryingActivities() {
  const q = useNamespacePendingActivities(QUERY);
  if (q.isLoading) {
    return (
      <div className="space-y-2 p-5">
        {Array.from({ length: 3 }).map((_, i) => (
          <Skeleton key={i} className="h-12 w-full" />
        ))}
      </div>
    );
  }
  if (q.isError) return <ErrorCard title="Retrying activities couldn’t be loaded" error={q.error} onRetry={() => q.refetch()} />;
  const items = q.data ?? [];
  if (items.length === 0) {
    return (
      <div className="flex items-center gap-3 px-5 py-6 text-sm text-muted-foreground">
        <span className="flex h-9 w-9 items-center justify-center rounded-full bg-success/12 text-success">
          <CheckCircle2 className="h-4 w-4" />
        </span>
        No activities are waiting to retry.
      </div>
    );
  }
  return (
    <ul className="divide-y">
      {items.map((p) => (
        <li key={`${p.run_id}-${p.seq}`}>
          <Link
            to={`${workflowLink(p.workflow_id ?? "", p.run_id)}&view=pending`}
            className="group flex items-center gap-3 px-5 py-3 transition-colors hover:bg-accent/60"
          >
            <span className="h-2 w-2 shrink-0 rounded-full bg-warning" aria-hidden />
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-baseline gap-x-2">
                <span className="truncate font-mono text-[13px] font-medium">{p.workflow_id}</span>
                <span className="truncate font-mono text-xs text-muted-foreground">{p.name}</span>
              </span>
              {p.last_failure && (
                <span className="mt-0.5 block truncate font-mono text-xs text-destructive" title={p.last_failure.message}>
                  {p.last_failure.type ? `${p.last_failure.type}: ` : ""}
                  {p.last_failure.message}
                </span>
              )}
            </span>
            <span className="shrink-0 text-right text-xs">
              <span className="block font-mono font-medium tabular-nums">{formatAttempts(p.attempt, p.max_attempts)}</span>
              <span className="text-muted-foreground">
                retry <Countdown to={p.next_attempt_at ?? p.ready_at} />
              </span>
            </span>
            <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" />
          </Link>
        </li>
      ))}
    </ul>
  );
}
