import { useState } from "react";
import { Link } from "react-router-dom";
import { Cpu, RefreshCw } from "lucide-react";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { DataPagination } from "@/components/ui/DataPagination";
import { EmptyState } from "@/components/ui/EmptyState";
import { FilterToolbar } from "@/components/ui/FilterToolbar";
import { PageContainer } from "@/components/ui/PageContainer";
import { PageHeader } from "@/components/ui/PageHeader";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useWorkers } from "@/feature/queues/hooks";
import { useClientPagination } from "@/hooks/useClientPagination";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";

export default function WorkersPage() {
  useDocumentTitle("Workers");
  const query = useWorkers();
  const [search, setSearch] = useState("");
  const term = search.trim().toLowerCase();
  const rows = (query.data ?? []).filter(w => [w.worker, w.queue].some(v => v.toLowerCase().includes(term)));
  const paging = useClientPagination(rows);
  return (
    <PageContainer width="xl">
      <PageHeader title="Workers" description="Worker identities holding active tasks in this namespace. Idle pollers have no task lease and appear here once they pick up work."
        actions={<Button size="sm" variant="outline" disabled={query.isFetching} onClick={() => query.refetch()}><RefreshCw /> Refresh</Button>} />
      <Card className="overflow-hidden">
        <div className="space-y-3 border-b p-4">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h2 className="font-display text-lg font-semibold">Current assignments</h2>
            {query.dataUpdatedAt > 0 && <span className="text-xs text-muted-foreground">Updated <RelativeTime value={new Date(query.dataUpdatedAt).toISOString()} /> · every 10s</span>}
          </div>
          <FilterToolbar search={search} searchLabel="Search workers or queues" searchPlaceholder="Search worker or queue" onSearchChange={value => { setSearch(value); paging.resetPage(); }} />
        </div>
        {query.isError ? <ErrorCard title="Workers couldn’t be loaded" error={query.error} onRetry={() => query.refetch()} /> :
          query.isLoading ? <TableSkeleton rows={4} /> :
          rows.length === 0 ? <EmptyState icon={<Cpu />} title={term ? "No matching workers" : "No active assignments"} description={term ? "Try another worker or queue name." : "Check queue backlog to see whether tasks are waiting for pickup."}
            action={<Button variant="outline" size="sm" asChild><Link to="/console/queues">View queues</Link></Button>} /> :
          <>
            <Table><TableHeader><TableRow><TableHead>Worker identity</TableHead><TableHead>Queue</TableHead><TableHead>Workflow tasks</TableHead><TableHead>Activity tasks</TableHead></TableRow></TableHeader>
              <TableBody>{paging.pageItems.map(w => <TableRow key={JSON.stringify([w.queue,w.worker])}>
                <TableCell className="font-mono">{w.worker || "Unspecified"}</TableCell>
                <TableCell><Link className="text-primary hover:underline" to={`/console/queues?queue=${encodeURIComponent(w.queue)}`}>{w.queue}</Link></TableCell>
                <TableCell>{w.workflow_tasks}</TableCell><TableCell>{w.activity_tasks}</TableCell>
              </TableRow>)}</TableBody>
            </Table>
            {rows.length > 25 && <div className="border-t px-4 py-2"><DataPagination {...paging} rowsOnPage={paging.pageItems.length} onPageChange={paging.setPage} onPageSizeChange={paging.setPageSize} /></div>}
          </>}
      </Card>
    </PageContainer>
  );
}
