import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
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
import { STATUS_LABEL } from "../feature/workflows/status";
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

  const status = params.get("status") || ALL;
  const limit = Number(params.get("limit")) || 100;
  const [type, setType] = useState(params.get("type") ?? "");
  const [idPrefix, setIdPrefix] = useState(params.get("id_prefix") ?? "");
  const [tag, setTag] = useState(params.get("tag") ?? "");
  const dType = useDebouncedValue(type, 350);
  const dPrefix = useDebouncedValue(idPrefix, 350);
  const dTag = useDebouncedValue(tag, 350);

  // Keep the text filters in the URL so a filtered view can be shared.
  useEffect(() => {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [k, v] of [["type", dType], ["id_prefix", dPrefix], ["tag", dTag]] as const) {
          if (v.trim()) next.set(k, v.trim());
          else next.delete(k);
        }
        return next;
      },
      { replace: true },
    );
  }, [dType, dPrefix, dTag, setParams]);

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
  const runs = useMemo(() => {
    const all = query.data ?? [];
    return all;
  }, [query.data, status]);
  const { page, pageSize, pageItems, totalCount, setPage, setPageSize, resetPage } = useClientPagination(runs, 25);
  useEffect(resetPage, [status, dType, dPrefix, dTag, limit]);

  const filtered = status !== ALL || !!dType.trim() || !!dPrefix.trim() || !!dTag.trim();
  const clear = () => {
    setType("");
    setIdPrefix("");
    setTag("");
    setParam("status", null);
  };

  return (
    <PageContainer width="xl">
      <PageHeader
        eyebrow="Runs"
        title="Workflows"
        description="Every workflow run in this namespace, newest first. Click a row to see its timeline."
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
            <Input value={idPrefix} onChange={(e) => setIdPrefix(e.target.value)} placeholder="Workflow ID starts with…" aria-label="Workflow ID prefix" className="h-9 pl-8 font-mono" />
          </div>
          <SelectField value={status} onChange={(v) => setParam("status", v === ALL ? null : v)} options={STATUS_OPTIONS} className="h-9 w-[11rem]" />
          <Input value={type} onChange={(e) => setType(e.target.value)} placeholder="Workflow type" aria-label="Workflow type" className="h-9 w-[11rem]" />
          <Input
            value={tag}
            onChange={(e) => setTag(e.target.value)}
            placeholder="Tag key=value"
            aria-label="Tag filter as key=value"
            aria-invalid={tagInvalid}
            className={cn("h-9 w-[11rem] font-mono text-xs", tagInvalid && "border-destructive")}
            title={tagInvalid ? "Write the tag as key=value" : undefined}
          />
          <SelectField value={limit} onChange={(v) => setParam("limit", v === 100 ? null : String(v))} options={LIMIT_OPTIONS} className="h-9 w-[8.5rem]" />
          {filtered && (
            <Button variant="ghost" size="sm" onClick={clear}>
              <X /> Clear
            </Button>
          )}
          <Button variant="ghost" size="sm" className="ml-auto" onClick={() => query.refetch()} disabled={query.isFetching} aria-label="Refresh">
            <RefreshCw className={cn(query.isFetching && "animate-spin")} />
          </Button>
        </div>

        {query.isLoading ? (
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
            <RunsTable runs={pageItems} dimmed={query.isFetching && query.isPlaceholderData} />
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
