import { useEffect } from "react";
import { Controller, useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { useNavigate } from "react-router-dom";
import { z } from "zod";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { JsonField } from "@/components/JsonField";
import { isGoDuration } from "@/lib/format";
import { parseJsonInput, parseTags } from "@/lib/json";
import { useSignalWithStart, useStartWorkflow } from "../hooks";
import { workflowLink } from "../status";

const duration = z.string().refine((v) => !v.trim() || isGoDuration(v), "Use a Go duration, like 30m, 2h or 1h30m");

const schema = z
  .object({
    workflow_id: z.string().trim().min(1, "Give the workflow an ID"),
    workflow_type: z.string().trim().min(1, "Enter the workflow type your worker registers"),
    queue: z.string().trim().min(1, "Enter the queue a worker listens on"),
    input: z.string().refine((v) => parseJsonInput(v).ok, "Input must be valid JSON"),
    tags: z.string().refine((v) => parseTags(v).ok, "Write tags as key=value, one per line"),
    concurrency_key: z.string(),
    execution_timeout: duration,
    run_timeout: duration,
    signal_with_start: z.boolean(),
    signal_name: z.string(),
    signal_payload: z.string().refine((v) => parseJsonInput(v).ok, "Payload must be valid JSON"),
  })
  .refine((v) => !v.signal_with_start || v.signal_name.trim() !== "", { path: ["signal_name"], message: "Enter the signal name" });
type FormValues = z.infer<typeof schema>;

const EMPTY: FormValues = {
  workflow_id: "",
  workflow_type: "",
  queue: "default",
  input: "",
  tags: "",
  concurrency_key: "",
  execution_timeout: "",
  run_timeout: "",
  signal_with_start: false,
  signal_name: "",
  signal_payload: "",
};

export function StartWorkflowDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const navigate = useNavigate();
  const start = useStartWorkflow();
  const sws = useSignalWithStart();
  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: EMPTY });
  const { register, handleSubmit, control, reset, formState, watch } = form;
  const withSignal = watch("signal_with_start");
  const pending = start.isPending || sws.isPending;

  useEffect(() => {
    if (open) reset(EMPTY);
  }, [open, reset]);

  const submit = handleSubmit(async (v) => {
    const input = parseJsonInput(v.input);
    const tags = parseTags(v.tags);
    const wid = v.workflow_id.trim();
    const common = {
      workflow_type: v.workflow_type.trim(),
      queue: v.queue.trim(),
      input: input.ok ? input.value : undefined,
      tags: tags.ok ? tags.value : undefined,
      concurrency_key: v.concurrency_key.trim() || undefined,
      execution_timeout: v.execution_timeout.trim() || undefined,
      run_timeout: v.run_timeout.trim() || undefined,
    };
    let runId: string;
    if (v.signal_with_start) {
      const payload = parseJsonInput(v.signal_payload);
      const res = await sws.mutateAsync({
        workflowId: wid,
        body: {
          ...common,
          signal_name: v.signal_name.trim(),
          signal_payload: payload.ok ? payload.value : undefined,
          request_id: crypto.randomUUID(),
        },
      });
      runId = res.run_id;
    } else {
      const res = await start.mutateAsync({ workflow_id: wid, ...common });
      runId = res.run_id;
    }
    onOpenChange(false);
    navigate(workflowLink(wid, runId));
  });

  return (
    <Dialog open={open} onOpenChange={(next) => !pending && onOpenChange(next)}>
      <DialogContent className="max-h-[92dvh] max-w-2xl overflow-y-auto lg:max-w-5xl">
        <DialogHeader>
          <DialogTitle>{withSignal ? "Signal-With-Start" : "Start workflow"}</DialogTitle>
          <DialogDescription>
            {withSignal
              ? "If this workflow ID has an open run, the signal goes to it. If not, a new run starts and gets the signal first. Both happen in one step, so the signal is never lost."
              : "A worker listening on the queue picks it up and runs it."}
          </DialogDescription>
        </DialogHeader>
        <form id="start-workflow-form" onSubmit={(e) => void submit(e)} className="grid gap-x-8 gap-y-4 lg:grid-cols-2">
          <div className="min-w-0 space-y-4">
          <FormField id="wf-id" label="Workflow ID" required error={formState.errors.workflow_id?.message} hint="Your own ID, for example order-1234. Must be unique among open runs.">
            <Input id="wf-id" autoFocus {...register("workflow_id")} className="font-mono" />
          </FormField>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField id="wf-type" label="Workflow type" required error={formState.errors.workflow_type?.message}>
              <Input id="wf-type" {...register("workflow_type")} />
            </FormField>
            <FormField id="wf-queue" label="Queue" required error={formState.errors.queue?.message}>
              <Input id="wf-queue" {...register("queue")} />
            </FormField>
          </div>
          <FormField id="wf-input" label="Input (JSON)" hint={withSignal ? "Optional. Used only if a new run is started." : "Optional. Passed to the workflow as its input."}>
            <Controller
              control={control}
              name="input"
              render={({ field }) => <JsonField id="wf-input" value={field.value} onChange={field.onChange} rows={4} />}
            />
          </FormField>

          <FormField id="wf-tags" label="Tags" hint="Optional. One per line, as key=value. You can filter the list by tag." error={formState.errors.tags?.message}>
            <Textarea id="wf-tags" rows={2} placeholder={"customer=acme\nregion=in"} className="font-mono text-xs" {...register("tags")} />
          </FormField>
          </div>
          <div className="min-w-0 space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField
              id="wf-exec-timeout"
              label="Execution timeout"
              error={formState.errors.execution_timeout?.message}
              hint="Optional. Limits the whole workflow, across continue-as-new. E.g. 2h."
            >
              <Input id="wf-exec-timeout" placeholder="none" {...register("execution_timeout")} className="font-mono" />
            </FormField>
            <FormField id="wf-run-timeout" label="Run timeout" error={formState.errors.run_timeout?.message} hint="Optional. Limits one run; each continue-as-new run gets a fresh one. E.g. 30m.">
              <Input id="wf-run-timeout" placeholder="none" {...register("run_timeout")} className="font-mono" />
            </FormField>
          </div>

          <FormField id="wf-ck" label="Concurrency key" hint="Optional. Runs with the same key share a running limit; extra runs wait as Queued.">
            <Input id="wf-ck" {...register("concurrency_key")} className="font-mono" />
          </FormField>

          <div className="space-y-3 rounded-lg border bg-muted/30 p-4">
            <div className="flex items-start gap-2.5">
              <Controller
                control={control}
                name="signal_with_start"
                render={({ field }) => <Checkbox id="wf-sws" checked={field.value} onCheckedChange={(c) => field.onChange(c === true)} className="mt-0.5" />}
              />
              <div>
                <Label htmlFor="wf-sws" className="cursor-pointer">Signal-With-Start</Label>
                <p className="text-xs text-muted-foreground">Send a signal too. Signals the open run of this ID if there is one; otherwise starts a run with the signal waiting for it.</p>
              </div>
            </div>
            {withSignal && (
              <div className="grid gap-4">
                <FormField id="wf-sig-name" label="Signal name" required error={formState.errors.signal_name?.message}>
                  <Input id="wf-sig-name" {...register("signal_name")} className="font-mono" placeholder="add-item" />
                </FormField>
                <FormField id="wf-sig-payload" label="Signal payload (JSON)" error={formState.errors.signal_payload?.message} hint="Optional.">
                  <Controller
                    control={control}
                    name="signal_payload"
                    render={({ field }) => <JsonField id="wf-sig-payload" value={field.value} onChange={field.onChange} rows={3} />}
                  />
                </FormField>
              </div>
            )}
          </div>
          </div>
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={pending}>
            Cancel
          </Button>
          <Button type="submit" form="start-workflow-form" loading={pending}>
            {withSignal ? "Signal or start" : "Start workflow"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
