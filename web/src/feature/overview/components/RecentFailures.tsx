import { Link } from "react-router-dom";
import { CheckCircle2, ChevronRight } from "lucide-react";
import { ErrorCard } from "@/components/ErrorCard";
import { Skeleton } from "@/components/ui/skeleton";
import { RelativeTime } from "@/components/RelativeTime";
import { useWorkflows } from "../../workflows/hooks";
import { workflowLink } from "../../workflows/status";

const FILTERS = { status: "FAILED", order: "closed_desc", limit: 5 } as const;

/** The five latest failed runs, with their error. */
export function RecentFailures() {
  const q = useWorkflows(FILTERS);
  if (q.isLoading) {
    return (
      <div className="space-y-2 p-5">
        {Array.from({ length: 3 }).map((_, i) => (
          <Skeleton key={i} className="h-12 w-full" />
        ))}
      </div>
    );
  }
  if (q.isError) return <ErrorCard title="Recent failures couldn’t be loaded" error={q.error} onRetry={() => q.refetch()} />;
  const runs = q.data ?? [];
  if (runs.length === 0) {
    return (
      <div className="flex items-center gap-3 px-5 py-6 text-sm text-muted-foreground">
        <span className="flex h-9 w-9 items-center justify-center rounded-full bg-success/12 text-success">
          <CheckCircle2 className="h-4 w-4" />
        </span>
        No failed runs found.
      </div>
    );
  }
  return (
    <ul className="divide-y">
      {runs.map((r) => (
        <li key={r.run_id}>
          <Link to={workflowLink(r.workflow_id, r.run_id)} className="group flex items-center gap-3 px-5 py-3 transition-colors hover:bg-accent/60">
            <span className="h-2 w-2 shrink-0 rounded-full bg-destructive" aria-hidden />
            <span className="min-w-0 flex-1">
              <span className="flex items-baseline gap-2">
                <span className="truncate font-mono text-[13px] font-medium">{r.workflow_id}</span>
                <span className="hidden truncate text-xs text-muted-foreground sm:inline">{r.workflow_type}</span>
              </span>
              {r.error && (
                <span className="mt-0.5 block truncate font-mono text-xs text-destructive" title={r.error.message}>
                  {r.error.type ? `${r.error.type}: ` : ""}
                  {r.error.message}
                </span>
              )}
            </span>
            <RelativeTime value={r.closed_at ?? r.created_at} className="shrink-0 text-xs text-muted-foreground" />
            <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" />
          </Link>
        </li>
      ))}
    </ul>
  );
}
