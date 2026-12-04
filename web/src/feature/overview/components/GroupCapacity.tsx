import { Layers } from "lucide-react";
import { EmptyState } from "@/components/ui/EmptyState";
import { cn } from "@/lib/utils";
import type { ConcurrencyGroup } from "@/types/sutra.types";
import { OverviewList } from "./OverviewList";

/** Each concurrency group as a capacity bar: one segment per slot, filled while used. */
export function GroupCapacity({ groups }: { groups: ConcurrencyGroup[] }) {
  return (
    <OverviewList
      items={groups}
      label="Concurrency groups"
      empty={<EmptyState icon={<Layers />} title="No concurrency groups" description="Start workflows with a concurrency key to cap how many run at once." />}
      renderItem={(g) => {
        const full = g.max_running > 0 && g.running >= g.max_running;
        const slots = Math.min(g.max_running, 24);
        return (
          <li key={g.key} className="px-4 py-2.5 sm:px-5">
            <div className="flex items-center gap-2">
              <span className="min-w-0 truncate font-mono text-[13px] font-medium" title={g.key}>
                {g.key}
              </span>
              <span className={cn("ml-auto shrink-0 text-xs tabular-nums", full ? "font-medium text-warning" : "text-muted-foreground")}>
                {g.running} / {g.max_running} running
              </span>
            </div>
            {slots > 0 && g.max_running <= 24 ? (
              <div className="mt-2 flex gap-1" role="meter" aria-valuemin={0} aria-valuemax={g.max_running} aria-valuenow={g.running} aria-label={`${g.key} capacity`}>
                {Array.from({ length: slots }).map((_, i) => (
                  <span key={i} className={cn("h-2 flex-1 rounded-full", i < g.running ? (full ? "bg-warning" : "bg-primary") : "bg-muted")} />
                ))}
              </div>
            ) : (
              <div className="mt-2 h-2 overflow-hidden rounded-full bg-muted">
                <div className={cn("h-full", full ? "bg-warning" : "bg-primary")} style={{ width: `${Math.min(100, (g.running / Math.max(1, g.max_running)) * 100)}%` }} />
              </div>
            )}
            <p className="mt-1.5 text-xs text-muted-foreground">
              {g.queued > 0 ? (
                <span className="font-medium text-warning">{g.queued} waiting for a slot</span>
              ) : (
                "Nothing waiting"
              )}
            </p>
          </li>
        );
      }}
    />
  );
}
