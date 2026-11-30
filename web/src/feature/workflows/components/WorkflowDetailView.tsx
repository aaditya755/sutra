import { PagedList } from "@/components/ui/PagedList";
import { useState, type ReactNode } from "react";
import { Link, useLocation, useSearchParams } from "react-router-dom";
import { getWorkflowListReturn } from "../paging";
import { Ban, GanttChart, Inbox, List, Mail, OctagonX, RefreshCw, RotateCcw, Waypoints, XCircle } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { DetailPageSkeleton } from "@/components/ui/DetailPageSkeleton";
import { EmptyState } from "@/components/ui/EmptyState";
import { Segmented } from "@/components/ui/segmented";
import { Stat } from "@/components/ui/Stat";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { DetailHeader } from "@/components/DetailHeader";
import { ErrorBlock, JsonView } from "@/components/JsonView";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { SectionCard } from "@/components/SectionCard";
import { formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Run } from "@/types/sutra.types";
import { ApiError } from "@/services/api";
import { useArchivedRuns, useChildren, useHistory, usePendingActivities, useRun, useRunSummary, useRunsOfWorkflow, useSignals, useWorkflowActions } from "../hooks";
import { isOpen, workflowLink } from "../status";
import { ArchivedRunsTable } from "./ArchivedRunsTable";
import { ReasonDialog } from "./ReasonDialog";
import { RunsTable } from "./RunsTable";
import { RunStatusCell } from "./RunStatusBadge";
import { SignalDialog } from "./SignalDialog";
import { SignalsTable } from "./SignalsTable";
import { StepThread } from "./StepThread";
import { EventHistory } from "./EventHistory";
import { PendingActivities } from "./PendingActivities";
import { RunSummaryStrip, WaitingOnPanel } from "./RunSummaryPanel";
import { TimeAxis } from "./TimeAxis";
import { deadlineNear } from "../diagnostics";

const tabs = ["timeline", "pending", "events", "input", "result", "state", "signals", "runs", "archived"];

export function WorkflowDetailView({ workflowId, runId }: { workflowId: string; runId?: string }) {
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const workflowReturn = getWorkflowListReturn(location.state);
  const requested = params.get("view") ?? "timeline";
  const tab = tabs.includes(requested) ? requested : "timeline";
  const runQuery = useRun(workflowId, runId, ["input", "result", "state"].includes(tab) ? tab : "summary");
  const run = runQuery.data;
  const live = isOpen(run?.status);
  const setTab = (view: string) => setParams(prev => {
    const next = new URLSearchParams(prev);
    next.set("view", view);
    next.delete("step");
    if (run) next.set("run_id", run.run_id);
    return next;
  }, { state: location.state });

  const timelineLayout = params.get("layout") === "axis" ? "axis" : "list";
  const focusStep = Number(params.get("step")) || undefined;
  /** A link to one step in the timeline list, keeping this run selected. */
  const stepLink = (seq: number) => `?${new URLSearchParams({ ...(run ? { run_id: run.run_id } : {}), view: "timeline", step: String(seq) })}`;
  const pendingLink = `?${new URLSearchParams({ ...(run ? { run_id: run.run_id } : {}), view: "pending" })}`;
  const setLayout = (layout: string) => setParams(prev => {
    const next = new URLSearchParams(prev);
    next.set("layout", layout);
    return next;
  }, { state: location.state });

  const summary = useRunSummary(workflowId, run?.run_id);
  const pending = usePendingActivities(workflowId, run?.run_id, live, tab === "pending");
  const history = useHistory(workflowId, run?.run_id, tab === "timeline" || tab === "events");
  const children = useChildren(workflowId, run?.run_id, !!run && (tab === "timeline" || tab === "runs"));
  const signals = useSignals(workflowId, run?.run_id, live, !!run && tab === "signals");
  const runs = useRunsOfWorkflow(workflowId, tab === "runs");
  const missing = runQuery.error instanceof ApiError && runQuery.error.status === 404;
  const archived = useArchivedRuns(workflowId, missing || tab === "archived");

  if (runQuery.isLoading) return <DetailPageSkeleton cards={2} />;
  if (runQuery.isError || !run) {
    return missing ? (
      <Card>
        <CardContent className="pt-6">
          <EmptyState
            icon={<Inbox />}
            title="Live run not found"
            description={`The selected run of "${workflowId}" has no live record in this namespace.`}
            action={
              <Button variant="outline" size="sm" asChild>
                <Link to={workflowReturn?.to ?? "/console/workflows"} state={workflowReturn ? { workflowsPaging: workflowReturn.paging } : undefined}>Back to workflows</Link>
              </Button>
            }
          />
          {archived.isLoading ? <TableSkeleton rows={2} /> : archived.isError ? <ErrorCard title="Archive lookup failed" error={archived.error} onRetry={() => archived.refetch()} /> :
            archived.data?.length ? <TabSection title="Archived runs"><PagedList items={archived.data} label="Archived runs" renderPage={items => <ArchivedRunsTable runs={items} />} /></TabSection> : <p className="text-center text-sm text-muted-foreground">No archived runs found for this workflow ID.</p>}
        </CardContent>
      </Card>
    ) : (
      <ErrorCard title="This workflow couldn't be loaded" error={runQuery.error} onRetry={() => runQuery.refetch()} />
    );
  }

  const steps = history.data?.steps ?? [];
  const now = Date.now();
  const pendingCount = summary.data?.pending_activities?.length ?? 0;
  const waiting = !!summary.data && isOpen(run.status) && ((summary.data.blockers?.length ?? 0) > 0 || deadlineNear(run, now));

  return (
    <div className="space-y-6">
      <RunHeader key={run.run_id} run={run} refreshing={runQuery.isFetching} onRefresh={() => {
        void runQuery.refetch();
        void summary.refetch();
        if (tab === "timeline" || tab === "events") void history.refetch();
        if (tab === "pending") void pending.refetch();
        if (tab === "signals") void signals.refetch();
        if (tab === "archived") void archived.refetch();
        if (tab === "runs") { void runs.refetch(); void children.refetch(); }
      }} />

      {run.blocked && <BlockedBanner run={run} />}
      {!run.blocked && run.task_error && isOpen(run.status) && (
        <Alert variant="warning">
          <AlertTitle>The last workflow task failed</AlertTitle>
          <AlertDescription>
            <p>Sutra will retry it. The error was:</p>
            <p className="mt-1 font-mono text-xs break-all">
              {run.task_error.type ? `${run.task_error.type}: ` : ""}
              {run.task_error.message}
            </p>
          </AlertDescription>
        </Alert>
      )}
      {run.error && <ErrorBlock error={run.error} title="Workflow error" />}

      {/* On wide screens the "Waiting on" panel and the summary sit side by side. */}
      {waiting ? (
        <div className="grid items-start gap-6 @[85rem]:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)]">
          <WaitingOnPanel summary={summary.data!} stepLink={stepLink} pendingLink={pendingLink} />
          <RunSummaryStrip run={run} summary={summary.data} side />
        </div>
      ) : (
        <RunSummaryStrip run={run} summary={summary.data} />
      )}

      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_17rem] @[110rem]:grid-cols-[minmax(0,1fr)_20rem]">
      <Tabs activationMode="manual" value={tab} onValueChange={setTab} className="min-w-0 xl:order-1">
        <div className="overflow-x-auto pb-1">
          <TabsList className="w-full justify-start gap-0 [&>button]:px-2.5">
            <TabsTrigger value="timeline">
              Timeline
              {steps.length ? <span className="rounded-full bg-thread/15 px-1.5 text-[11px] text-thread-strong dark:text-thread">{steps.length}</span> : null}
            </TabsTrigger>
            <TabsTrigger value="pending">
              Pending activities
              {pendingCount ? <span className="rounded-full bg-warning/15 px-1.5 text-[11px] text-warning">{formatNumber(pendingCount)}</span> : null}
            </TabsTrigger>
            <TabsTrigger value="events">
              Event history
              {summary.data ? <span className="rounded-full bg-muted px-1.5 text-[11px] text-muted-foreground">{formatNumber(summary.data.event_count)}</span> : null}
            </TabsTrigger>
            <TabsTrigger value="input">Input</TabsTrigger>
            <TabsTrigger value="result">Result</TabsTrigger>
            <TabsTrigger value="state">State</TabsTrigger>
            <TabsTrigger value="signals">Signals</TabsTrigger>
            <TabsTrigger value="runs">Runs</TabsTrigger>
            <TabsTrigger value="archived">Archived runs</TabsTrigger>
          </TabsList>
        </div>

        <TabsContent value="timeline" className="mt-4 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Segmented label="Timeline layout" value={timelineLayout} onChange={setLayout}
              options={[{ value: "list", label: "List", icon: List }, { value: "axis", label: "Time axis", icon: GanttChart }]} />
          </div>
          {history.isLoading ? (
            <TableSkeleton rows={4} />
          ) : history.isError ? (
            <ErrorCard title="The timeline couldn't be loaded" error={history.error} onRetry={() => history.refetch()} />
          ) : steps.length === 0 ? (
            <EmptyState icon={<Waypoints />} title="No steps yet" description="Steps appear here as the workflow schedules activities, timers, signals and child workflows." />
          ) : (
            timelineLayout === "axis" ? (
              <TimeAxis run={run} steps={steps} pending={summary.data?.pending_activities ?? []} stepLink={(seq) => `${stepLink(seq)}&layout=list`} />
            ) : (
              <StepThread key={focusStep ?? "all"} focusSeq={focusStep} pendingActivities={history.data?.pending_activities} steps={steps} run={run} childRuns={children.data} />
            )
          )}
        </TabsContent>

        <TabsContent value="pending" className="mt-4">
          {pending.isLoading ? (
            <TableSkeleton rows={3} />
          ) : pending.isError ? (
            <ErrorCard title="Pending activities couldn't be loaded" error={pending.error} onRetry={() => pending.refetch()} />
          ) : (
            <PendingActivities key={run.run_id} items={pending.data ?? []} stepLink={stepLink} closed={!live} />
          )}
        </TabsContent>

        <TabsContent value="events" className="mt-4">
          <EventHistory run={run} steps={steps} pending={live ? summary.data?.pending_activities ?? [] : []} stepLink={stepLink} pendingLink={pendingLink} />
        </TabsContent>

        <TabsContent value="input" className="mt-4">
          <SectionCard title="Input">
            <JsonView value={run.input} empty="This run has no input." maxHeight="max-h-[60vh]" />
          </SectionCard>
        </TabsContent>
        <TabsContent value="result" className="mt-4">
          <SectionCard title="Result">
            <JsonView
              value={run.result}
              empty={isOpen(run.status) ? "No result yet - the workflow is still open." : "This run returned no result."}
              maxHeight="max-h-[60vh]"
            />
          </SectionCard>
        </TabsContent>
        <TabsContent value="state" className="mt-4">
          <SectionCard title="State">
            <p className="mb-3 text-xs text-muted-foreground">The last state the workflow code published.</p>
            <JsonView value={run.state} empty="The workflow has not published any state." maxHeight="max-h-[60vh]" />
          </SectionCard>
        </TabsContent>

        <TabsContent value="signals" className="mt-4">
          {signals.isLoading ? (
            <TableSkeleton rows={3} />
          ) : signals.isError ? (
            <ErrorCard title="Signals couldn't be loaded" error={signals.error} onRetry={() => signals.refetch()} />
          ) : (signals.data ?? []).length === 0 ? (
            <EmptyState icon={<Mail />} title="No signals" description="No signals have been sent to this run." />
          ) : (
            <Card className="overflow-hidden">
              <PagedList key={run.run_id} items={signals.data ?? []} label="Signals" renderPage={items => <SignalsTable signals={items} />} />
            </Card>
          )}
        </TabsContent>

        <TabsContent value="runs" className="mt-4 space-y-6">
          <TabSection title="Runs of this workflow ID" hint="Every run that used this ID, for example a continue-as-new chain or a re-run.">
            {runs.isLoading ? (
              <TableSkeleton rows={2} />
            ) : runs.isError ? (
              <ErrorCard title="Runs couldn't be loaded" error={runs.error} onRetry={() => runs.refetch()} />
            ) : (
              <Card className="overflow-hidden">
                <PagedList items={runs.data ?? []} label="Workflow runs" renderPage={items => <RunsTable runs={items} showRunId showType={false} highlightRunId={run.run_id} />} />
              </Card>
            )}
          </TabSection>
          <TabSection title="Child workflows" hint="Workflows this run started.">
            {children.isLoading ? (
              <TableSkeleton rows={2} />
            ) : children.isError ? (
              <ErrorCard title="Child workflows couldn't be loaded" error={children.error} onRetry={() => children.refetch()} />
            ) : (children.data ?? []).length === 0 ? (
              <EmptyState title="No child workflows" description="This run did not start any child workflows." />
            ) : (
              <Card className="overflow-hidden">
                <PagedList key={run.run_id} items={children.data ?? []} label="Child workflows" renderPage={items => <RunsTable runs={items} showRunId />} />
              </Card>
            )}
          </TabSection>
        </TabsContent>

        <TabsContent value="archived" className="mt-4">
          {archived.isLoading ? (
            <TableSkeleton rows={2} />
          ) : archived.isError ? (
            <ErrorCard title="Archived runs couldn't be loaded" error={archived.error} onRetry={() => archived.refetch()} />
          ) : (archived.data ?? []).length === 0 ? (
            <EmptyState title="No archived runs" description="Runs are archived and removed from the database once they pass the namespace's retention period." />
          ) : (
            <Card className="overflow-hidden">
              <PagedList items={archived.data ?? []} label="Archived runs" renderPage={items => <ArchivedRunsTable runs={items} />} />
            </Card>
          )}
        </TabsContent>
      </Tabs>
      <div className="xl:order-2">
        <RunInfo run={run} />
      </div>
      </div>
    </div>
  );
}

function TabSection({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="space-y-2">
      <div>
        <h2 className="font-display text-[15px] font-semibold">{title}</h2>
        {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
      </div>
      {children}
    </section>
  );
}

function RunHeader({ run, refreshing, onRefresh }: { run: Run; refreshing: boolean; onRefresh: () => void }) {
  const actions = useWorkflowActions(run.workflow_id, run.run_id);
  const [dialog, setDialog] = useState<"signal" | "cancel" | "terminate" | null>(null);
  const open = isOpen(run.status);

  return (
    <>
      <DetailHeader
        pid={`Run ${run.run_id}`}
        title={<span className="break-all font-mono text-xl font-medium tracking-tight sm:text-2xl">{run.workflow_id}</span>}
        badges={<RunStatusCell status={run.status} blocked={run.blocked} />}
        description={
          <>
            <span className="font-medium text-foreground">{run.workflow_type}</span> on queue{" "}
            <span className="font-mono">{run.queue}</span>
            {run.blocked ? null : isOpen(run.status) ? " · live, refreshes every 5 seconds" : null}
          </>
        }
        actions={
          <>
            <Button variant="ghost" size="icon" onClick={onRefresh} aria-label="Refresh" title="Refresh">
              <RefreshCw className={cn(refreshing && "animate-spin")} />
            </Button>
            {open && run.blocked && (
              <Button permission="workflows.retry" onClick={() => actions.retryTask.mutate()} loading={actions.retryTask.isPending}>
                <RotateCcw /> Retry now
              </Button>
            )}
            {open && (
              <Button permission="workflows.signal" variant="outline" onClick={() => setDialog("signal")}>
                <Mail /> Send signal
              </Button>
            )}
            {open && (
              <Button permission="workflows.operate" variant="outline" onClick={() => setDialog("cancel")}>
                <XCircle /> Cancel
              </Button>
            )}
            {open && (
              <Button permission="workflows.operate" variant="destructiveOutline" onClick={() => setDialog("terminate")}>
                <OctagonX /> Terminate
              </Button>
            )}
          </>
        }
      />
      <SignalDialog workflowId={run.workflow_id} runId={run.run_id} open={dialog === "signal"} onOpenChange={(o) => setDialog(o ? "signal" : null)} />
      <ReasonDialog
        open={dialog === "cancel"}
        title="Cancel this workflow?"
        description="The workflow is asked to stop. Its code can clean up first, then it closes as Canceled."
        confirmLabel="Cancel workflow"
        tone="neutral"
        loading={actions.cancel.isPending}
        onConfirm={(reason) => actions.cancel.mutate(reason, { onSuccess: () => setDialog(null) })}
        onCancel={() => setDialog(null)}
      />
      <ReasonDialog
        open={dialog === "terminate"}
        title="Terminate this workflow?"
        description="The run stops right away. Its code gets no chance to clean up, and running activities are abandoned. This can't be undone."
        confirmLabel="Terminate"
        loading={actions.terminate.isPending}
        onConfirm={(reason) => actions.terminate.mutate(reason, { onSuccess: () => setDialog(null) })}
        onCancel={() => setDialog(null)}
      />
    </>
  );
}

function BlockedBanner({ run }: { run: Run }) {
  return (
    <Alert variant="destructive" className="border-destructive/50 bg-destructive/[0.07]">
      <Ban />
      <AlertTitle>This run is blocked</AlertTitle>
      <AlertDescription className="space-y-2 text-foreground">
        <p>
          The workflow code no longer matches this run's history, so Sutra paused it. Nothing is lost. Deploy a fix to
          your workers (for example, guard the change with a version check), then press <strong>Retry now</strong> above.
        </p>
        {run.task_error && (
          <p className="font-mono text-xs break-all text-destructive">
            {run.task_error.type ? `${run.task_error.type}: ` : ""}
            {run.task_error.message}
          </p>
        )}
      </AlertDescription>
    </Alert>
  );
}

function RunInfo({ run }: { run: Run }) {
  const versions = Object.entries(run.versions ?? {});
  const tags = Object.entries(run.tags ?? {});
  return (
    <Card className="xl:sticky xl:top-20">
      <p className="border-b px-5 py-3 font-display text-[15px] font-semibold">Details</p>
      <CardContent className="grid grid-cols-2 gap-x-6 gap-y-4 p-5 sm:grid-cols-3 sm:p-5 lg:grid-cols-4 xl:grid-cols-2">
        <Stat label="Workflow ID" value={run.workflow_id} mono copy={run.workflow_id} title={run.workflow_id} />
        <Stat label="Created" value={<RelativeTime value={run.created_at} />} />
        <Stat label="Workflow tasks" value={String(run.task_count)} />
        {run.parent_run_id && <Stat label="Parent run" value={run.parent_run_id} mono copy={run.parent_run_id} title={run.parent_run_id} />}
        {run.continued_from && (
          <Stat
            label="Continued from"
            mono
            value={
              <Link className="text-primary hover:underline" to={workflowLink(run.workflow_id, run.continued_from)}>
                {run.continued_from}
              </Link>
            }
            title={run.continued_from}
          />
        )}
        {run.schedule_id && (
          <Stat
            label="Schedule"
            value={
              <Link className="text-primary hover:underline" to={`/console/schedules/${encodeURIComponent(run.schedule_id)}`}>
                {run.schedule_id}
              </Link>
            }
          />
        )}
        {run.concurrency_key && <Stat label="Concurrency key" value={run.concurrency_key} mono copy={run.concurrency_key} />}
        {!!run.priority && <Stat label="Priority" value={String(run.priority)} />}
        {versions.length > 0 && (
          <div className="col-span-2 min-w-0">
            <p className="text-[10px] font-medium uppercase tracking-wide text-muted-foreground">Versions</p>
            <div className="mt-1 flex flex-wrap gap-1">
              {versions.map(([k, v]) => (
                <Badge key={k} variant="secondary" className="font-mono">
                  {k} = {v}
                </Badge>
              ))}
            </div>
          </div>
        )}
        {tags.length > 0 && (
          <div className="col-span-2 min-w-0">
            <p className="text-[10px] font-medium uppercase tracking-wide text-muted-foreground">Tags</p>
            <div className="mt-1 flex flex-wrap gap-1">
              {tags.map(([k, v]) => (
                <Badge key={k} variant="outline" className="max-w-full whitespace-normal font-mono [overflow-wrap:anywhere]">
                  {k}={typeof v === "string" ? v : JSON.stringify(v)}
                </Badge>
              ))}
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
