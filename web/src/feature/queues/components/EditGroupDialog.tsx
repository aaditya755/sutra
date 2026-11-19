import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import type { ConcurrencyGroup } from "@/types/sutra.types";
import { usePutGroup } from "../hooks";

/** `group` null = closed; `{key: ""}` = a new group (key typed by the user). */
export function EditGroupDialog({ group, onClose }: { group: ConcurrencyGroup | null; onClose: () => void }) {
  const save = usePutGroup();
  const [key, setKey] = useState("");
  const [max, setMax] = useState("");
  const isNew = group?.key === "";

  useEffect(() => {
    if (group) {
      setKey(group.key);
      setMax(group.key ? String(group.max_running) : "1");
    }
  }, [group]);

  if (!group) return null;
  const validMax = /^\d+$/.test(max.trim()) && Number(max) >= 1;
  const valid = key.trim() !== "" && validMax;

  return (
    <Dialog open={!!group} onOpenChange={(o) => !o && !save.isPending && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{isNew ? "Set a concurrency limit" : "Edit concurrency limit"}</DialogTitle>
          <DialogDescription>
            At most this many runs with the same concurrency key run at once. Extra runs wait as Queued and start in priority order.
          </DialogDescription>
        </DialogHeader>
        <form
          id="group-form"
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!valid) return;
            save.mutate({ key: key.trim(), maxRunning: Number(max) }, { onSuccess: onClose });
          }}
        >
          <FormField id="g-key" label="Concurrency key" required>
            <Input id="g-key" value={key} onChange={(e) => setKey(e.target.value)} disabled={!isNew} className="font-mono" autoFocus={isNew} />
          </FormField>
          <FormField id="g-max" label="Max running" required error={max && !validMax ? "Use a whole number, 1 or more." : undefined}>
            <Input id="g-max" inputMode="numeric" value={max} onChange={(e) => setMax(e.target.value)} autoFocus={!isNew} />
          </FormField>
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button type="submit" form="group-form" loading={save.isPending} disabled={!valid}>
            Save limit
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
