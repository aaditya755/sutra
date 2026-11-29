import { Pause, Pencil, Play } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatNumber, formatSeconds } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { QueueInfo } from "@/types/sutra.types";

/** Oldest waiting task older than this is highlighted. */
export const SLOW_QUEUE_SECONDS = 5 * 60;

export function limitText(q: QueueInfo): string {
  const parts: string[] = [];
  if (q.max_running !== undefined && q.max_running !== null) parts.push(`${q.max_running} running`);
  if (q.max_rate !== undefined && q.max_rate !== null) parts.push(`${q.max_rate}/s${q.burst ? ` (burst ${q.burst})` : ""}`);
  return parts.length ? parts.join(" · ") : "No limits";
}

/**
 * Queues with their backlog. With `onEdit`/`onTogglePause` (admins on the
 * Queues page) each row gets actions.
 */
export function QueuesTable({
  queues,
  onEdit,
  onTogglePause,
  pendingQueue,
}: {
  queues: QueueInfo[];
  onEdit?: (q: QueueInfo) => void;
  onTogglePause?: (q: QueueInfo) => void;
  pendingQueue?: string;
}) {
  const actions = !!(onEdit || onTogglePause);
  return (
    <Table scrollLabel="Queues">
      <TableHeader className="sticky top-0 z-10 bg-card [&_th]:bg-muted/40">
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4">Queue</TableHead>
          <TableHead className="text-right" title="Workflow tasks + activity tasks waiting for a worker">Backlog</TableHead>
          <TableHead className="text-right">Activities running</TableHead>
          <TableHead className="text-right">Oldest waiting</TableHead>
          <TableHead className={cn(!actions && "pr-4")}>Limits</TableHead>
          {actions && <TableHead className="pr-4 text-right">Actions</TableHead>}
        </TableRow>
      </TableHeader>
      <TableBody>
        {queues.map((q) => {
          const backlog = q.workflow_ready + q.activity_ready;
          const slow = q.oldest_ready_seconds > SLOW_QUEUE_SECONDS;
          return (
            <TableRow key={q.name}>
              <TableCell className="pl-4">
                <div className="flex items-center gap-2">
                  <span className="font-mono text-xs font-medium">{q.name}</span>
                  {q.paused && <Badge variant="warning">Paused</Badge>}
                </div>
              </TableCell>
              <TableCell className="text-right tabular-nums">
                <span className="font-medium">{formatNumber(backlog)}</span>
                <span className="ml-1.5 text-[11px] text-muted-foreground" title="workflow tasks / activity tasks">
                  ({q.workflow_ready} wf · {q.activity_ready} act)
                </span>
              </TableCell>
              <TableCell className="text-right tabular-nums">{formatNumber(q.activity_running)}</TableCell>
              <TableCell className="text-right tabular-nums">
                {backlog === 0 || q.oldest_ready_seconds <= 0 ? (
                  <span className="text-muted-foreground">—</span>
                ) : (
                  <span className={cn(slow && "rounded bg-warning/15 px-1.5 py-0.5 font-medium text-warning")} title={slow ? "Waiting more than 5 minutes. Are workers running for this queue?" : undefined}>
                    {formatSeconds(q.oldest_ready_seconds)}
                  </span>
                )}
              </TableCell>
              <TableCell className={cn("text-xs text-muted-foreground", !actions && "pr-4")}>{limitText(q)}</TableCell>
              {actions && (
                <TableCell className="pr-4 text-right">
                  <div className="inline-flex gap-1.5">
                    {onTogglePause && (
                      <Button size="sm" variant="outline" onClick={() => onTogglePause(q)} loading={pendingQueue === q.name}>
                        {q.paused ? <Play /> : <Pause />}
                        {q.paused ? "Resume" : "Pause"}
                      </Button>
                    )}
                    {onEdit && (
                      <Button size="sm" variant="outline" onClick={() => onEdit(q)}>
                        <Pencil /> Edit limits
                      </Button>
                    )}
                  </div>
                </TableCell>
              )}
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}
