import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Play, RefreshCw, Search, Workflow, X } from "lucide-react";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { DataPagination } from "../components/ui/DataPagination";
import { EmptyState } from "../components/ui/EmptyState";
import { Input } from "../components/ui/input";
import { PageContainer } from "../components/ui/PageContainer";
import { PageHeader } from "../components/ui/PageHeader";
import { SelectField } from "../components/ui/select";
import { TableSkeleton } from "../components/ui/TableSkeleton";
import { ErrorCard } from "../components/ErrorCard";
import { RunsTable } from "../feature/workflows/components/RunsTable";
import { StartWorkflowDialog } from "../feature/workflows/components/StartWorkflowDialog";
import { useWorkflows } from "../feature/workflows/hooks";
import { STATUS_LABEL, workflowLink } from "../feature/workflows/status";
import { useClientPagination } from "../hooks/useClientPagination";
import { useDebouncedValue } from "../hooks/useDebouncedValue";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { cn } from "../lib/utils";
import { RUN_STATUSES } from "../types/sutra.types";

const ALL = "ALL";
const BLOCKED = "BLOCKED";
const STATUS_OPTIONS = [
  { value: ALL, label: "All statuses" },
  ...RUN_STATUSES.map((s) => ({ value: s as string, label: STATUS_LABEL[s] })),
  { value: BLOCKED, label: "Blocked" },
];
const LIMIT_OPTIONS = [50, 100, 200, 500].map((n) => ({ value: n, label: `Latest ${n}` }));

function WorkflowsPage() {
  useDocumentTitle("Workflows");
  const [params, setParams] = useSearchParams();
  const [starting, setStarting] = useState(false);

  const requestedStatus = params.get("status");
  const status = STATUS_OPTIONS.find(o => o.value === requestedStatus)?.value ?? ALL;
  const requestedLimit = Number(params.get("limit"));
  const limit = LIMIT_OPTIONS.some(o => o.value === requestedLimit) ? requestedLimit : 100;
  const type = params.get("type") ?? "";
  const idPrefix = params.get("id_prefix") ?? "";
  const tag = params.get("tag") ?? "";
  const dType = useDebouncedValue(type, 350);
  const dPrefix = useDebouncedValue(idPrefix, 350);
  const dTag = useDebouncedValue(tag, 350);

  const setParam = (key: string, value: string | null) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (value) next.set(key, value);
        else next.delete(key);
        return next;
      },
      { replace: true },
    );

  const tagInvalid = dTag.trim() !== "" && !/^[^=]+=.*$/.test(dTag.trim());
  // The server understands status=BLOCKED (open runs whose code no longer matches).
  const filters = {
    status: status === ALL ? undefined : status,
    type: dType,
    idPrefix: dPrefix,
    tag: tagInvalid ? "" : dTag,
    limit,
  };
  const query = useWorkflows(filters);
  const runs = query.data ?? [];
  const { page, pageSize, pageItems, totalCount, setPage, setPageSize, resetPage } = useClientPagination(runs, 25);
  useEffect(resetPage, [status, dType, dPrefix, dTag, limit]);

  const filtered = status !== ALL || !!dType.trim() || !!dPrefix.trim() || !!dTag.trim();
  const clear = () => {
    setParams(prev => { const next = new URLSearchParams(prev); for (const key of ["status", "type", "id_prefix", "tag"]) next.delete(key); return next; }, { replace: true });
  };

  return (
    <PageContainer width="xl">
      <PageHeader
        title="Workflows"
        description="Find a run by ID, type, status or tag."
        actions={
          <Button permission="workflows.start" onClick={() => setStarting(true)}>
            <Play /> Start workflow
          </Button>
        }
      />

      <Card className="overflow-hidden">
        <div className="flex flex-wrap items-center gap-2 border-b px-4 py-3">
          <div className="relative min-w-[200px] flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={idPrefix} onChange={(e) => setParam("id_prefix", e.target.value)} placeholder="Workflow ID starts with…" aria-label="Workflow ID prefix" className="h-9 pl-8 font-mono" />
          </div>
          <SelectField label="Run status" value={status} onChange={(v) => setParam("status", v === ALL ? null : v)} options={STATUS_OPTIONS} className="h-9 w-[11rem]" />
          <Input value={type} onChange={(e) => setParam("type", e.target.value)} placeholder="Workflow type" aria-label="Workflow type" className="h-9 w-[11rem]" />
          <Input
            value={tag}
            onChange={(e) => setParam("tag", e.target.value)}
            placeholder="Tag key=value"
            aria-label="Tag filter as key=value"
            aria-invalid={tagInvalid}
            className={cn("h-9 w-[11rem] font-mono text-xs", tagInvalid && "border-destructive")}
            title={tagInvalid ? "Write the tag as key=value" : undefined}
          />
          <SelectField label="Maximum results" value={limit} onChange={(v) => setParam("limit", v === 100 ? null : String(v))} options={LIMIT_OPTIONS} className="h-9 w-[8.5rem]" />
          {filtered && (
            <Button variant="ghost" size="sm" onClick={clear}>
              <X /> Clear
            </Button>
          )}
          {idPrefix.trim() && <Button variant="outline" size="sm" asChild><Link to={workflowLink(idPrefix.trim()) + "?view=archived"}>Look up archive by exact ID</Link></Button>}
          <Button variant="ghost" size="sm" className="ml-auto" onClick={() => query.refetch()} disabled={query.isFetching} aria-label="Refresh">
            <RefreshCw className={cn(query.isFetching && "animate-spin")} />
          </Button>
        </div>

        {tagInvalid ? <p role="status" className="px-4 py-6 text-sm">Enter a tag as key=value to search.</p> : query.isLoading ? (
          <div className="p-4">
            <TableSkeleton rows={6} />
          </div>
        ) : query.isError ? (
          <div className="p-4">
            <ErrorCard title="Workflows couldn't be loaded" error={query.error} onRetry={() => query.refetch()} />
          </div>
        ) : runs.length === 0 ? (
          <div className="p-6">
            {filtered ? (
              <EmptyState
                title="No workflows match"
                description="Try another status, type, ID prefix or tag."
                action={
                  <Button variant="outline" size="sm" onClick={clear}>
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
            <RunsTable runs={pageItems} dimmed={query.isFetching} />
            <div className="border-t px-4 py-2">
              <DataPagination page={page} pageSize={pageSize} rowsOnPage={pageItems.length} totalCount={totalCount} onPageChange={setPage} onPageSizeChange={setPageSize} />
            </div>
          </>
        )}
      </Card>
      {runs.length >= limit && (
        <p className="text-center text-xs text-muted-foreground">
          Showing the latest {limit}. Narrow the filters or raise the limit to see older runs.
        </p>
      )}

      <StartWorkflowDialog open={starting} onOpenChange={setStarting} />
    </PageContainer>
  );
}

export default WorkflowsPage;
