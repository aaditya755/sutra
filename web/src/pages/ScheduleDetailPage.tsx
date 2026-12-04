import { useEffect, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { History, Inbox, Pause, Pencil, Play, Trash2, Zap } from "lucide-react";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent } from "../components/ui/card";
import { ConfirmDialog } from "../components/ui/ConfirmDialog";
import { DetailPageSkeleton } from "../components/ui/DetailPageSkeleton";
import { EmptyState } from "../components/ui/EmptyState";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import { PageContainer } from "../components/ui/PageContainer";
import { Stat } from "../components/ui/Stat";
import { DetailHeader } from "../components/DetailHeader";
import { ErrorCard } from "../components/ErrorCard";
import { JsonView } from "../components/JsonView";
import { RelativeTime } from "../components/RelativeTime";
import { SectionCard } from "../components/SectionCard";
import { describeSpec, overlapLabel } from "../feature/schedules/labels";
import { useSchedule, useScheduleActions } from "../feature/schedules/hooks";
import { BackfillDialog } from "../feature/schedules/components/BackfillDialog";
import { BackfillsList } from "../feature/schedules/components/BackfillsList";
import { RunsTable } from "../feature/workflows/components/RunsTable";
import { workflowLink } from "../feature/workflows/status";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { formatDateTime, formatNumber, isZeroDuration } from "../lib/format";
import { ApiError } from "../services/api";

function ScheduleDetailPage() {
  const { id = "" } = useParams<{ id: string }>();
  useDocumentTitle(`Schedule ${id}`);
  const navigate = useNavigate();
  const query = useSchedule(id);
  const actions = useScheduleActions(id);
  const [dialog, setDialog] = useState<"pause" | "delete" | "backfill" | null>(null);
  const [params] = useSearchParams();
  const highlightBackfill = params.get("backfill") ?? undefined;
  const [note, setNote] = useState("");
  const s = query.data;

  useEffect(() => {
    if (dialog === "pause") setNote(s?.note ?? "");
  }, [dialog, s?.note]);

  if (query.isLoading) return <DetailPageSkeleton cards={3} />;
  if (query.isError || !s) {
    const notFound = query.error instanceof ApiError && query.error.status === 404;
    return (
      <PageContainer width="wide">
        {notFound ? (
          <EmptyState
            icon={<Inbox />}
            title="Schedule not found"
            description={`There is no schedule "${id}" in this namespace.`}
            action={
              <Button variant="outline" size="sm" asChild>
                <Link to="/console/schedules">Back to schedules</Link>
              </Button>
            }
          />
        ) : (
          <ErrorCard title="This schedule couldn't be loaded" error={query.error} onRetry={() => query.refetch()} />
        )}
      </PageContainer>
    );
  }

  const { when, tz } = describeSpec(s.spec);
  const tags = Object.entries(s.action.tags ?? {});

  return (
    <PageContainer width="wide">
      <DetailHeader
        pid="Schedule"
        title={<span className="break-all font-mono">{s.id}</span>}
        badges={s.paused ? <Badge variant="warning">Paused</Badge> : <Badge variant="success">Active</Badge>}
        description={
          <>
            Starts <span className="font-medium text-foreground">{s.action.workflow_type}</span> · <span className="font-mono">{when}</span> ({tz})
            {s.note && <span className="mt-1 block">Note: {s.note}</span>}
          </>
        }
        actions={
          <>
            <Button permission="schedules.manage" variant="outline" onClick={() => actions.trigger.mutate()} loading={actions.trigger.isPending}>
              <Zap /> Trigger now
            </Button>
            <Button permission="schedules.manage" variant="outline" onClick={() => setDialog("backfill")}>
              <History /> Backfill
            </Button>
            {s.paused ? (
              <Button permission="schedules.manage" variant="outline" onClick={() => setDialog("pause")}>
                <Play /> Resume
              </Button>
            ) : (
              <Button permission="schedules.manage" variant="outline" onClick={() => setDialog("pause")}>
                <Pause /> Pause
              </Button>
            )}
            <Button permission="schedules.manage" variant="outline" asChild>
              <Link to={`/console/schedules/${encodeURIComponent(s.id)}/edit`}>
                <Pencil /> Edit
              </Link>
            </Button>
            <Button permission="schedules.manage" variant="destructiveOutline" onClick={() => setDialog("delete")}>
              <Trash2 /> Delete
            </Button>
          </>
        }
      />

      <Card>
        <CardContent className="grid grid-cols-2 gap-x-6 gap-y-4 p-5 sm:grid-cols-3 sm:p-6 lg:grid-cols-4 @[100rem]:grid-cols-6">
          <Stat label={s.spec.cron ? "Cron" : "Interval"} value={when} mono />
          <Stat label="Timezone" value={tz} />
          <Stat label="Jitter" value={isZeroDuration(s.spec.jitter) ? "None" : s.spec.jitter!} mono />
          <Stat label="Catch-up window" value={isZeroDuration(s.catchup_window) ? "Default (1h)" : s.catchup_window!} mono />
          <Stat label="If still open" value={overlapLabel(s.overlap)} />
          <Stat label="Next fire" value={s.paused ? "Paused" : <RelativeTime value={s.next_fire_at} empty="None" />} title={formatDateTime(s.next_fire_at)} />
          <Stat label="Last fire" value={<RelativeTime value={s.last_fire_at} empty="Never" />} title={formatDateTime(s.last_fire_at)} />
          <Stat
            label="Last workflow"
            mono
            value={s.last_workflow_id ? <Link className="text-primary hover:underline" to={workflowLink(s.last_workflow_id)}>{s.last_workflow_id}</Link> : "—"}
            title={s.last_workflow_id}
          />
          <Stat label="Fires" value={formatNumber(s.fires_total)} />
          <Stat label="Skipped" value={formatNumber(s.skipped_total)} valueClassName={s.skipped_total > 0 ? "text-warning" : undefined} />
          {!!s.buffered && <Stat label="Buffered" value={String(s.buffered)} />}
          <Stat label="Queue" value={s.action.queue} mono />
          {s.action.concurrency_key && <Stat label="Concurrency key" value={s.action.concurrency_key} mono />}
          {!!s.action.priority && <Stat label="Priority" value={String(s.action.priority)} />}
          {s.spec.start_at && <Stat label="Starts" value={formatDateTime(s.spec.start_at)} />}
          {s.spec.end_at && <Stat label="Ends" value={formatDateTime(s.spec.end_at)} />}
          <Stat label="Created" value={<RelativeTime value={s.created_at} />} />
          <Stat label="Updated" value={<RelativeTime value={s.updated_at} />} />
          {tags.length > 0 && (
            <div className="col-span-2 min-w-0">
              <p className="text-[10px] font-medium uppercase tracking-wide text-muted-foreground">Tags</p>
              <div className="mt-1 flex flex-wrap gap-1">
                {tags.map(([k, v]) => (
                  <Badge key={k} variant="outline" className="font-mono">
                    {k}={typeof v === "string" ? v : JSON.stringify(v)}
                  </Badge>
                ))}
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      <div className="grid gap-6 lg:grid-cols-2">
        <SectionCard title="Upcoming fires">
          {s.paused ? (
            <p className="text-sm text-muted-foreground">Paused. Resume the schedule to see upcoming fires.</p>
          ) : (s.upcoming_fires ?? []).length === 0 ? (
            <p className="text-sm text-muted-foreground">No upcoming fires (the schedule may have reached its end time).</p>
          ) : (
            <ol className="space-y-2">
              {s.upcoming_fires.map((t, i) => (
                <li key={t} className="flex items-center justify-between gap-3 text-sm">
                  <span className="flex items-center gap-2">
                    <span className="w-5 text-right text-xs text-muted-foreground tabular-nums">{i + 1}.</span>
                    <span className="tabular-nums">{formatDateTime(t)}</span>
                  </span>
                  <RelativeTime value={t} className="shrink-0 whitespace-nowrap text-xs text-muted-foreground" />
                </li>
              ))}
            </ol>
          )}
        </SectionCard>
        <SectionCard title="Input">
          <JsonView value={s.action.input} empty="Runs start with no input." />
        </SectionCard>
      </div>

      <SectionCard
        title="Backfills"
        padded={false}
        actions={
          <Button permission="schedules.manage" size="xs" variant="outline" onClick={() => setDialog("backfill")}>
            <History /> New backfill
          </Button>
        }
      >
        <BackfillsList scheduleId={s.id} tz={tz} highlight={highlightBackfill} />
      </SectionCard>

      <SectionCard title="Recent runs" padded={false}>
        {(s.recent_runs ?? []).length === 0 ? (
          <div className="p-4">
            <EmptyState title="No runs yet" description="Runs this schedule starts show up here." />
          </div>
        ) : (
          <RunsTable runs={s.recent_runs} showRunId showType={false} showScheduledFor={tz} />
        )}
      </SectionCard>

      <BackfillDialog schedule={s} open={dialog === "backfill"} onOpenChange={(o) => setDialog(o ? "backfill" : null)} />
      <ConfirmDialog
        open={dialog === "pause"}
        title={s.paused ? "Resume this schedule?" : "Pause this schedule?"}
        description={
          s.paused
            ? "It starts firing again from the next scheduled time. Missed fires inside the catch-up window may run."
            : "No new runs start until you resume it. Runs already started keep going."
        }
        confirmLabel={s.paused ? "Resume" : "Pause"}
        loading={actions.pause.isPending}
        onConfirm={() => actions.pause.mutate({ paused: !s.paused, note: note.trim() || undefined }, { onSuccess: () => setDialog(null) })}
        onCancel={() => setDialog(null)}
      >
        <div className="space-y-1.5">
          <Label htmlFor="pause-note">Note</Label>
          <Input id="pause-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder={s.paused ? "Optional" : "Why? e.g. paused during migration"} />
        </div>
      </ConfirmDialog>
      <ConfirmDialog
        open={dialog === "delete"}
        title="Delete this schedule?"
        description="No more runs will start. Runs it already started are not touched. This can't be undone."
        confirmLabel="Delete schedule"
        tone="danger"
        requireText={s.id}
        loading={actions.remove.isPending}
        onConfirm={() => actions.remove.mutate(undefined, { onSuccess: () => navigate("/console/schedules") })}
        onCancel={() => setDialog(null)}
      />
    </PageContainer>
  );
}

export default ScheduleDetailPage;
