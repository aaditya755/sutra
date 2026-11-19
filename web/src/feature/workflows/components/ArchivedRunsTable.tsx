import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { RelativeTime } from "@/components/RelativeTime";
import { durationBetween, formatDuration } from "@/lib/format";
import type { ArchivedRun } from "@/types/sutra.types";
import { RunStatusBadge } from "./RunStatusBadge";

/** Runs removed from the database after the retention period; their history lives in the archive. */
export function ArchivedRunsTable({ runs }: { runs: ArchivedRun[] }) {
  return (
    <Table>
      <TableHeader className="bg-muted/40">
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4">Run ID</TableHead>
          <TableHead>Type</TableHead>
          <TableHead>Status</TableHead>
          <TableHead>Started</TableHead>
          <TableHead>Closed</TableHead>
          <TableHead>Duration</TableHead>
          <TableHead className="pr-4">Archive object</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {runs.map((r) => (
          <TableRow key={r.run_id}>
            <TableCell className="pl-4 font-mono text-xs">{r.run_id}</TableCell>
            <TableCell className="text-sm">{r.workflow_type}</TableCell>
            <TableCell>
              <RunStatusBadge status={r.status} />
            </TableCell>
            <TableCell className="text-xs">
              <RelativeTime value={r.created_at} />
            </TableCell>
            <TableCell className="text-xs">
              <RelativeTime value={r.closed_at} />
            </TableCell>
            <TableCell className="text-xs tabular-nums">{formatDuration(durationBetween(r.created_at, r.closed_at))}</TableCell>
            <TableCell className="max-w-[20rem] pr-4">
              <span className="block truncate font-mono text-xs text-muted-foreground" title={r.object}>
                {r.object || "—"}
              </span>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
