import { useNavigate } from "react-router-dom";
import { ChevronRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { RelativeTime } from "@/components/RelativeTime";
import { formatNumber } from "@/lib/format";
import type { Schedule } from "@/types/sutra.types";
import { describeSpec } from "../labels";

export function SchedulesTable({ schedules }: { schedules: Schedule[] }) {
  const navigate = useNavigate();
  return (
    <Table>
      <TableHeader className="bg-muted/40">
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4">Schedule</TableHead>
          <TableHead>When</TableHead>
          <TableHead>Workflow type</TableHead>
          <TableHead>Next fire</TableHead>
          <TableHead>Last fire</TableHead>
          <TableHead className="text-right">Fires / skipped</TableHead>
          <TableHead className="w-8 pr-4" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {schedules.map((s) => {
          const { when, tz } = describeSpec(s.spec);
          const to = `/console/schedules/${encodeURIComponent(s.id)}`;
          return (
            <TableRow
              key={s.id}
              tabIndex={0}
              role="link"
              className="cursor-pointer focus-visible:bg-muted/60 focus-visible:outline-none"
              onClick={() => navigate(to)}
              onKeyDown={(e) => {
                if (e.key === "Enter") navigate(to);
              }}
            >
              <TableCell className="max-w-[16rem] pl-4">
                <div className="flex items-center gap-2">
                  <span className="truncate font-mono text-xs font-medium" title={s.id}>
                    {s.id}
                  </span>
                  {s.paused && <Badge variant="warning">Paused</Badge>}
                </div>
                {s.note && <p className="mt-0.5 truncate text-[11px] text-muted-foreground" title={s.note}>{s.note}</p>}
              </TableCell>
              <TableCell>
                <span className="font-mono text-xs">{when}</span>
                <span className="ml-1.5 text-[11px] text-muted-foreground">{tz}</span>
              </TableCell>
              <TableCell className="max-w-[14rem]">
                <span className="block truncate text-sm">{s.action.workflow_type}</span>
                <span className="block text-[11px] text-muted-foreground">queue {s.action.queue}</span>
              </TableCell>
              <TableCell className="text-xs">
                {s.paused ? <span className="text-muted-foreground">Paused</span> : <RelativeTime value={s.next_fire_at} empty="None" />}
              </TableCell>
              <TableCell className="text-xs">
                <RelativeTime value={s.last_fire_at} empty="Never" />
              </TableCell>
              <TableCell className="text-right text-xs tabular-nums">
                {formatNumber(s.fires_total)}
                <span className="text-muted-foreground"> / </span>
                <span className={s.skipped_total > 0 ? "text-warning" : "text-muted-foreground"}>{formatNumber(s.skipped_total)}</span>
              </TableCell>
              <TableCell className="pr-4 text-muted-foreground">
                <ChevronRight className="h-4 w-4" />
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}
