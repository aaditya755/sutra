import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { JsonField } from "@/components/JsonField";
import { parseJsonInput } from "@/lib/json";
import { useWorkflowActions } from "../hooks";

export function SignalDialog({ workflowId, runId, open, onOpenChange }: { workflowId: string; runId: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { signal } = useWorkflowActions(workflowId, runId);
  const [name, setName] = useState("");
  const [payload, setPayload] = useState("");

  useEffect(() => {
    if (open) {
      setName("");
      setPayload("");
    }
  }, [open]);

  const parsed = parseJsonInput(payload);
  const valid = name.trim() !== "" && parsed.ok;

  return (
    <Dialog open={open} onOpenChange={(next) => !signal.isPending && onOpenChange(next)}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>Send signal</DialogTitle>
          <DialogDescription>
            The workflow receives it the next time its code waits for a signal with this name.
          </DialogDescription>
        </DialogHeader>
        <form
          id="signal-form"
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!valid) return;
            signal.mutate({ name: name.trim(), payload: parsed.ok ? parsed.value : undefined }, { onSuccess: () => onOpenChange(false) });
          }}
        >
          <FormField id="signal-name" label="Signal name" required>
            <Input id="signal-name" autoFocus value={name} onChange={(e) => setName(e.target.value)} className="font-mono" placeholder="approve" />
          </FormField>
          <FormField id="signal-payload" label="Payload (JSON)" hint="Optional.">
            <JsonField id="signal-payload" value={payload} onChange={setPayload} rows={5} />
          </FormField>
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={signal.isPending}>
            Cancel
          </Button>
          <Button type="submit" form="signal-form" loading={signal.isPending} disabled={!valid}>
            Send signal
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
