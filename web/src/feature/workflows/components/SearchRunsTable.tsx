import { Link } from "react-router-dom";
import { ChevronRight } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { RelativeTime } from "@/components/RelativeTime";
import { useNow } from "@/hooks/useNow";
import { durationBetween, formatDateTime, formatDuration } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Run } from "@/types/sutra.types";
import { workflowLink } from "../status";
import type { WorkflowPaging } from "../paging";
import { RunStatusCell } from "./RunStatusBadge";

const MAX_TAGS = 3;
const COLS = "grid-cols-[2rem_9.5rem_minmax(16rem,2fr)_minmax(8rem,1fr)_minmax(6rem,0.7fr)_7rem_7rem_6rem_minmax(12rem,1.6fr)_1rem]";
const COLS_NOSEL = "grid-cols-[9.5rem_minmax(16rem,2fr)_minmax(8rem,1fr)_minmax(6rem,0.7fr)_7rem_7rem_6rem_minmax(12rem,1.6fr)_1rem]";

/**
 * Search results: a wide, desktop-first table. With `selection` each row gets
 * a checkbox (for bulk actions); the header box picks the whole page.
 */
export function SearchRunsTable({
  runs,
  selected,
  onToggle,
  onTogglePage,
  selectable,
  dimmed,
  returnTo,
  returnPaging,
}: {
  runs: Run[];
  selected: Set<string>;
  onToggle: (run: Run) => void;
  onTogglePage: (all: boolean) => void;
  selectable: boolean;
  dimmed?: boolean;
  returnTo: string;
  returnPaging: WorkflowPaging;
}) {
  const now = useNow(5_000);
  const cols = selectable ? COLS : COLS_NOSEL;
  const pageAll = runs.length > 0 && runs.every((r) => selected.has(r.run_id));
  const pageSome = runs.some((r) => selected.has(r.run_id));
  return (
    <div className="min-w-[72rem]">
      <div className={cn("grid items-center gap-3 border-b bg-muted/40 px-4 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground", cols)}>
        {selectable && (
          <Checkbox
            aria-label="Select all runs on this page"
            checked={pageAll ? true : pageSome ? "indeterminate" : false}
            onCheckedChange={(c) => onTogglePage(c === true)}
          />
        )}
        <span>Status</span>
        <span>Workflow ID · run</span>
        <span>Type</span>
        <span>Queue</span>
        <span>Started</span>
        <span>Closed</span>
        <span className="text-right">Duration</span>
        <span>Tags</span>
        <span />
      </div>
      <ul className={cn("divide-y transition-opacity", dimmed && "opacity-60")}>
        {runs.map((r) => {
          const on = selected.has(r.run_id);
          const tags = Object.entries(r.tags ?? {});
          const to = workflowLink(r.workflow_id, r.run_id);
          return (
            <li key={r.run_id} className={cn("grid items-center gap-3 px-4 py-2 text-xs hover:bg-accent/40", cols, on && "bg-primary/[0.06]")}>
              {selectable && <Checkbox aria-label={`Select ${r.workflow_id}`} checked={on} onCheckedChange={() => onToggle(r)} />}
              <span>
                <RunStatusCell status={r.status} blocked={r.blocked} />
              </span>
              <span className="min-w-0">
                <Link to={to} state={{ workflowListReturn: { to: returnTo, paging: returnPaging } }} className="block truncate font-mono text-[13px] font-medium hover:underline" title={r.workflow_id}>
                  {r.workflow_id}
                </Link>
                <span className="block truncate font-mono text-[11px] text-muted-foreground" title={r.run_id}>
                  {r.run_id}
                </span>
              </span>
              <span className="truncate" title={r.workflow_type}>
                {r.workflow_type}
              </span>
              <span className="truncate font-mono text-muted-foreground" title={r.queue}>
                {r.queue}
              </span>
              <span title={formatDateTime(r.created_at)}>
                <RelativeTime value={r.created_at} />
              </span>
              <span title={formatDateTime(r.closed_at)}>
                <RelativeTime value={r.closed_at} empty="Still open" />
              </span>
              <span className="text-right tabular-nums">{formatDuration(durationBetween(r.created_at, r.closed_at, now))}</span>
              <span className="flex min-w-0 flex-wrap gap-1">
                {tags.slice(0, MAX_TAGS).map(([k, v]) => {
                  const text = `${k}=${typeof v === "string" ? v : JSON.stringify(v)}`;
                  return (
                    <span key={k} className="max-w-[14rem] truncate rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]" title={text}>
                      {text}
                    </span>
                  );
                })}
                {tags.length > MAX_TAGS && (
                  <span className="rounded px-1 py-0.5 text-[11px] text-muted-foreground" title={tags.slice(MAX_TAGS).map(([k]) => k).join(", ")}>
                    +{tags.length - MAX_TAGS}
                  </span>
                )}
              </span>
              <Link to={to} state={{ workflowListReturn: { to: returnTo, paging: returnPaging } }} aria-label={`Open ${r.workflow_id}`} className="text-muted-foreground hover:text-foreground">
                <ChevronRight className="h-4 w-4" />
              </Link>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
