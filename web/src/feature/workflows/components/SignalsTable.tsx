import { Fragment, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { JsonView } from "@/components/JsonView";
import { hasValue } from "@/lib/format";
import type { Signal } from "@/types/sutra.types";

/** Every signal sent to the run, oldest first, and whether the code has used it yet. */
export function SignalsTable({ signals }: { signals: Signal[] }) {
  const [open, setOpen] = useState<number | null>(null);
  return (
    <Table scrollLabel="Signals">
      <TableHeader className="sticky top-0 z-10 bg-card [&_th]:bg-muted/40">
        <TableRow className="hover:bg-transparent">
          <TableHead className="w-8 pl-4" />
          <TableHead>ID</TableHead>
          <TableHead>Name</TableHead>
          <TableHead>State</TableHead>
          <TableHead className="pr-4">Payload</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {signals.map((s) => {
          const expanded = open === s.id;
          return (
            <Fragment key={s.id}>
              <TableRow className="cursor-pointer" onClick={() => setOpen(expanded ? null : s.id)}>
                <TableCell className="pl-4 text-muted-foreground">
                  <button type="button" aria-expanded={expanded} aria-label={`Signal ${s.id} details`} className="rounded p-1" onClick={e => { e.stopPropagation(); setOpen(expanded ? null : s.id); }}>
                  {expanded ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
                  </button>
                </TableCell>
                <TableCell className="font-mono text-xs tabular-nums">{s.id}</TableCell>
                <TableCell className="font-mono text-xs font-medium">{s.name}</TableCell>
                <TableCell>
                  {s.consumed_seq ? (
                    <Badge variant="success">Received at step {s.consumed_seq}</Badge>
                  ) : s.seen_task ? (
                    <Badge variant="info">Seen by task #{s.seen_task}</Badge>
                  ) : (
                    <Badge variant="neutral">Waiting</Badge>
                  )}
                </TableCell>
                <TableCell className="max-w-[24rem] pr-4">
                  <span className="block truncate font-mono text-xs text-muted-foreground">
                    {hasValue(s.payload) ? JSON.stringify(s.payload) : "—"}
                  </span>
                </TableCell>
              </TableRow>
              {expanded && (
                <TableRow className="bg-muted/20 hover:bg-muted/20">
                  <TableCell colSpan={5} className="whitespace-normal px-4 py-4">
                    <JsonView label="Payload" value={s.payload} empty="No payload" />
                  </TableCell>
                </TableRow>
              )}
            </Fragment>
          );
        })}
      </TableBody>
    </Table>
  );
}
