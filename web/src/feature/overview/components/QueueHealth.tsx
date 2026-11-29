import { Link } from "react-router-dom";
import { Clock } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { EmptyState } from "@/components/ui/EmptyState";
import { formatNumber, formatSeconds } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { QueueInfo } from "@/types/sutra.types";
import { SLOW_QUEUE_SECONDS, limitText } from "../../queues/components/QueuesTable";
import { OverviewList } from "./OverviewList";

/** One row per queue: a backlog bar, what is running, and how long the oldest task has waited. */
export function QueueHealth({ queues }: { queues: QueueInfo[] }) {
  const maxBacklog = queues.reduce((max, q) => Math.max(max, q.workflow_ready + q.activity_ready + q.activity_running), 10);
  return (
    <OverviewList
      items={queues}
      label="Queue health"
      empty={<EmptyState icon={<Clock />} title="No queues yet" description="Queues appear when they have tasks or configured limits." />}
      renderItem={(q) => {
        const ready = q.workflow_ready + q.activity_ready;
        const slow = ready > 0 && q.oldest_ready_seconds > SLOW_QUEUE_SECONDS;
        const pct = (n: number) => `${Math.min(100, (n / maxBacklog) * 100)}%`;
        return (
          <li key={q.name} className="px-4 py-2 sm:px-5">
            <div className="flex flex-wrap items-center gap-2">
              <Link to={`/console/queues?queue=${encodeURIComponent(q.name)}`} className="min-w-0 max-w-full truncate font-mono text-[13px] font-medium hover:text-primary" title={q.name}>
                {q.name}
              </Link>
              {q.paused && <Badge variant="warning">Paused</Badge>}
              <span className="ml-auto text-xs text-muted-foreground">{limitText(q)}</span>
            </div>
            <div className="mt-2 flex h-2 overflow-hidden rounded-full bg-muted" role="img" aria-label={`${q.activity_running} running, ${ready} waiting`}>
              <div className="h-full bg-info transition-all" style={{ width: pct(q.activity_running) }} />
              <div className={cn("h-full transition-all", slow ? "bg-warning" : "bg-thread")} style={{ width: pct(ready) }} />
            </div>
            <div className="mt-1.5 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1.5">
                <span className="h-2 w-2 rounded-full bg-info" aria-hidden /> {formatNumber(q.activity_running)} {q.activity_running === 1 ? "activity" : "activities"} running
              </span>
              <span className="inline-flex items-center gap-1.5">
                <span className={cn("h-2 w-2 rounded-full", slow ? "bg-warning" : "bg-thread")} aria-hidden /> {formatNumber(ready)} waiting
                <span className="text-muted-foreground">
                  ({q.workflow_ready} workflow · {q.activity_ready} activity)
                </span>
              </span>
              {ready > 0 && q.oldest_ready_seconds > 0 && (
                <span className={cn(slow && "font-medium text-warning")}>oldest {formatSeconds(q.oldest_ready_seconds)}</span>
              )}
            </div>
          </li>
        );
      }}
    />
  );
}
