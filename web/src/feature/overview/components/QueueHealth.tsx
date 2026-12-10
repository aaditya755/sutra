import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Clock } from "lucide-react";
import { DataPagination } from "@/components/ui/DataPagination";
import { EmptyState } from "@/components/ui/EmptyState";
import { useClientPagination } from "@/hooks/useClientPagination";
import { formatNumber, formatSeconds } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { QueueInfo } from "@/types/sutra.types";
import { SLOW_QUEUE_SECONDS } from "../../queues/components/QueuesTable";

const ready = (q: QueueInfo) => q.workflow_ready + q.activity_ready;
const age = (q: QueueInfo) => ready(q) > 0 ? q.oldest_ready_seconds : 0;
const PAGE_SIZE = 5;

export function QueueHealth({ queues }: { queues: QueueInfo[] }) {
  const [order, setOrder] = useState("age");
  const sorted = useMemo(() => [...queues].sort((a, b) =>
    (order === "age" ? age(b) - age(a) : ready(b) - ready(a)) ||
    ready(b) - ready(a) || age(b) - age(a) || a.name.localeCompare(b.name)
  ), [queues, order]);
  const paging = useClientPagination(sorted, PAGE_SIZE);
  const waiting = queues.filter(q => ready(q) > 0);
  const oldest = waiting.reduce((max, q) => Math.max(max, age(q)), 0);
  const slow = waiting.filter(q => age(q) > SLOW_QUEUE_SECONDS).length;

  if (!queues.length) return <EmptyState icon={<Clock />} title="No queues yet" description="Queues appear when they have tasks or configured limits." />;
  return (
    <>
      <dl className="grid grid-cols-3 gap-3 border-b bg-muted/25 px-4 py-4 sm:px-5">
        {[
          ["Waiting tasks", formatNumber(waiting.reduce((sum, q) => sum + ready(q), 0))],
          ["Queues over 5 min", formatNumber(slow)],
          ["Oldest wait", waiting.length ? formatSeconds(oldest) : "—"],
        ].map(([label, value]) => <div key={label}>
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className={cn("mt-1 font-display text-2xl font-semibold tabular-nums", label === "Oldest wait" && slow > 0 && "text-warning")}>{value}</dd>
        </div>)}
      </dl>
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 text-xs sm:px-5">
        <span className="text-muted-foreground">{formatNumber(waiting.length)} of {formatNumber(queues.length)} queues with waiting tasks</span>
        <select aria-label="Sort queues" value={order} onChange={e => { setOrder(e.target.value); paging.resetPage(); }} className="rounded-md border bg-card px-2 py-1.5">
          <option value="age">Longest wait first</option>
          <option value="count">Largest backlog first</option>
        </select>
      </div>
      <div key={paging.page} role="region" aria-label="Queue backlog" tabIndex={0} className="max-h-72 overflow-auto">
        <table className="w-full table-fixed text-right text-sm tabular-nums">
          <thead className="sticky top-0 bg-card text-xs text-muted-foreground"><tr className="border-y">
            <th scope="col" className="w-[56%] py-2 pl-4 text-left font-medium sm:pl-5">Queue</th>
            <th scope="col" className="font-medium">Waiting</th>
            <th scope="col" className="pr-4 font-medium">Oldest</th>
          </tr></thead>
          <tbody className="divide-y">{paging.pageItems.map(q => (
            <tr key={q.name} className="hover:bg-accent/50">
              <td className="py-2 pl-4 text-left sm:pl-5">
                <Link title={q.name} className="block truncate text-sm font-medium hover:text-primary hover:underline" to={`/console/queues?queue=${encodeURIComponent(q.name)}`}>{q.name}</Link>
                <span className="block text-[11px] text-muted-foreground">{q.paused && "Paused · "}{formatNumber(q.activity_running)} activities running</span>
              </td>
              <td title={`${q.workflow_ready} workflow tasks · ${q.activity_ready} activity tasks`}>{formatNumber(ready(q))}</td>
              <td className={cn("pr-4", age(q) > SLOW_QUEUE_SECONDS && "text-warning")}>{ready(q) ? formatSeconds(age(q)) : "—"}</td>
            </tr>
          ))}</tbody>
        </table>
      </div>
      {queues.length > PAGE_SIZE && <DataPagination {...paging} label="Queue backlog pagination" rowsOnPage={paging.pageItems.length} onPageChange={paging.setPage} className="justify-end border-t px-4 py-2" />}
    </>
  );
}
