import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import type { QueueInfo, QueuePatch } from "@/types/sutra.types";
import { usePatchQueue } from "../hooks";

const str = (v?: number | null) => (v === undefined || v === null ? "" : String(v));

/** Builds a PATCH with only the fields that changed; an emptied limit is sent as null (cleared). */
function buildPatch(q: QueueInfo, maxRunning: string, maxRate: string, burst: string): { patch: QueuePatch; error?: string } {
  const patch: QueuePatch = {};
  const mr = maxRunning.trim();
  const rate = maxRate.trim();
  const b = burst.trim();
  if (mr && !/^\d+$/.test(mr)) return { patch, error: "Max running must be a whole number (0 or more)." };
  if (rate && (!Number.isFinite(Number(rate)) || Number(rate) <= 0)) return { patch, error: "Max rate must be a number above 0." };
  if (b && !/^\d+$/.test(b)) return { patch, error: "Burst must be a whole number." };

  const nextMax = mr ? Number(mr) : null;
  if (nextMax !== (q.max_running ?? null)) patch.max_running = nextMax;
  const nextRate = rate ? Number(rate) : null;
  if (nextRate !== (q.max_rate ?? null)) patch.max_rate = nextRate;
  const nextBurst = b ? Number(b) : 0;
  if (nextBurst !== (q.burst ?? 0)) patch.burst = nextBurst;
  return { patch };
}

export function EditQueueDialog({ queue, onClose }: { queue: QueueInfo | null; onClose: () => void }) {
  const save = usePatchQueue();
  const [maxRunning, setMaxRunning] = useState("");
  const [maxRate, setMaxRate] = useState("");
  const [burst, setBurst] = useState("");

  useEffect(() => {
    if (queue) {
      setMaxRunning(str(queue.max_running));
      setMaxRate(str(queue.max_rate));
      setBurst(queue.burst ? String(queue.burst) : "");
    }
  }, [queue]);

  if (!queue) return null;
  const { patch, error } = buildPatch(queue, maxRunning, maxRate, burst);
  const changed = Object.keys(patch).length > 0;

  return (
    <Dialog open={!!queue} onOpenChange={(o) => !o && !save.isPending && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>
            Edit limits for <span className="font-mono">{queue.name}</span>
          </DialogTitle>
          <DialogDescription>Leave a box empty for no limit. Changes apply to new tasks right away.</DialogDescription>
        </DialogHeader>
        <form
          id="queue-limits-form"
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (error || !changed) return;
            save.mutate({ queue: queue.name, patch }, { onSuccess: onClose });
          }}
        >
          <FormField id="q-max" label="Max running activities" hint="How many activity tasks from this queue may run at once.">
            <ClearableInput id="q-max" value={maxRunning} onChange={setMaxRunning} placeholder="No limit" />
          </FormField>
          <FormField id="q-rate" label="Max rate (tasks per second)" hint="How many activity tasks may start each second.">
            <ClearableInput id="q-rate" value={maxRate} onChange={setMaxRate} placeholder="No limit" />
          </FormField>
          <FormField id="q-burst" label="Burst" hint="Extra tasks allowed at once on top of the rate. Only used with a max rate.">
            <ClearableInput id="q-burst" value={burst} onChange={setBurst} placeholder="0" />
          </FormField>
          {error && (
            <p className="text-sm text-destructive" role="alert">
              {error}
            </p>
          )}
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button type="submit" form="queue-limits-form" loading={save.isPending} disabled={!!error || !changed}>
            Save limits
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ClearableInput({ id, value, onChange, placeholder }: { id: string; value: string; onChange: (v: string) => void; placeholder: string }) {
  return (
    <div className="flex gap-2">
      <Input id={id} inputMode="decimal" value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} />
      <Button type="button" variant="outline" onClick={() => onChange("")} disabled={!value}>
        Clear
      </Button>
    </div>
  );
}
