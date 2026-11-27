import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { AlertTriangle, Eye, Mail, OctagonX, XCircle } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Textarea } from "@/components/ui/textarea";
import { JsonField } from "@/components/JsonField";
import { RelativeTime } from "@/components/RelativeTime";
import { formatNumber } from "@/lib/format";
import { parseJsonInput } from "@/lib/json";
import { cn } from "@/lib/utils";
import { ApiError } from "@/services/api";
import { getErrorMessage } from "@/services/errorMessage";
import { BULK_LIMITS, type BulkAction, type BulkPreviewResponse, type Run, type RunFilter } from "@/types/sutra.types";
import { RunStatusCell } from "../../workflows/components/RunStatusBadge";
import { workflowLink } from "../../workflows/status";
import { countText, describeFilter } from "../../workflows/search";
import { useBulkActions } from "../hooks";

export type BulkTarget = { kind: "selected"; runs: Run[] } | { kind: "filter"; filter: RunFilter };

const ACTION_TEXT: Record<BulkAction, { verb: string; help: string }> = {
  cancel: { verb: "Cancel", help: "Each run is asked to stop; its code can clean up, then it closes as Canceled." },
  terminate: { verb: "Terminate", help: "Each run stops right away with no clean-up. Running activities are abandoned. Can't be undone." },
  signal: { verb: "Signal", help: "Each run gets the signal below, as if sent one by one." },
};

/**
 * Bulk cancel / terminate / signal. Preview first (writes nothing); the
 * operator then confirms the exact number, which the server checks again.
 */
export function BulkActionDialog({ target, open, onOpenChange }: { target: BulkTarget | null; open: boolean; onOpenChange: (open: boolean) => void }) {
  const navigate = useNavigate();
  const bulk = useBulkActions();
  const [action, setAction] = useState<BulkAction>("cancel");
  const [reason, setReason] = useState("");
  const [signalName, setSignalName] = useState("");
  const [payload, setPayload] = useState("");
  const [rate, setRate] = useState(String(BULK_LIMITS.defaultRate));
  const [maxRuns, setMaxRuns] = useState(String(BULK_LIMITS.defaultMaxRuns));
  const [advanced, setAdvanced] = useState(false);
  const [preview, setPreview] = useState<{ action: BulkAction; data: BulkPreviewResponse; requestId: string } | null>(null);
  const [typed, setTyped] = useState("");
  const [conflict, setConflict] = useState(false);

  useEffect(() => {
    if (!open) return;
    setAction("cancel");
    setReason("");
    setSignalName("");
    setPayload("");
    setRate(String(BULK_LIMITS.defaultRate));
    setMaxRuns(String(BULK_LIMITS.defaultMaxRuns));
    setAdvanced(false);
    setPreview(null);
    setTyped("");
    setConflict(false);
    bulk.preview.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  if (!target) return null;
  const byFilter = target.kind === "filter";
  const scope = byFilter ? { filter: target.filter } : { run_ids: target.runs.map((r) => r.run_id) };
  const current = preview && preview.action === action ? preview.data : null;
  const rateN = Number(rate);
  const maxN = Number(maxRuns);
  const payloadParsed = parseJsonInput(payload);
  const problems = [
    !reason.trim() && "Enter a reason (it is saved with the operation and on each run's event).",
    action === "signal" && !signalName.trim() && "Enter the signal name.",
    action === "signal" && !payloadParsed.ok && "The signal payload must be valid JSON.",
    (!Number.isFinite(rateN) || rateN < BULK_LIMITS.minRate || rateN > BULK_LIMITS.maxRate) && `Rate must be ${BULK_LIMITS.minRate} to ${BULK_LIMITS.maxRate} runs per second.`,
    (!Number.isInteger(maxN) || maxN < 1 || maxN > BULK_LIMITS.hardMaxRuns) && `Max runs must be 1 to ${formatNumber(BULK_LIMITS.hardMaxRuns)}.`,
  ].filter(Boolean) as string[];
  const tooMany = !!current && (current.count_capped || current.count > maxN);
  const confirmed = !current ? false : byFilter ? typed.trim().replace(/,/g, "") === String(current.count) : true;
  const canStart = !!current && current.count > 0 && !tooMany && confirmed && problems.length === 0;

  const runPreview = () => {
    setConflict(false);
    setTyped("");
    bulk.preview.mutate({ action, ...scope }, { onSuccess: (data) => setPreview({ action, data, requestId: crypto.randomUUID() }) });
  };
  const start = () => {
    if (!current || !preview) return;
    bulk.create.mutate(
      {
        action,
        ...scope,
        reason: reason.trim(),
        signal: action === "signal" ? { name: signalName.trim(), payload: payloadParsed.ok ? payloadParsed.value : undefined } : undefined,
        request_id: preview.requestId,
        expected_count: current.count,
        rate: rateN,
        max_runs: maxN,
      },
      {
        onSuccess: (res) => {
          onOpenChange(false);
          navigate(`/console/bulk/${encodeURIComponent(res.operation.id)}`);
        },
        onError: (e) => {
          if (e instanceof ApiError && e.status === 409) {
            setConflict(true);
            setPreview(null);
          }
        },
      },
    );
  };
  const Icon = action === "terminate" ? OctagonX : action === "signal" ? Mail : XCircle;

  return (
    <Dialog open={open} onOpenChange={(o) => !bulk.create.isPending && onOpenChange(o)}>
      <DialogContent className="max-h-[92dvh] max-w-5xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Bulk action</DialogTitle>
          <DialogDescription>
            {byFilter ? (
              <>All open runs that match this search, counted again when you start:</>
            ) : (
              <>
                The {formatNumber(target.runs.length)} selected run{target.runs.length === 1 ? "" : "s"}. Runs that already closed are skipped.
              </>
            )}
          </DialogDescription>
        </DialogHeader>
        {byFilter && (
          <div className="flex flex-wrap gap-1.5">
            {describeFilter(target.filter).map((d) => (
              <span key={d} className="rounded bg-muted px-2 py-0.5 text-xs">
                {d}
              </span>
            ))}
            {describeFilter(target.filter).length === 0 && <span className="text-xs text-warning">No filter - every open run in the namespace.</span>}
          </div>
        )}

        <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
          <div className="space-y-4">
            <div>
              <Segmented
                label="Bulk action"
                value={action}
                onChange={setAction}
                options={[
                  { value: "cancel", label: "Cancel", icon: XCircle },
                  { value: "terminate", label: "Terminate", icon: OctagonX },
                  { value: "signal", label: "Signal", icon: Mail },
                ]}
              />
              <p className={cn("mt-1.5 text-xs", action === "terminate" ? "text-destructive" : "text-muted-foreground")}>{ACTION_TEXT[action].help}</p>
            </div>
            <FormField id="bulk-reason" label="Reason" required hint="Saved with the operation and on each run.">
              <Textarea id="bulk-reason" rows={2} value={reason} onChange={(e) => setReason(e.target.value)} placeholder="e.g. stuck after the Nov 26 webhook outage" />
            </FormField>
            {action === "signal" && (
              <div className="grid gap-4 sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)]">
                <FormField id="bulk-sig" label="Signal name" required>
                  <Input id="bulk-sig" value={signalName} onChange={(e) => setSignalName(e.target.value)} className="font-mono" />
                </FormField>
                <FormField id="bulk-payload" label="Payload (JSON)" hint="Optional.">
                  <JsonField id="bulk-payload" value={payload} onChange={setPayload} rows={3} />
                </FormField>
              </div>
            )}
            <div>
              <button type="button" className="text-xs font-medium text-primary hover:underline" onClick={() => setAdvanced((a) => !a)} aria-expanded={advanced}>
                {advanced ? "Hide" : "Show"} advanced: rate {rate}/s · max {formatNumber(maxN || 0)} runs
              </button>
              {advanced && (
                <div className="mt-2 grid gap-4 sm:grid-cols-2">
                  <FormField id="bulk-rate" label="Rate (runs per second)" hint={`${BULK_LIMITS.minRate}–${BULK_LIMITS.maxRate}, across all servers.`}>
                    <Input id="bulk-rate" type="number" step="0.1" value={rate} onChange={(e) => setRate(e.target.value)} />
                  </FormField>
                  <FormField id="bulk-max" label="Max runs" hint="Refuses to start if more runs match.">
                    <Input id="bulk-max" type="number" value={maxRuns} onChange={(e) => setMaxRuns(e.target.value)} />
                  </FormField>
                </div>
              )}
            </div>
            {problems.length > 0 && (
              <ul className="space-y-0.5 text-xs text-muted-foreground">
                {problems.map((p) => (
                  <li key={p}>• {p}</li>
                ))}
              </ul>
            )}
          </div>

          <div className="space-y-3 rounded-lg border bg-muted/20 p-4">
            <div className="flex items-center gap-3">
              <Button variant="outline" onClick={runPreview} loading={bulk.preview.isPending}>
                <Eye /> {current ? "Preview again" : "Preview"}
              </Button>
              {current && (
                <p className="ml-auto text-right">
                  <span className="block text-[11px] font-medium uppercase tracking-wide text-muted-foreground">{ACTION_TEXT[action].verb} will act on</span>
                  <span className="font-display text-2xl font-semibold tabular-nums">{countText(current.count, current.count_capped)}</span>
                  <span className="text-sm text-muted-foreground"> runs</span>
                </p>
              )}
            </div>
            {preview && !current && <p className="text-xs text-warning">You changed the action - preview again.</p>}
            {bulk.preview.isError && <p className="text-sm text-destructive">{getErrorMessage(bulk.preview.error)}</p>}
            {conflict && (
              <Alert variant="warning">
                <AlertTriangle />
                <AlertTitle>The count changed since your preview</AlertTitle>
                <AlertDescription>Runs started or closed in the meantime. Nothing was done. Preview again and confirm the new number.</AlertDescription>
              </Alert>
            )}
            {current && tooMany && (
              <p className="text-sm text-destructive">
                More runs match than the max ({formatNumber(maxN)}). Narrow the search or raise Max runs (up to {formatNumber(BULK_LIMITS.hardMaxRuns)}).
              </p>
            )}
            {current && (
              <>
                <p className="text-xs text-muted-foreground">{current.count > current.runs.length ? `First ${current.runs.length}:` : "Runs:"}</p>
                <ul className="max-h-72 divide-y overflow-y-auto rounded-md border bg-card">
                  {current.runs.map((r) => (
                    <li key={r.run_id} className="flex items-center gap-3 px-3 py-1.5 text-xs">
                      <RunStatusCell status={r.status} blocked={r.blocked} />
                      <Link to={workflowLink(r.workflow_id, r.run_id)} target="_blank" className="min-w-0 flex-1 truncate font-mono hover:underline">
                        {r.workflow_id}
                      </Link>
                      <span className="shrink-0 text-muted-foreground">{r.workflow_type}</span>
                      <RelativeTime value={r.created_at} className="shrink-0 text-muted-foreground" />
                    </li>
                  ))}
                  {current.runs.length === 0 && <li className="px-3 py-4 text-center text-xs text-muted-foreground">No open runs match.</li>}
                </ul>
                {byFilter && current.count > 0 && !tooMany && (
                  <FormField id="bulk-confirm" label={`Type ${current.count} to confirm`}>
                    <Input id="bulk-confirm" value={typed} onChange={(e) => setTyped(e.target.value)} inputMode="numeric" className="w-40 font-mono" autoComplete="off" />
                  </FormField>
                )}
              </>
            )}
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={bulk.create.isPending}>
            Close
          </Button>
          <Button
            permission="workflows.bulk"
            variant={action === "terminate" ? "destructive" : "default"}
            onClick={start}
            disabled={!canStart}
            loading={bulk.create.isPending}
          >
            <Icon /> {current ? `${ACTION_TEXT[action].verb} ${formatNumber(current.count)} runs` : ACTION_TEXT[action].verb}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
