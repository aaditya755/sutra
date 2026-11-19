import { useEffect } from "react";
import { Controller, useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { useNavigate } from "react-router-dom";
import { z } from "zod";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { JsonField } from "@/components/JsonField";
import { parseJsonInput, parseTags } from "@/lib/json";
import { useStartWorkflow } from "../hooks";
import { workflowLink } from "../status";

const schema = z.object({
  workflow_id: z.string().trim().min(1, "Give the workflow an ID"),
  workflow_type: z.string().trim().min(1, "Enter the workflow type your worker registers"),
  queue: z.string().trim().min(1, "Enter the queue a worker listens on"),
  input: z.string().refine((v) => parseJsonInput(v).ok, "Input must be valid JSON"),
  tags: z.string().refine((v) => parseTags(v).ok, "Write tags as key=value, one per line"),
  concurrency_key: z.string(),
});
type FormValues = z.infer<typeof schema>;

const EMPTY: FormValues = { workflow_id: "", workflow_type: "", queue: "default", input: "", tags: "", concurrency_key: "" };

export function StartWorkflowDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const navigate = useNavigate();
  const start = useStartWorkflow();
  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: EMPTY });
  const { register, handleSubmit, control, reset, formState } = form;

  useEffect(() => {
    if (open) reset(EMPTY);
  }, [open, reset]);

  const submit = handleSubmit(async (v) => {
    const input = parseJsonInput(v.input);
    const tags = parseTags(v.tags);
    const res = await start.mutateAsync({
      workflow_id: v.workflow_id.trim(),
      workflow_type: v.workflow_type.trim(),
      queue: v.queue.trim(),
      input: input.ok ? input.value : undefined,
      tags: tags.ok ? tags.value : undefined,
      concurrency_key: v.concurrency_key.trim() || undefined,
    });
    onOpenChange(false);
    navigate(workflowLink(v.workflow_id.trim(), res.run_id));
  });

  return (
    <Dialog open={open} onOpenChange={(next) => !start.isPending && onOpenChange(next)}>
      <DialogContent className="max-h-[90dvh] max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Start workflow</DialogTitle>
          <DialogDescription>A worker listening on the queue picks it up and runs it.</DialogDescription>
        </DialogHeader>
        <form id="start-workflow-form" onSubmit={(e) => void submit(e)} className="space-y-4">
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
          <FormField id="wf-input" label="Input (JSON)" hint="Optional. Passed to the workflow as its input.">
            <Controller
              control={control}
              name="input"
              render={({ field }) => <JsonField id="wf-input" value={field.value} onChange={field.onChange} rows={5} />}
            />
          </FormField>
          <FormField id="wf-tags" label="Tags" hint="Optional. One per line, as key=value. You can filter the list by tag." error={formState.errors.tags?.message}>
            <Textarea id="wf-tags" rows={2} placeholder={"customer=acme\nregion=in"} className="font-mono text-xs" {...register("tags")} />
          </FormField>
          <FormField id="wf-ck" label="Concurrency key" hint="Optional. Runs with the same key share a running limit; extra runs wait as Queued.">
            <Input id="wf-ck" {...register("concurrency_key")} className="font-mono" />
          </FormField>
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={start.isPending}>
            Cancel
          </Button>
          <Button type="submit" form="start-workflow-form" loading={start.isPending}>
            Start workflow
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
