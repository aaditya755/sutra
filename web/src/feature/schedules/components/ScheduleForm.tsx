import { useMemo } from "react";
import { Controller, useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { CalendarClock, Repeat } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField, fieldSectionClass } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { SelectField } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { JsonField } from "@/components/JsonField";
import { isGoDuration, isZeroDuration } from "@/lib/format";
import { jsonToText, parseJsonInput, parseTags, tagsToText } from "@/lib/json";
import type { OverlapPolicy, Schedule, ScheduleInput } from "@/types/sutra.types";
import { OVERLAP_OPTIONS } from "../labels";

const optionalDuration = z
  .string()
  .refine((v) => !v.trim() || isGoDuration(v), "Use a duration like 30s, 15m, 1h or 1h30m");

const schema = z
  .object({
    id: z
      .string()
      .trim()
      .min(1, "Give the schedule an ID")
      .regex(/^[A-Za-z0-9._:-]+$/, "Use letters, numbers, dot, dash, underscore or colon"),
    mode: z.enum(["cron", "interval"]),
    cron: z.string(),
    interval: z.string(),
    timezone: z.string(),
    jitter: optionalDuration,
    start_at: z.string(),
    end_at: z.string(),
    overlap: z.enum(["SKIP", "BUFFER_ONE", "ALLOW_ALL", "CANCEL_OTHER", "TERMINATE_OTHER"]),
    catchup_window: optionalDuration,
    workflow_type: z.string().trim().min(1, "Enter the workflow type to start"),
    queue: z.string().trim().min(1, "Enter the queue a worker listens on"),
    input: z.string().refine((v) => parseJsonInput(v).ok, "Input must be valid JSON"),
    tags: z.string().refine((v) => parseTags(v).ok, "Write tags as key=value, one per line"),
    concurrency_key: z.string(),
    priority: z.string().refine((v) => !v.trim() || /^-?\d+$/.test(v.trim()), "Use a whole number"),
    execution_timeout: optionalDuration,
    run_timeout: optionalDuration,
    note: z.string(),
    paused: z.boolean(),
  })
  .superRefine((v, ctx) => {
    if (v.mode === "cron" && !v.cron.trim()) {
      ctx.addIssue({ code: "custom", path: ["cron"], message: 'Enter a cron expression, like "*/5 * * * *" or "@hourly"' });
    }
    if (v.mode === "interval") {
      if (!isGoDuration(v.interval) || isZeroDuration(v.interval)) {
        ctx.addIssue({ code: "custom", path: ["interval"], message: "Enter an interval like 15m or 1h" });
      }
    }
    if (v.start_at && v.end_at && new Date(v.end_at) <= new Date(v.start_at)) {
      ctx.addIssue({ code: "custom", path: ["end_at"], message: "End must be after start" });
    }
  });

export type ScheduleFormValues = z.infer<typeof schema>;

/** ISO time -> value for <input type="datetime-local"> (local time). */
function toLocalInput(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
function fromLocalInput(v: string): string | undefined {
  if (!v) return undefined;
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

export function defaultsFrom(s?: Schedule): ScheduleFormValues {
  return {
    id: s?.id ?? "",
    mode: s && !s.spec.cron && !isZeroDuration(s.spec.interval) ? "interval" : "cron",
    cron: s?.spec.cron ?? "",
    interval: s && !isZeroDuration(s.spec.interval) ? (s.spec.interval ?? "") : "",
    timezone: s?.spec.timezone ?? "",
    jitter: isZeroDuration(s?.spec.jitter) ? "" : (s?.spec.jitter ?? ""),
    start_at: toLocalInput(s?.spec.start_at),
    end_at: toLocalInput(s?.spec.end_at),
    overlap: (s?.overlap || "SKIP") as OverlapPolicy,
    catchup_window: isZeroDuration(s?.catchup_window) ? "" : (s?.catchup_window ?? ""),
    workflow_type: s?.action.workflow_type ?? "",
    queue: s?.action.queue ?? "default",
    input: jsonToText(s?.action.input),
    tags: tagsToText(s?.action.tags),
    concurrency_key: s?.action.concurrency_key ?? "",
    priority: s?.action.priority ? String(s.action.priority) : "",
    execution_timeout: isZeroDuration(s?.action.execution_timeout) ? "" : (s?.action.execution_timeout ?? ""),
    run_timeout: isZeroDuration(s?.action.run_timeout) ? "" : (s?.action.run_timeout ?? ""),
    note: s?.note ?? "",
    paused: s?.paused ?? false,
  };
}

export function toScheduleInput(v: ScheduleFormValues): ScheduleInput {
  const input = parseJsonInput(v.input);
  const tags = parseTags(v.tags);
  const blank = (x: string) => x.trim() || undefined;
  return {
    id: v.id.trim(),
    spec: {
      cron: v.mode === "cron" ? v.cron.trim() : undefined,
      interval: v.mode === "interval" ? v.interval.trim() : undefined,
      timezone: blank(v.timezone),
      jitter: blank(v.jitter),
      start_at: fromLocalInput(v.start_at),
      end_at: fromLocalInput(v.end_at),
    },
    overlap: v.overlap,
    catchup_window: blank(v.catchup_window),
    paused: v.paused,
    note: blank(v.note),
    action: {
      workflow_type: v.workflow_type.trim(),
      queue: v.queue.trim(),
      input: input.ok ? input.value : undefined,
      tags: tags.ok ? tags.value : undefined,
      concurrency_key: blank(v.concurrency_key),
      priority: v.priority.trim() ? Number(v.priority.trim()) : undefined,
      execution_timeout: blank(v.execution_timeout),
      run_timeout: blank(v.run_timeout),
    },
  };
}

function timezones(): string[] {
  const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] };
  try {
    return intl.supportedValuesOf?.("timeZone") ?? [];
  } catch {
    return [];
  }
}

export function ScheduleForm({
  initial,
  editing,
  saving,
  onSubmit,
  onCancel,
}: {
  initial?: Schedule;
  editing?: boolean;
  saving?: boolean;
  onSubmit: (input: ScheduleInput) => void;
  onCancel: () => void;
}) {
  const form = useForm<ScheduleFormValues>({ resolver: zodResolver(schema), defaultValues: defaultsFrom(initial) });
  const { register, control, handleSubmit, watch, formState } = form;
  const errors = formState.errors;
  const mode = watch("mode");
  const overlap = watch("overlap");
  const zones = useMemo(timezones, []);

  return (
    <form onSubmit={handleSubmit((v) => onSubmit(toScheduleInput(v)))} className="space-y-6" noValidate>
      <section className={fieldSectionClass}>
        <div>
          <h2 className="text-sm font-semibold">When it fires</h2>
          <p className="text-meta">Use a cron expression or a fixed interval.</p>
        </div>
        <FormField id="s-id" label="Schedule ID" required error={errors.id?.message} hint={editing ? "The ID can't be changed." : "For example nightly-report."}>
          <Input id="s-id" {...register("id")} disabled={editing} className="font-mono" autoFocus={!editing} />
        </FormField>
        <Controller
          control={control}
          name="mode"
          render={({ field }) => (
            <Segmented
              label="Schedule kind"
              value={field.value}
              onChange={field.onChange}
              options={[
                { value: "cron", label: "Cron", icon: CalendarClock },
                { value: "interval", label: "Interval", icon: Repeat },
              ]}
            />
          )}
        />
        <div className="grid gap-4 sm:grid-cols-2">
          {mode === "cron" ? (
            <FormField id="s-cron" label="Cron expression" required error={errors.cron?.message} hint='Five fields (minute hour day month weekday), or @hourly / @daily. Example: "0 9 * * MON-FRI".'>
              <Input id="s-cron" {...register("cron")} className="font-mono" placeholder="*/5 * * * *" />
            </FormField>
          ) : (
            <FormField id="s-interval" label="Interval" required error={errors.interval?.message} hint="How often it fires, like 30s, 15m or 2h.">
              <Input id="s-interval" {...register("interval")} className="font-mono" placeholder="15m" />
            </FormField>
          )}
          <FormField id="s-tz" label="Timezone" hint="IANA name, like Asia/Kolkata. Empty means UTC.">
            <Input id="s-tz" list="s-tz-list" {...register("timezone")} placeholder="UTC" />
            <datalist id="s-tz-list">
              {zones.map((z) => (
                <option key={z} value={z} />
              ))}
            </datalist>
          </FormField>
          <FormField id="s-jitter" label="Jitter" error={errors.jitter?.message} hint="Optional. Waits a random time up to this much on each fire, to spread load.">
            <Input id="s-jitter" {...register("jitter")} className="font-mono" placeholder="30s" />
          </FormField>
          <FormField id="s-catchup" label="Catch-up window" error={errors.catchup_window?.message} hint="If Sutra was down, fires missed within this window still run. Default 1h.">
            <Input id="s-catchup" {...register("catchup_window")} className="font-mono" placeholder="1h" />
          </FormField>
          <FormField id="s-start" label="Start at" hint="Optional. No fires before this time (your local time).">
            <Input id="s-start" type="datetime-local" {...register("start_at")} />
          </FormField>
          <FormField id="s-end" label="End at" error={errors.end_at?.message} hint="Optional. No fires after this time (your local time).">
            <Input id="s-end" type="datetime-local" {...register("end_at")} />
          </FormField>
        </div>
        <FormField id="s-overlap" label="If the last run is still open" hint={OVERLAP_OPTIONS.find((o) => o.value === overlap)?.help}>
          <Controller
            control={control}
            name="overlap"
            render={({ field }) => (
              <SelectField
                id="s-overlap"
                value={field.value}
                onChange={field.onChange}
                options={OVERLAP_OPTIONS.map((o) => ({ value: o.value, label: o.label }))}
                className="sm:max-w-xs"
              />
            )}
          />
        </FormField>
        <ul className="grid gap-1 rounded-lg bg-muted/40 p-3 text-xs text-muted-foreground sm:grid-cols-2">
          {OVERLAP_OPTIONS.map((o) => (
            <li key={o.value}>
              <span className="font-medium text-foreground">{o.label}:</span> {o.help}
            </li>
          ))}
        </ul>
      </section>

      <section className={fieldSectionClass}>
        <div>
          <h2 className="text-sm font-semibold">What it starts</h2>
          <p className="text-meta">Each fire starts one workflow run with these settings.</p>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField id="s-type" label="Workflow type" required error={errors.workflow_type?.message}>
            <Input id="s-type" {...register("workflow_type")} />
          </FormField>
          <FormField id="s-queue" label="Queue" required error={errors.queue?.message}>
            <Input id="s-queue" {...register("queue")} />
          </FormField>
        </div>
        <FormField id="s-input" label="Input (JSON)" hint="Optional. The same input is passed to every run.">
          <Controller
            control={control}
            name="input"
            render={({ field }) => <JsonField id="s-input" value={field.value} onChange={field.onChange} rows={6} error={errors.input?.message} />}
          />
        </FormField>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField id="s-tags" label="Tags" error={errors.tags?.message} hint="Optional. One per line, as key=value.">
            <Textarea id="s-tags" rows={3} {...register("tags")} className="font-mono text-xs" placeholder={"team=billing"} />
          </FormField>
          <div className="space-y-4">
            <FormField id="s-ck" label="Concurrency key" hint="Optional. Runs with the same key share a running limit.">
              <Input id="s-ck" {...register("concurrency_key")} className="font-mono" />
            </FormField>
            <FormField id="s-priority" label="Priority" error={errors.priority?.message} hint="Optional. Higher starts first among queued runs.">
              <Input id="s-priority" inputMode="numeric" {...register("priority")} placeholder="0" />
            </FormField>
          </div>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField
            id="s-exec-timeout"
            label="Execution timeout"
            error={errors.execution_timeout?.message}
            hint="Optional. Each started workflow closes as Timed out after this long, across continue-as-new. E.g. 2h."
          >
            <Input id="s-exec-timeout" {...register("execution_timeout")} className="font-mono" placeholder="none" />
          </FormField>
          <FormField id="s-run-timeout" label="Run timeout" error={errors.run_timeout?.message} hint="Optional. Limits each run; a continue-as-new run gets a fresh one. E.g. 30m.">
            <Input id="s-run-timeout" {...register("run_timeout")} className="font-mono" placeholder="none" />
          </FormField>
        </div>
      </section>

      <section className={fieldSectionClass}>
        <FormField id="s-note" label="Note" hint="Optional. Shown on the schedule, for example why it was paused.">
          <Input id="s-note" {...register("note")} />
        </FormField>
        <Controller
          control={control}
          name="paused"
          render={({ field }) => (
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={field.value} onCheckedChange={(c) => field.onChange(c === true)} />
              Paused (no fires until resumed)
            </label>
          )}
        />
      </section>

      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
          Cancel
        </Button>
        <Button type="submit" loading={saving}>
          {editing ? "Save schedule" : "Create schedule"}
        </Button>
      </div>
    </form>
  );
}
