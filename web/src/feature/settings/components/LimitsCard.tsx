import { useEffect, useState } from "react";
import { Gauge } from "lucide-react";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { SectionCard } from "@/components/SectionCard";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { formatBytes, formatNumber } from "@/lib/format";
import { useAuth } from "../../auth/authStore";
import { useNamespace } from "../../namespace/namespaceStore";
import { useNamespaceLimits, useRecountOpenRuns, useSetNamespaceLimits } from "../hooks";
import { NO_LIMITS, effectiveBurst, hasLimits, limitsToForm, parseLimitsForm, sameLimits, type LimitsForm } from "../limits";

/**
 * Per-namespace limits (docs/concepts/namespace-limits.md). Everyone who can open
 * Settings sees them; only a global admin key (namespace "*") can change them,
 * because they protect the other namespaces from this one.
 */
export function LimitsCard() {
  const ns = useNamespace();
  const { who } = useAuth();
  const canEdit = who?.namespace === "*" && who.role === "admin";
  const status = useNamespaceLimits();
  const save = useSetNamespaceLimits();
  const recount = useRecountOpenRuns();
  const [form, setForm] = useState<LimitsForm>(limitsToForm(undefined));
  const [confirmClear, setConfirmClear] = useState(false);
  const current = status.data?.limits;

  useEffect(() => {
    if (current) setForm(limitsToForm(current));
  }, [current]);

  const { limits, errors } = parseLimitsForm(form);
  const changed = !!limits && !sameLimits(current, limits);
  const set = (k: keyof LimitsForm) => (e: React.ChangeEvent<HTMLInputElement>) => setForm((f) => ({ ...f, [k]: e.target.value }));
  const burstHint = (() => {
    if (!limits || limits.max_start_rate === null) return "Starts allowed at once. Needs a start rate.";
    return form.burst.trim() === "" ? `Empty = ${formatNumber(effectiveBurst(limits))} (one second of the rate).` : "Starts allowed at once.";
  })();

  return (
    <SectionCard
      title={
        <span className="flex items-center gap-2">
          <Gauge className="h-4 w-4 text-muted-foreground" aria-hidden /> Limits on new runs
        </span>
      }
    >
      {status.isLoading ? (
        <Skeleton className="h-40 w-full" />
      ) : status.isError ? (
        <p className="text-sm text-muted-foreground">Limits couldn't be loaded.</p>
      ) : (
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (canEdit && limits && changed) save.mutate(limits);
          }}
        >
          <p className="text-sm text-muted-foreground">
            Limits refuse new runs started from outside (start, and signal-with-start when it starts a run) with HTTP 429 and a
            Retry-After hint. They never slow workers, signals to running runs, cancel, terminate or reads. Child runs, continue-as-new,
            schedules and backfills are not refused but count toward open runs. Empty = no limit.
          </p>
          <fieldset disabled={!canEdit} className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <FormField id="limit-rate" label="Start rate (per second)" error={errors.rate} hint="Shared by all server replicas.">
              <Input id="limit-rate" inputMode="decimal" value={form.rate} onChange={set("rate")} placeholder="No limit" />
            </FormField>
            <FormField id="limit-burst" label="Burst" error={errors.burst} hint={burstHint}>
              <Input id="limit-burst" inputMode="numeric" value={form.burst} onChange={set("burst")} placeholder="1 second of rate" />
            </FormField>
            <FormField id="limit-open" label="Open runs" error={errors.openRuns}
              hint={<>Queued + running (incl. blocked). Now: <span className="font-medium tabular-nums text-foreground">{formatNumber(status.data?.open_runs)}</span></>}>
              <Input id="limit-open" inputMode="numeric" value={form.openRuns} onChange={set("openRuns")} placeholder="No limit" />
            </FormField>
            <FormField id="limit-storage" label="Storage (GiB)" error={errors.storageGiB}
              hint={<>Measured hourly, so this is a soft limit. Now: <span className="font-medium tabular-nums text-foreground">{status.data?.storage_bytes != null ? formatBytes(status.data.storage_bytes) : "not measured yet"}</span></>}>
              <Input id="limit-storage" inputMode="decimal" value={form.storageGiB} onChange={set("storageGiB")} placeholder="No limit" />
            </FormField>
          </fieldset>
          {canEdit ? (
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" loading={save.isPending} disabled={!limits || !changed}>
                Save limits
              </Button>
              <Button type="button" variant="outline" disabled={!hasLimits(current) || save.isPending} onClick={() => setConfirmClear(true)}>
                Remove all limits
              </Button>
              <Button type="button" variant="ghost" size="sm" className="ml-auto" loading={recount.isPending} onClick={() => recount.mutate()}
                title="Rebuilds the open-run count from the runs table. Only needed if the drift alert fires.">
                Recount open runs
              </Button>
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">Only a global admin key can change limits.</p>
          )}
        </form>
      )}
      <ConfirmDialog
        open={confirmClear}
        onCancel={() => setConfirmClear(false)}
        tone="danger"
        loading={save.isPending}
        title={`Remove all limits on ${ns}?`}
        description="New runs in this namespace will no longer be refused, however fast they come."
        confirmLabel="Remove limits"
        onConfirm={() => {
          save.mutate(NO_LIMITS);
          setConfirmClear(false);
        }}
      />
    </SectionCard>
  );
}
