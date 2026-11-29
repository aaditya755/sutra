import { Pencil } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { ConcurrencyGroup } from "@/types/sutra.types";

function UsageBar({ running, max }: { running: number; max: number }) {
  const pct = max > 0 ? Math.min(100, (running / max) * 100) : 0;
  const full = max > 0 && running >= max;
  return (
    <div className="flex min-w-[10rem] items-center gap-2">
      <div className="h-2 flex-1 overflow-hidden rounded-full bg-muted" role="meter" aria-valuemin={0} aria-valuemax={max} aria-valuenow={running} aria-label="Running of limit">
        <div className={cn("h-full rounded-full transition-all", full ? "bg-warning" : "bg-primary")} style={{ width: `${pct}%` }} />
      </div>
      <span className="w-16 text-right text-xs tabular-nums">
        {running} / {max}
      </span>
    </div>
  );
}

export function GroupsTable({ groups, onEdit }: { groups: ConcurrencyGroup[]; onEdit?: (g: ConcurrencyGroup) => void }) {
  return (
    <Table scrollLabel="Concurrency groups">
      <TableHeader className="sticky top-0 z-10 bg-card [&_th]:bg-muted/40">
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4">Concurrency key</TableHead>
          <TableHead>Running / limit</TableHead>
          <TableHead className={cn("text-right", !onEdit && "pr-4")}>Queued</TableHead>
          {onEdit && <TableHead className="pr-4 text-right">Actions</TableHead>}
        </TableRow>
      </TableHeader>
      <TableBody>
        {groups.map((g) => (
          <TableRow key={g.key}>
            <TableCell className="max-w-[20rem] pl-4">
              <span className="block truncate font-mono text-xs font-medium" title={g.key}>
                {g.key}
              </span>
            </TableCell>
            <TableCell>
              <UsageBar running={g.running} max={g.max_running} />
            </TableCell>
            <TableCell className={cn("text-right tabular-nums", !onEdit && "pr-4", g.queued > 0 && "font-medium text-warning")}>
              {formatNumber(g.queued)}
            </TableCell>
            {onEdit && (
              <TableCell className="pr-4 text-right">
                <Button size="sm" variant="outline" onClick={() => onEdit(g)}>
                  <Pencil /> Edit limit
                </Button>
              </TableCell>
            )}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
