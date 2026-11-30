import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { Hash, Layers, Link2, Play, RefreshCw, Workflow, X } from "lucide-react";
import { toast } from "sonner";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { DataPagination } from "../components/ui/DataPagination";
import { EmptyState } from "../components/ui/EmptyState";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { SelectField } from "../components/ui/select";
import { TableSkeleton } from "../components/ui/TableSkeleton";
import { ErrorCard } from "../components/ErrorCard";
import { BulkActionDialog, type BulkTarget } from "../feature/bulk/components/BulkActionDialog";
import { useAccess } from "../feature/auth/permissions";
import { SearchFilters } from "../feature/workflows/components/SearchFilters";
import { SearchRunsTable } from "../feature/workflows/components/SearchRunsTable";
import { StartWorkflowDialog } from "../feature/workflows/components/StartWorkflowDialog";
import { useSearchRuns } from "../feature/workflows/hooks";
import { restoreWorkflowPaging, type WorkflowPaging } from "../feature/workflows/paging";
import { useNamespace } from "../feature/namespace/namespaceStore";
import { ORDERS, PAGE_SIZES, countText, hasFilters, parseSearchParams, toRunFilter, toSearchParams, type SearchState } from "../feature/workflows/search";
import { workflowLink } from "../feature/workflows/status";
import { useDebouncedValue } from "../hooks/useDebouncedValue";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { formatNumber } from "../lib/format";
import { cn } from "../lib/utils";
import { BULK_LIMITS, type Run, type SearchOrder } from "../types/sutra.types";

function WorkflowsPage() {
  useDocumentTitle("Workflows");
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const namespace = useNamespace();
  const [starting, setStarting] = useState(false);
  const canBulk = useAccess("workflows.bulk");

  // The URL is the source of truth, so a search can be shared or bookmarked.
  const search = useMemo(() => parseSearchParams(params), [params]);

  // Typing changes the URL at once; the request waits until typing pauses.
  const urlKey = useDebouncedValue(toSearchParams({ ...search, size: 50, order: "created_desc", count: false }).toString(), 350);
  const [refreshTick, setRefreshTick] = useState(0);
  // Moving presets ("last 24h") are fixed to a moment when the filter changes or on Refresh.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const now = useMemo(() => Date.now(), [urlKey, refreshTick]);
  const filter = useMemo(() => toRunFilter(parseSearchParams(new URLSearchParams(urlKey)), now), [urlKey, now]);

  // Server cursor paging: cursors[i] opens page i. Save the trail on this
  // history entry so returning from a run restores the same result page.
  const pageKey = `${namespace}|${urlKey}|${search.order}|${search.size}`;
  const [paging, setPaging] = useState<WorkflowPaging>(() => restoreWorkflowPaging(location.state, pageKey));
  const activePaging = paging.key === pageKey ? paging : restoreWorkflowPaging(null, pageKey);
  const { page, cursors } = activePaging;
  useEffect(() => {
    if (paging.key !== pageKey) setPaging(restoreWorkflowPaging(null, pageKey));
  }, [pageKey, paging.key]);
  const setSearch = (next: SearchState) => setParams(toSearchParams(next), { replace: true, state: { workflowsPaging: activePaging } });

  const query = useSearchRuns(filter, { order: search.order, limit: search.size, cursor: cursors[page] || undefined, count: search.count && page === 0 });
  const runs = query.data?.runs ?? [];
  const next = query.data?.next;
  // Keep the count from the first page while paging on.
  const countRef = useRef<{ key: string; count: number; capped?: boolean } | null>(activePaging.count ? { key: pageKey, ...activePaging.count } : null);
  if (query.data?.count !== undefined && page === 0 && !query.isPlaceholderData) countRef.current = { key: pageKey, count: query.data.count, capped: query.data.count_capped };
  const count = search.count && countRef.current?.key === pageKey ? countRef.current : null;

  // Selection for bulk actions survives paging (by run ID).
  const [selected, setSelected] = useState<Map<string, Run>>(new Map());
  const [bulkTarget, setBulkTarget] = useState<BulkTarget | null>(null);
  const toggle = (r: Run) =>
    setSelected((prev) => {
      const n = new Map(prev);
      if (n.has(r.run_id)) n.delete(r.run_id);
      else n.set(r.run_id, r);
      return n;
    });
  const togglePage = (on: boolean) =>
    setSelected((prev) => {
      const n = new Map(prev);
      for (const r of runs) {
        if (on) n.set(r.run_id, r);
        else n.delete(r.run_id);
      }
      return n;
    });

  const filtered = hasFilters(search);
  const goTo = (p: number) => {
    const trail = p > page && next ? [...cursors.slice(0, page + 1), next] : cursors;
    const nextPaging: WorkflowPaging = { key: pageKey, page: p, cursors: trail, count: countRef.current?.key === pageKey ? { count: countRef.current.count, capped: countRef.current.capped } : undefined };
    setPaging(nextPaging);
    navigate(`${location.pathname}${location.search}`, { replace: true, state: { workflowsPaging: nextPaging } });
  };

  return (
    <PageContainer width="wide">
      <PageHeader
        title="Workflows"
        description="Search runs by status, type, queue, tags, time and more. The search is in the page link, so you can share or bookmark it."
        actions={
          <>
            <Button
              variant="outline"
              onClick={() => {
                void navigator.clipboard?.writeText(window.location.href).then(() => toast.success("Link to this search copied"));
              }}
            >
              <Link2 /> Copy link
            </Button>
            <Button permission="workflows.start" onClick={() => setStarting(true)}>
              <Play /> Start workflow
            </Button>
          </>
        }
      />

      <Card className="overflow-hidden">
        <div className="space-y-3 border-b px-4 py-3">
          <SearchFilters value={search} onChange={setSearch} />
          <div className="flex flex-wrap items-center gap-2">
            <SelectField label="Order" value={search.order} onChange={(v) => setSearch({ ...search, order: v as SearchOrder })} options={ORDERS} className="h-8 w-[11rem]" />
            <Button variant={search.count ? "secondary" : "outline"} size="sm" onClick={() => setSearch({ ...search, count: !search.count })} aria-pressed={search.count}>
              <Hash /> {search.count ? "Counting matches" : "Count matches"}
            </Button>
            <span className="text-sm text-muted-foreground" role="status">
              {search.count ? (count ? <><span className="font-semibold text-foreground">{countText(count.count, count.capped)}</span> runs match</> : "Counting…") : null}
            </span>
            {search.idPrefix.trim() && (
              <Button variant="ghost" size="sm" asChild>
                <Link to={workflowLink(search.idPrefix.trim()) + "?view=archived"}>Look up archive by exact ID</Link>
              </Button>
            )}
            <div className="ml-auto flex items-center gap-2">
              {canBulk && (
                <Button variant="outline" size="sm" onClick={() => setBulkTarget({ kind: "filter", filter })} title="Cancel, terminate or signal every open run that matches this search">
                  <Layers /> Bulk action on all matching…
                </Button>
              )}
              <Button variant="ghost" size="sm" onClick={() => { setRefreshTick((t) => t + 1); void query.refetch(); }} disabled={query.isFetching} aria-label="Refresh">
                <RefreshCw className={cn(query.isFetching && "animate-spin")} />
              </Button>
            </div>
          </div>
        </div>

        {canBulk && selected.size > 0 && (
          <div className="flex flex-wrap items-center gap-3 border-b bg-primary/[0.06] px-4 py-2 text-sm">
            <span>
              <span className="font-semibold">{formatNumber(selected.size)}</span> run{selected.size === 1 ? "" : "s"} selected
            </span>
            <Button size="sm" onClick={() => setBulkTarget({ kind: "selected", runs: [...selected.values()] })} disabled={selected.size > BULK_LIMITS.maxRunIds}>
              <Layers /> Bulk action on selected…
            </Button>
            {selected.size > BULK_LIMITS.maxRunIds && <span className="text-xs text-destructive">At most {BULK_LIMITS.maxRunIds} selected runs; use "all matching" instead.</span>}
            <Button variant="link" size="sm" onClick={() => setBulkTarget({ kind: "filter", filter })}>
              or act on all {count ? countText(count.count, count.capped) : ""} matching this search
            </Button>
            <Button variant="ghost" size="sm" className="ml-auto" onClick={() => setSelected(new Map())}>
              <X /> Clear selection
            </Button>
          </div>
        )}

        {query.isError && !query.data ? (
          <div className="p-4">
            <ErrorCard title="Workflows couldn't be loaded" error={query.error} onRetry={() => query.refetch()} />
          </div>
        ) : !query.data ? (
          <div className="p-4">
            <TableSkeleton rows={8} />
          </div>
        ) : runs.length === 0 ? (
          <div className="p-6">
            {filtered ? (
              <EmptyState
                title="No workflows match"
                description="Try another status, type, time range or tag."
                action={
                  <Button variant="outline" size="sm" onClick={() => setSearch({ ...parseSearchParams(new URLSearchParams()), order: search.order, size: search.size })}>
                    Clear filters
                  </Button>
                }
              />
            ) : (
              <EmptyState
                icon={<Workflow />}
                title="No workflows yet"
                description="Start one from your code with the Sutra SDK, or use Start workflow above."
                action={
                  <Button permission="workflows.start" size="sm" onClick={() => setStarting(true)}>
                    <Play /> Start workflow
                  </Button>
                }
              />
            )}
          </div>
        ) : (
          <>
            <div className="overflow-x-auto">
              <SearchRunsTable
                runs={runs}
                selectable={canBulk}
                selected={new Set(selected.keys())}
                onToggle={toggle}
                onTogglePage={togglePage}
                dimmed={query.isFetching && query.isPlaceholderData}
                returnTo={`${location.pathname}${location.search}`}
                returnPaging={activePaging}
              />
            </div>
            <div className="border-t px-4 py-2">
              <DataPagination
                page={page}
                pageSize={search.size}
                rowsOnPage={runs.length}
                totalCount={count && !count.capped ? count.count : undefined}
                hasNext={!!next}
                sizes={PAGE_SIZES}
                isFetching={query.isFetching && query.isPlaceholderData}
                onPageChange={goTo}
                onPageSizeChange={(n) => setSearch({ ...search, size: n })}
              />
            </div>
          </>
        )}
      </Card>
      {query.isError && query.data && <ErrorCard title="Refresh failed. Showing the last results." error={query.error} onRetry={() => query.refetch()} />}

      <StartWorkflowDialog open={starting} onOpenChange={setStarting} />
      <BulkActionDialog target={bulkTarget} open={!!bulkTarget} onOpenChange={(o) => !o && setBulkTarget(null)} />
    </PageContainer>
  );
}

export default WorkflowsPage;
