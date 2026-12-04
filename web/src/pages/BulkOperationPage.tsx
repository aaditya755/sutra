import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { ArrowRight, Inbox, RefreshCw, XCircle } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { DataPagination } from "@/components/ui/DataPagination";
import { DetailPageSkeleton } from "@/components/ui/DetailPageSkeleton";
import { EmptyState } from "@/components/ui/EmptyState";
import { PageContainer } from "@/components/ui/PageContainer";
import { Segmented } from "@/components/ui/segmented";
import { Stat } from "@/components/ui/Stat";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { DetailHeader } from "@/components/DetailHeader";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { SectionCard } from "@/components/SectionCard";
import { BulkProgress } from "@/feature/bulk/components/BulkProgress";
import { useBulkActions, useBulkItems, useBulkOperation } from "@/feature/bulk/hooks";
import { ACTION_LABEL, BULK_STATUS, ITEM_STATUS, bulkDone, bulkEta } from "@/feature/bulk/labels";
import { describeFilter, toSearchParams, EMPTY_SEARCH } from "@/feature/workflows/search";
import { workflowLink } from "@/feature/workflows/status";
import { useDocumentTitle } from "@/hooks/useDocumentTitle";
import { durationBetween, formatDateTime, formatDuration, formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import { ApiError } from "@/services/api";
import type { RunFilter } from "@/types/sutra.types";

type ItemFilter = "all" | "PENDING" | "SUCCEEDED" | "SKIPPED" | "FAILED";

/** A filter back into a Workflows search link (presets are already fixed times). */
function searchLink(f: RunFilter): string {
  const p = toSearchParams({
    ...EMPTY_SEARCH,
    statuses: f.status ?? [],
    types: f.type ?? [],
    queue: f.queue ?? "",
    idPrefix: f.id_prefix ?? "",
    runId: f.run_id ?? "",
    tags: Object.entries(f.tags ?? {}),
    created: { after: f.created_after, before: f.created_before },
    closed: { after: f.closed_after, before: f.closed_before },
    scheduleId: f.schedule_id ?? "",
    parentRunId: f.parent_run_id ?? "",
    concurrencyKey: f.concurrency_key ?? "",
    hasTaskError: f.has_task_error === undefined ? "" : f.has_task_error ? "true" : "false",
  });
  return `/console/workflows?${p}`;
}

export default function BulkOperationPage() {
  const { id = "" } = useParams<{ id: string }>();
  useDocumentTitle(`Bulk operation ${id.slice(0, 8)}`);
  const q = useBulkOperation(id);
  const actions = useBulkActions();
  const [confirm, setConfirm] = useState(false);
  const [status, setStatus] = useState<ItemFilter>("all");
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(0);
  const [size, setSize] = useState(50);
  const op = q.data;
  const running = op?.status === "RUNNING" || op?.status === "PENDING";
  const items = useBulkItems(id, { status: status === "all" ? undefined : status, cursor: cursors[page] || undefined, limit: size }, !!running);

  if (q.isLoading) return <DetailPageSkeleton cards={2} />;
  if (q.isError || !op) {
    const missing = q.error instanceof ApiError && q.error.status === 404;
    return (
      <PageContainer width="wide">
        {missing ? (
          <EmptyState icon={<Inbox />} title="Bulk operation not found" description={`There is no bulk operation "${id}" in this namespace.`} action={<Button variant="outline" size="sm" asChild><Link to="/console/bulk">All bulk operations</Link></Button>} />
        ) : (
          <ErrorCard title="This bulk operation couldn't be loaded" error={q.error} onRetry={() => q.refetch()} />
        )}
      </PageContainer>
    );
  }

  const st = BULK_STATUS[op.status] ?? { label: op.status, variant: "slate" as const };
  const eta = running ? bulkEta(op) : null;
  const conditions = describeFilter(op.filter);
  const list = items.data?.items ?? [];
  const resetPaging = () => {
    setCursors([""]);
    setPage(0);
  };

  return (
    <PageContainer width="wide">
      <DetailHeader
        pid={`Bulk operation ${op.id}`}
        title={
          <span>
            {ACTION_LABEL[op.action] ?? op.action} {formatNumber(op.total)} runs
            {op.signal_name && <span className="ml-2 font-mono text-lg text-muted-foreground">“{op.signal_name}”</span>}
          </span>
        }
        badges={
          <Badge variant={st.variant} animated={op.status === "RUNNING"}>
            {st.label}
          </Badge>
        }
        description={<>Reason: “{op.reason}”{running ? " · live, refreshes every 2 seconds" : ""}</>}
        actions={
          <>
            <Button variant="ghost" size="icon" onClick={() => { void q.refetch(); void items.refetch(); }} aria-label="Refresh">
              <RefreshCw className={cn(q.isFetching && "animate-spin")} />
            </Button>
            {running && (
              <Button permission="workflows.bulk" variant="destructiveOutline" onClick={() => setConfirm(true)}>
                <XCircle /> Cancel operation
              </Button>
            )}
          </>
        }
      />

      <div className="grid items-start gap-6 @[85rem]:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)]">
        <Card className="space-y-4 p-5">
          <div className="flex items-end justify-between gap-4">
            <div>
              <p className="text-xs font-medium text-muted-foreground">Progress</p>
              <p className="font-display text-3xl font-semibold tabular-nums">{Math.round(bulkDone(op) * 100)}%</p>
            </div>
            {eta !== null && <p className="text-sm text-muted-foreground">about {formatDuration(eta)} left at {op.rate}/s</p>}
          </div>
          <BulkProgress op={op} />
          <dl className="grid grid-cols-4 gap-4 border-t pt-4">
            {(
              [
                ["Succeeded", op.succeeded, "text-success"],
                ["Skipped", op.skipped, ""],
                ["Failed", op.failed, op.failed ? "text-destructive" : ""],
                ["Pending", op.pending, op.pending ? "text-info" : ""],
              ] as const
            ).map(([label, n, cls]) => (
              <div key={label}>
                <dt className="text-xs text-muted-foreground">{label}</dt>
                <dd className={cn("font-display text-xl font-semibold tabular-nums", cls)}>{formatNumber(n)}</dd>
              </div>
            ))}
          </dl>
        </Card>
        <Card className="grid grid-cols-2 gap-x-6 gap-y-4 p-5 lg:grid-cols-3">
          <Stat label="Action" value={ACTION_LABEL[op.action] ?? op.action} />
          <Stat label="Rate" value={`${op.rate} runs/s`} />
          <Stat label="Max runs" value={formatNumber(op.max_runs)} />
          <Stat label="Created by" value={op.created_by} mono />
          <Stat label="Created" value={<RelativeTime value={op.created_at} />} title={formatDateTime(op.created_at)} />
          <Stat
            label={op.finished_at ? "Took" : "Running for"}
            value={op.started_at ? formatDuration(durationBetween(op.started_at, op.finished_at)) : "Not started"}
          />
          {op.canceled_by && <Stat label="Canceled by" value={op.canceled_by} mono />}
          <Stat label="Request ID" value={op.request_id} mono copy={op.request_id} title={op.request_id} />
        </Card>
      </div>

      <SectionCard
        title="Which runs"
        actions={
          op.filter && (
            <Button variant="ghost" size="xs" asChild>
              <Link to={searchLink(op.filter)}>
                Open as a search <ArrowRight />
              </Link>
            </Button>
          )
        }
      >
        {op.run_ids?.length ? (
          <p className="text-sm">{formatNumber(op.run_ids.length)} runs picked by hand. Runs that had already closed were skipped.</p>
        ) : conditions.length ? (
          <div className="flex flex-wrap gap-1.5">
            <span className="text-sm text-muted-foreground">Open runs where</span>
            {conditions.map((c) => (
              <span key={c} className="rounded bg-muted px-2 py-0.5 text-sm">
                {c}
              </span>
            ))}
          </div>
        ) : (
          <p className="text-sm text-warning">Every open run in the namespace.</p>
        )}
        <p className="mt-2 text-xs text-muted-foreground">The list of runs was fixed when the operation started; runs that match later are not included.</p>
      </SectionCard>

      <SectionCard
        title="Runs in this operation"
        padded={false}
        actions={
          <Segmented
            label="Item status"
            value={status}
            onChange={(v) => {
              setStatus(v);
              resetPaging();
            }}
            options={[
              { value: "all", label: "All" },
              { value: "PENDING", label: `Pending (${formatNumber(op.pending)})` },
              { value: "SUCCEEDED", label: `Succeeded (${formatNumber(op.succeeded)})` },
              { value: "SKIPPED", label: `Skipped (${formatNumber(op.skipped)})` },
              { value: "FAILED", label: `Failed (${formatNumber(op.failed)})` },
            ]}
          />
        }
      >
        {items.isError && !items.data ? (
          <div className="p-4">
            <ErrorCard title="Items couldn't be loaded" error={items.error} onRetry={() => items.refetch()} />
          </div>
        ) : !items.data ? (
          <div className="p-4">
            <TableSkeleton rows={5} />
          </div>
        ) : list.length === 0 ? (
          <p className="px-5 py-8 text-center text-sm text-muted-foreground">No runs with this status.</p>
        ) : (
          <>
            <div className="grid grid-cols-[4rem_minmax(18rem,1.5fr)_minmax(16rem,1fr)_8rem_minmax(12rem,1.4fr)_8rem] gap-4 border-b bg-muted/40 px-5 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
              <span>#</span>
              <span>Workflow ID</span>
              <span>Run ID</span>
              <span>Result</span>
              <span>Why</span>
              <span>Done</span>
            </div>
            <ul className={cn("divide-y", items.isFetching && items.isPlaceholderData && "opacity-60")}>
              {list.map((it) => {
                const ist = ITEM_STATUS[it.status] ?? { label: it.status, variant: "slate" as const };
                return (
                  <li key={it.seq} className="grid grid-cols-[4rem_minmax(18rem,1.5fr)_minmax(16rem,1fr)_8rem_minmax(12rem,1.4fr)_8rem] items-center gap-4 px-5 py-2 text-xs">
                    <span className="tabular-nums text-muted-foreground">{it.seq}</span>
                    <Link to={workflowLink(it.workflow_id, it.run_id)} className="truncate font-mono text-[13px] font-medium hover:underline" title={it.workflow_id}>
                      {it.workflow_id}
                    </Link>
                    <span className="truncate font-mono text-muted-foreground" title={it.run_id}>
                      {it.run_id}
                    </span>
                    <span>
                      <Badge variant={ist.variant}>{ist.label}</Badge>
                    </span>
                    <span className={cn("truncate", it.status === "FAILED" ? "text-destructive" : "text-muted-foreground")} title={it.error}>
                      {it.error || "—"}
                    </span>
                    <span className="text-muted-foreground" title={formatDateTime(it.done_at)}>
                      <RelativeTime value={it.done_at} empty="—" />
                    </span>
                  </li>
                );
              })}
            </ul>
            <div className="border-t px-4 py-2">
              <DataPagination
                page={page}
                pageSize={size}
                rowsOnPage={list.length}
                hasNext={!!items.data.next}
                sizes={[50, 100, 250]}
                onPageChange={(p) => {
                  const nx = items.data?.next;
                  if (p > page && nx) setCursors((c) => [...c.slice(0, page + 1), nx]);
                  setPage(p);
                }}
                onPageSizeChange={(n) => {
                  setSize(n);
                  resetPaging();
                }}
              />
            </div>
          </>
        )}
      </SectionCard>

      <ConfirmDialog
        open={confirm}
        title="Cancel this bulk operation?"
        description={`No more runs are touched. The ${formatNumber(op.succeeded + op.skipped + op.failed)} runs already handled stay as they are; the ${formatNumber(op.pending)} pending ones are left alone.`}
        confirmLabel="Cancel operation"
        tone="danger"
        permission="workflows.bulk"
        loading={actions.cancel.isPending}
        onConfirm={() => actions.cancel.mutate(op.id, { onSuccess: () => setConfirm(false) })}
        onCancel={() => setConfirm(false)}
      />
    </PageContainer>
  );
}
