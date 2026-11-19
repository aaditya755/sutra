import { Fragment, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { JsonView } from "@/components/JsonView";
import { hasValue, prettyJson } from "@/lib/format";
import type { Signal } from "@/types/sutra.types";

/** Every signal sent to the run, oldest first, and whether the code has used it yet. */
export function SignalsTable({ signals }: { signals: Signal[] }) {
  const [open, setOpen] = useState<number | null>(null);
  return (
    <Table>
      <TableHeader className="bg-muted/40">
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
              <TableRow className="cursor-pointer" onClick={() => setOpen(expanded ? null : s.id)} aria-expanded={expanded}>
                <TableCell className="pl-4 text-muted-foreground">
                  {expanded ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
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
                    {hasValue(s.payload) ? prettyJson(s.payload).replace(/\s+/g, " ") : "—"}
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
