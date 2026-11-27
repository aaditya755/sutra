import { Link, useNavigate } from "react-router-dom";
import { ChevronRight } from "lucide-react";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { RelativeTime } from "@/components/RelativeTime";
import { useNow } from "@/hooks/useNow";
import { durationBetween, formatDateTime, formatDuration } from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { shortDateTime } from "./RunSummaryPanel";
import { cn } from "@/lib/utils";
import type { Run } from "@/types/sutra.types";
import { workflowLink } from "../status";
import { RunStatusCell } from "./RunStatusBadge";

/**
 * A table of runs. Clicking a row opens that run. `showRunId` adds the run ID
 * column (useful where one workflow ID has many runs).
 */
export function RunsTable({
  runs,
  showRunId,
  showType = true,
  highlightRunId,
  dimmed,
  showScheduledFor,
}: {
  runs: Run[];
  showRunId?: boolean;
  showType?: boolean;
  /** Marks the run currently on screen. */
  highlightRunId?: string;
  dimmed?: boolean;
  /**
   * Adds the schedule fire time each run stands for (schedule and backfill runs).
   * `true` shows it in the viewer's timezone; a timezone name shows it in that zone.
   */
  showScheduledFor?: boolean | string;
}) {
  const navigate = useNavigate();
  const now = useNow(5_000);
  const sfZone = typeof showScheduledFor === "string" ? showScheduledFor : undefined;
  const scheduledText = (iso: string) =>
    sfZone
      ? new Date(iso).toLocaleString(undefined, { timeZone: sfZone, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" })
      : shortDateTime(iso);
  return (
    <>
    {/* Phones: one compact card per run. */}
    <ul className="divide-y md:hidden">
      {runs.map((run) => (
        <li key={run.run_id}>
          <Link
            to={workflowLink(run.workflow_id, run.run_id)}
            className={cn("block px-4 py-3 transition-colors hover:bg-accent/60", highlightRunId === run.run_id && "bg-primary/5")}
          >
            <span className="flex items-center gap-2">
              <span className="min-w-0 flex-1 truncate font-mono text-[13px] font-medium">{run.workflow_id}</span>
              <RunStatusCell status={run.status} blocked={run.blocked} />
            </span>
            <span className="mt-1 flex items-center gap-2 text-xs text-muted-foreground">
              {showType && <span className="truncate">{run.workflow_type}</span>}
              {showRunId && <span className="truncate font-mono">{run.run_id.slice(0, 8)}</span>}
              <span className="ml-auto shrink-0">
                <RelativeTime value={run.created_at} /> · {formatDuration(durationBetween(run.created_at, run.closed_at, now))}
              </span>
            </span>
          </Link>
        </li>
      ))}
    </ul>
    <div className="hidden md:block">
    <Table>
      <TableHeader className="bg-muted/40">
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4">Workflow ID</TableHead>
          {showScheduledFor && <TableHead>Scheduled for{sfZone ? ` (${sfZone})` : ""}</TableHead>}
          {showRunId && <TableHead>Run ID</TableHead>}
          {showType && <TableHead>Type</TableHead>}
          <TableHead>Status</TableHead>
          <TableHead>Queue</TableHead>
          <TableHead>Started</TableHead>
          <TableHead>Closed</TableHead>
          <TableHead className="text-right">Duration</TableHead>
          <TableHead className="w-8 pr-4" />
        </TableRow>
      </TableHeader>
      <TableBody className={cn("transition-opacity", dimmed && "opacity-70")}>
        {runs.map((run) => {
          const to = workflowLink(run.workflow_id, run.run_id);
          const current = highlightRunId === run.run_id;
          return (
            <TableRow
              key={run.run_id}
              onClick={e => { if (!(e.target as Element).closest("a")) navigate(to); }}
              className={cn("cursor-pointer focus-visible:bg-muted/60 focus-visible:outline-none", current && "bg-primary/5")}
            >
              <TableCell className="max-w-[18rem] pl-4">
                <Link to={to} className="block truncate font-mono text-xs font-medium hover:underline" title={run.workflow_id}>
                  {run.workflow_id}
                </Link>
              </TableCell>
              {showScheduledFor && (
                <TableCell className="whitespace-nowrap text-xs tabular-nums" title={formatDateTime(run.scheduled_for)}>
                  {run.scheduled_for ? scheduledText(run.scheduled_for) : <span className="text-muted-foreground">—</span>}
                  {run.backfill_id && (
                    <Badge variant="thread" className="ml-1.5" title={`Backfill ${run.backfill_id}`}>
                      backfill
                    </Badge>
                  )}
                </TableCell>
              )}
              {showRunId && (
                <TableCell className="max-w-[12rem]">
                  <span className="block truncate font-mono text-xs text-muted-foreground" title={run.run_id}>
                    {run.run_id}
                    {current && <span className="ml-1.5 font-sans text-[11px] text-primary">(this run)</span>}
                  </span>
                </TableCell>
              )}
              {showType && (
                <TableCell className="max-w-[14rem]">
                  <span className="block truncate text-sm" title={run.workflow_type}>
                    {run.workflow_type}
                  </span>
                </TableCell>
              )}
              <TableCell>
                <RunStatusCell status={run.status} blocked={run.blocked} />
              </TableCell>
              <TableCell className="text-xs text-muted-foreground">{run.queue}</TableCell>
              <TableCell className="text-xs">
                <RelativeTime value={run.created_at} />
              </TableCell>
              <TableCell className="text-xs">
                <RelativeTime value={run.closed_at} empty="Still open" />
              </TableCell>
              <TableCell className="text-right text-xs tabular-nums">
                {formatDuration(durationBetween(run.created_at, run.closed_at, now))}
              </TableCell>
              <TableCell className="pr-4 text-muted-foreground">
                <ChevronRight className="h-4 w-4" />
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
    </div>
    </>
  );
}
