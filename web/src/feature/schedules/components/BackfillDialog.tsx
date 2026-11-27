import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { AlertTriangle, Eye, History } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DataPagination } from "@/components/ui/DataPagination";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useClientPagination } from "@/hooks/useClientPagination";
import { formatNumber } from "@/lib/format";
import { cn } from "@/lib/utils";
import { ApiError } from "@/services/api";
import { getErrorMessage } from "@/services/errorMessage";
import type { BackfillPreview, BackfillRequest, Schedule } from "@/types/sutra.types";
import { MAX_BACKFILL_FIRES } from "@/types/sutra.types";
import { RunStatusBadge } from "../../workflows/components/RunStatusBadge";
import { workflowLink } from "../../workflows/status";
import { useBackfillActions } from "../hooks";
import { defaultBackfillRange, offsetLabel, zonedToUtc } from "../backfill";

/** "Nov 26, 10:15:00" in a given timezone. */
function inZone(iso: string, tz: string): string {
  return new Date(iso).toLocaleString(undefined, { timeZone: tz, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" });
}
const utcText = (ms: number) => new Date(ms).toISOString().replace("T", " ").slice(0, 16) + " UTC";

/**
 * Backfill: start the schedule's workflow for past fire times. Preview first
 * (writes nothing), then start exactly what the preview showed.
 */
export function BackfillDialog({ schedule, open, onOpenChange }: { schedule: Schedule; open: boolean; onOpenChange: (open: boolean) => void }) {
  const tz = schedule.spec.timezone || "UTC";
  const actions = useBackfillActions(schedule.id);
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [maxConcurrent, setMaxConcurrent] = useState("1");
  const [skipExisting, setSkipExisting] = useState(true);
  const [note, setNote] = useState("");
  const [preview, setPreview] = useState<{ key: string; data: BackfillPreview; requestId: string } | null>(null);
  const [conflict, setConflict] = useState(false);

  useEffect(() => {
    if (!open) return;
    const r = defaultBackfillRange(Date.now(), tz);
    setStart(r.start);
    setEnd(r.end);
    setMaxConcurrent("1");
    setSkipExisting(true);
    setNote("");
    setPreview(null);
    setConflict(false);
    actions.preview.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, tz]);

  const startMs = zonedToUtc(start, tz);
  const endMs = zonedToUtc(end, tz);
  const mc = Number(maxConcurrent);
  const error =
    startMs === null || endMs === null
      ? "Pick a start and an end."
      : endMs < startMs
        ? "The end must be on or after the start."
        : endMs > Date.now()
          ? "The end can't be in the future."
          : !Number.isInteger(mc) || mc < 1 || mc > 100
            ? "Max concurrent must be a whole number from 1 to 100."
            : null;

  const body: BackfillRequest | null =
    error || startMs === null || endMs === null
      ? null
      : {
          start_at: new Date(startMs).toISOString(),
          end_at: new Date(endMs).toISOString(),
          max_concurrent: mc,
          skip_existing: skipExisting,
          note: note.trim() || undefined,
        };
  // The preview stays valid only for the exact range and skip choice it was made for.
  const key = body ? JSON.stringify([body.start_at, body.end_at, body.skip_existing]) : "";
  const current = preview && preview.key === key ? preview.data : null;

  const runPreview = () => {
    if (!body) return;
    setConflict(false);
    actions.preview.mutate(body, {
      onSuccess: (data) => setPreview({ key, data, requestId: crypto.randomUUID() }),
    });
  };

  const startBackfill = () => {
    if (!body || !current || !preview) return;
    actions.create.mutate(
      { ...body, request_id: preview.requestId, expected_count: current.will_start },
      {
        onSuccess: () => onOpenChange(false),
        onError: (e) => {
          if (e instanceof ApiError && e.status === 409) {
            setConflict(true);
            setPreview(null);
          }
        },
      },
    );
  };

  const busy = actions.preview.isPending || actions.create.isPending;

  return (
    <Dialog open={open} onOpenChange={(o) => !actions.create.isPending && onOpenChange(o)}>
      <DialogContent className="max-h-[92dvh] max-w-6xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <History className="h-5 w-5 text-thread-strong dark:text-thread" /> Backfill {schedule.id}
          </DialogTitle>
          <DialogDescription>
            Start <span className="font-medium text-foreground">{schedule.action.workflow_type}</span> for the schedule's past fire times. Each fire time gets the same
            workflow ID a normal fire would, so nothing runs twice. Preview first; nothing is written until you start.
          </DialogDescription>
        </DialogHeader>

        <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_10rem]">
          <FormField id="bf-start" label={`Start (${tz})`} hint={startMs !== null ? `${utcText(startMs)} · ${offsetLabel(tz, startMs)}` : " "}>
            <Input id="bf-start" type="datetime-local" step={60} value={start} onChange={(e) => setStart(e.target.value)} />
          </FormField>
          <FormField id="bf-end" label={`End (${tz})`} hint={endMs !== null ? `${utcText(endMs)} · inclusive, not in the future` : " "}>
            <Input id="bf-end" type="datetime-local" step={60} value={end} onChange={(e) => setEnd(e.target.value)} />
          </FormField>
          <FormField id="bf-mc" label="Max concurrent" hint="1–100 runs open at once">
            <Input id="bf-mc" type="number" min={1} max={100} value={maxConcurrent} onChange={(e) => setMaxConcurrent(e.target.value)} />
          </FormField>
        </div>
        <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)] lg:items-end">
          <FormField id="bf-note" label="Note" hint="Optional. Shown in the backfills list, e.g. why this was run.">
            <Input id="bf-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder="Re-run reports missed during the outage" />
          </FormField>
          <div className="flex items-start gap-2.5 pb-1">
            <Checkbox id="bf-skip" checked={skipExisting} onCheckedChange={(c) => setSkipExisting(c === true)} className="mt-0.5" />
            <div>
              <Label htmlFor="bf-skip" className="cursor-pointer">Skip fire times that already have a run</Label>
              <p className="text-xs text-muted-foreground">Open, closed or archived. Recommended.</p>
            </div>
          </div>
        </div>

        {error && <p className="text-sm font-medium text-destructive">{error}</p>}
        {conflict && (
          <Alert variant="warning">
            <AlertTriangle />
            <AlertTitle>The fire times changed since your preview</AlertTitle>
            <AlertDescription>
              A run started for one of them, or another backfill now covers part of the range. Preview again, then start.
            </AlertDescription>
          </Alert>
        )}
        {actions.preview.isError && <p className="text-sm text-destructive">{getErrorMessage(actions.preview.error)}</p>}

        <div className="flex flex-wrap items-center gap-3 border-t pt-4">
          <Button variant="outline" onClick={runPreview} disabled={!body || busy} loading={actions.preview.isPending}>
            <Eye /> {current ? "Preview again" : "Preview"}
          </Button>
          {preview && !current && <span className="text-xs text-warning">The range changed - preview again before starting.</span>}
          {current && <PreviewCounts p={current} />}
        </div>

        {current?.overlapping_backfill && (
          <Alert variant="warning">
            <AlertTriangle />
            <AlertTitle>Another backfill of this schedule is still running over part of this range</AlertTitle>
            <AlertDescription>
              Wait for it to finish or cancel it, or pick a range that doesn't overlap.{" "}
              <Link
                className="font-medium text-primary underline underline-offset-2"
                to={`/console/schedules/${encodeURIComponent(schedule.id)}?backfill=${encodeURIComponent(current.overlapping_backfill)}`}
                onClick={() => onOpenChange(false)}
              >
                See backfill {current.overlapping_backfill.slice(0, 8)}
              </Link>
            </AlertDescription>
          </Alert>
        )}
        {current && <PreviewTable p={current} tz={tz} />}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={actions.create.isPending}>
            Close
          </Button>
          <Button permission="schedules.manage" onClick={startBackfill} disabled={!current || current.will_start === 0 || !!current.overlapping_backfill || busy} loading={actions.create.isPending}>
            {current ? `Start backfill (${formatNumber(current.will_start)} runs)` : "Start backfill"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function PreviewCounts({ p }: { p: BackfillPreview }) {
  const items = [
    { label: "Fire times", value: p.total, cls: "" },
    { label: "Will start", value: p.will_start, cls: "text-success" },
    { label: "Will skip", value: p.will_skip, cls: p.will_skip ? "text-muted-foreground" : "" },
  ];
  return (
    <dl className="ml-auto flex flex-wrap gap-6">
      {items.map((i) => (
        <div key={i.label} className="text-right">
          <dt className="text-[11px] font-medium uppercase tracking-wide text-muted-foreground">{i.label}</dt>
          <dd className={cn("font-display text-xl font-semibold tabular-nums", i.cls)}>{formatNumber(i.value)}</dd>
        </div>
      ))}
      {p.total >= MAX_BACKFILL_FIRES && <p className="basis-full text-right text-xs text-warning">At the {MAX_BACKFILL_FIRES} fire-time limit - narrow the range.</p>}
    </dl>
  );
}

function PreviewTable({ p, tz }: { p: BackfillPreview; tz: string }) {
  const fires = useMemo(() => p.fires ?? [], [p]);
  const paging = useClientPagination(fires, 50);
  if (fires.length === 0) return <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">No fire times in this range.</p>;
  return (
    <div className="overflow-hidden rounded-lg border">
      <div className="grid grid-cols-[3rem_minmax(11rem,14rem)_minmax(10rem,12rem)_minmax(0,1fr)_6rem_minmax(10rem,14rem)] gap-3 border-b bg-muted/40 px-4 py-2 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
        <span>#</span>
        <span>Scheduled for ({tz})</span>
        <span>UTC</span>
        <span>Workflow ID</span>
        <span>Action</span>
        <span>Existing run</span>
      </div>
      <ol className="max-h-[42vh] divide-y overflow-y-auto">
        {paging.pageItems.map((f, i) => (
          <li
            key={f.workflow_id}
            className={cn(
              "grid grid-cols-[3rem_minmax(11rem,14rem)_minmax(10rem,12rem)_minmax(0,1fr)_6rem_minmax(10rem,14rem)] items-center gap-3 px-4 py-1.5 text-xs",
              f.action === "SKIP" && "text-muted-foreground",
            )}
          >
            <span className="tabular-nums text-muted-foreground">{paging.page * paging.pageSize + i + 1}</span>
            <span className="tabular-nums">{inZone(f.scheduled_for, tz)}</span>
            <span className="font-mono tabular-nums text-muted-foreground">{f.scheduled_for.slice(0, 19).replace("T", " ")}</span>
            <span className="truncate font-mono" title={f.workflow_id}>
              {f.workflow_id}
            </span>
            <span>{f.action === "START" ? <Badge variant="success">Start</Badge> : <Badge variant="neutral">Skip</Badge>}</span>
            <span className="flex min-w-0 items-center gap-2">
              {f.existing_status ? (
                f.existing_status === "ARCHIVED" ? (
                  <Badge variant="slate">Archived</Badge>
                ) : (
                  <RunStatusBadge status={f.existing_status} />
                )
              ) : (
                <span className="text-muted-foreground">—</span>
              )}
              {f.existing_run_id && (
                <Link className="truncate text-primary hover:underline" to={workflowLink(f.workflow_id, f.existing_run_id)} target="_blank">
                  open
                </Link>
              )}
            </span>
          </li>
        ))}
      </ol>
      {fires.length > 50 && (
        <div className="border-t px-4 py-2">
          <DataPagination
            {...paging}
            rowsOnPage={paging.pageItems.length}
            sizes={[50, 100, 250]}
            onPageChange={paging.setPage}
            onPageSizeChange={paging.setPageSize}
            className="pt-0"
          />
        </div>
      )}
    </div>
  );
}
