import { useState } from "react";
import { Link } from "react-router-dom";
import { ChevronRight, Layers, RefreshCw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { DataPagination } from "@/components/ui/DataPagination";
import { EmptyState } from "@/components/ui/EmptyState";
import { PageContainer } from "@/components/ui/PageContainer";
import { PageHeader } from "@/components/ui/PageHeader";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { BulkProgress } from "@/feature/bulk/components/BulkProgress";
import { useBulkOperations } from "@/feature/bulk/hooks";
import { ACTION_LABEL, BULK_STATUS } from "@/feature/bulk/labels";
import { describeFilter } from "@/feature/workflows/search";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { formatDateTime, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";

const COLS = "grid-cols-[7rem_6rem_minmax(18rem,1.6fr)_minmax(16rem,1.3fr)_minmax(10rem,0.8fr)_8rem_1rem]";

export default function BulkOperationsPage() {
  useDocumentTitle("Bulk operations");
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(0);
  const [size, setSize] = useState(50);
  const q = useBulkOperations(cursors[page] || undefined, size);
  const ops = q.data?.operations ?? [];
  const next = q.data?.next;
  return (
    <PageContainer width="wide">
      <PageHeader
        title="Bulk operations"
        description="Cancel, terminate or signal many runs at once. Start one from the Workflows page: select runs, or act on everything a search matches."
        actions={
          <>
            <Button variant="outline" size="sm" asChild>
              <Link to="/console/workflows">Go to Workflows search</Link>
            </Button>
            <Button variant="ghost" size="sm" onClick={() => q.refetch()} disabled={q.isFetching} aria-label="Refresh">
              <RefreshCw className={cn(q.isFetching && "animate-spin")} />
            </Button>
          </>
        }
      />
      <Card className="overflow-hidden">
        {q.isError && !q.data ? (
          <div className="p-4">
            <ErrorCard title="Bulk operations couldn't be loaded" error={q.error} onRetry={() => q.refetch()} />
          </div>
        ) : !q.data ? (
          <div className="p-4">
            <TableSkeleton rows={5} />
          </div>
        ) : ops.length === 0 ? (
          <div className="p-6">
            <EmptyState icon={<Layers />} title="No bulk operations yet" description="Select runs on the Workflows page, or use a search, then choose a bulk action." />
          </div>
        ) : (
          <>
            <div className={cn("grid gap-4 border-b bg-muted/40 px-5 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground", COLS)}>
              <span>Status</span>
              <span>Action</span>
              <span>Runs and reason</span>
              <span>Progress</span>
              <span>Created</span>
              <span className="text-right">Rate</span>
              <span />
            </div>
            <ul className="divide-y">
              {ops.map((o) => {
                const st = BULK_STATUS[o.status] ?? { label: o.status, variant: "slate" as const };
                const scope = o.run_ids?.length ? `${formatNumber(o.run_ids.length)} selected runs` : describeFilter(o.filter).join(" · ") || "All open runs";
                return (
                  <li key={o.id}>
                    <Link to={`/console/bulk/${encodeURIComponent(o.id)}`} className={cn("grid items-center gap-4 px-5 py-3 text-xs hover:bg-accent/40", COLS)}>
                      <span>
                        <Badge variant={st.variant} animated={o.status === "RUNNING"}>
                          {st.label}
                        </Badge>
                      </span>
                      <span className="font-medium">
                        {ACTION_LABEL[o.action] ?? o.action}
                        {o.signal_name && <span className="block font-mono text-[11px] text-muted-foreground">{o.signal_name}</span>}
                      </span>
                      <span className="min-w-0">
                        <span className="block truncate" title={scope}>
                          {scope}
                        </span>
                        <span className="block truncate text-muted-foreground" title={o.reason}>
                          “{o.reason}”
                        </span>
                      </span>
                      <BulkProgress op={o} />
                      <span title={formatDateTime(o.created_at)}>
                        <RelativeTime value={o.created_at} />
                        <span className="block truncate text-muted-foreground">by {o.created_by}</span>
                      </span>
                      <span className="text-right tabular-nums text-muted-foreground">{o.rate}/s</span>
                      <ChevronRight className="h-4 w-4 text-muted-foreground" />
                    </Link>
                  </li>
                );
              })}
            </ul>
            <div className="border-t px-4 py-2">
              <DataPagination
                page={page}
                pageSize={size}
                rowsOnPage={ops.length}
                hasNext={!!next}
                sizes={[25, 50, 100]}
                onPageChange={(p) => {
                  if (p > page && next) setCursors((c) => [...c.slice(0, page + 1), next]);
                  setPage(p);
                }}
                onPageSizeChange={(n) => {
                  setSize(n);
                  setCursors([""]);
                  setPage(0);
                }}
              />
            </div>
          </>
        )}
      </Card>
    </PageContainer>
  );
}
