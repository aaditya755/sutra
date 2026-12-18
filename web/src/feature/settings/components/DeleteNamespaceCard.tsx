import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { SectionCard } from "@/components/SectionCard";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { api, ApiError, nsPath } from "@/services/api";
import type { Namespace } from "@/types/sutra.types";
import { namespaceKeys } from "../../namespace/namespaceStore";

export function DeleteNamespaceCard({ namespace }: { namespace: Namespace }) {
  const [open, setOpen] = useState(false);
  const [confirm, setConfirm] = useState("");
  const queryClient = useQueryClient();
  const [policyName, setPolicyName] = useState("");
  const [days, setDays] = useState(String(namespace.recovery_days ?? 7));
  const update = useMutation({
    mutationFn: (protect: boolean) => namespace.deleting
      ? api.post(nsPath(namespace.name, "/cancel-deletion"), { confirm: policyName, deletion_id: namespace.deletion_id })
      : api.put(nsPath(namespace.name, "/deletion-policy"), { confirm: policyName, protected: protect, recovery_days: Number(days) }),
    onSuccess: () => setPolicyName(""),
    onSettled: () => queryClient.invalidateQueries({ queryKey: namespaceKeys.list }),
  });
  const canCancel = namespace.deleting && namespace.deletion_id && namespace.purge_after && Date.parse(namespace.purge_after) > Date.now();
  const remove = useMutation({
    mutationFn: () => api.delete<void>(nsPath(namespace.name, ""), { confirm }),
    onSuccess: async () => {
      await queryClient.cancelQueries({ queryKey: namespaceKeys.list });
      queryClient.setQueryData<{ namespaces: Namespace[] }>(namespaceKeys.list, (cached) => cached && ({
        namespaces: cached.namespaces.map((item) => item.name === namespace.name
          ? { ...item, deleting: true, deletion_error: undefined }
          : item),
      }));
      setOpen(false);
      void queryClient.invalidateQueries({ queryKey: namespaceKeys.list });
    },
    onError: () => { void queryClient.invalidateQueries({ queryKey: namespaceKeys.list }); },
  });

  function changeOpen(next: boolean) {
    if (remove.isPending) return;
    setConfirm("");
    remove.reset();
    setOpen(next);
  }

  const error = remove.error instanceof ApiError && [502, 504].includes(remove.error.status)
    ? "Couldn’t reach Sutra to confirm the request. Try again."
    : remove.error?.message;
  const action = namespace.deleting ? "Retry deletion" : "Delete namespace";
  return (
    <SectionCard title="Delete namespace" className="border-destructive/40">
      {(!namespace.deleting || canCancel) && (
        <div className="mb-4 space-y-3 text-sm">
          <p>{canCancel
            ? `Cancel before ${new Date(namespace.purge_after!).toLocaleString()}. Keys stay revoked and schedules stay paused.`
            : `Deletion protection is ${namespace.deletion_protected ? "on" : "off"}. Current recovery window is ${namespace.recovery_days} days.`}</p>
          {!canCancel && <FormField id="days" label="Recovery days" hint="Choose 0–90. Zero allows immediate permanent deletion.">
            <Input type="number" min={0} max={90} id="days" value={days} onChange={e => setDays(e.target.value)} />
          </FormField>}
          <FormField id="policy-confirm" label={`Type ${namespace.name} to confirm`}>
            <Input id="policy-confirm" autoComplete="off" value={policyName} onChange={e => setPolicyName(e.target.value)} />
          </FormField>
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={policyName !== namespace.name || update.isPending || (!canCancel && !days)} onClick={() => update.mutate(true)}>
              {canCancel ? "Cancel deletion" : "Save and protect"}
            </Button>
            {!canCancel && <Button variant="destructiveOutline" disabled={policyName !== namespace.name || update.isPending || !days} onClick={() => update.mutate(false)}>Save without protection</Button>}
          </div>
          {update.error && <p role="alert">{update.error.message}</p>}
        </div>
      )}
      {!canCancel && !namespace.deletion_protected && <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="max-w-lg space-y-2 text-sm text-muted-foreground">
          {namespace.deleting ? (
            namespace.deletion_error
              ? <p role="alert">{namespace.deletion_error}</p>
              : <p role="status">Deletion is in progress. Sutra is removing stored data and will switch namespaces when cleanup completes.</p>
          ) : <p>Permanently remove this namespace and its workflow data. Stop active workflows and pause all schedules first.</p>}
        </div>
        {(!namespace.deleting || namespace.deletion_error) && (
          <Button variant="destructive" onClick={() => changeOpen(true)}>{action}</Button>
        )}
      </div>}
      <Dialog open={open} onOpenChange={changeOpen}>
        <DialogContent className="max-w-md" hideClose={remove.isPending}>
          <DialogHeader>
            <DialogTitle>{action}</DialogTitle>
            <DialogDescription>
              Sutra revokes keys immediately. After {namespace.recovery_days} days it removes its workflow history, schedules, queue limits,
              concurrency groups, and bucket payloads and archives. The name stays reserved after deletion.
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={(event) => {
            event.preventDefault();
            if (confirm === namespace.name && !remove.isPending) remove.mutate();
          }}>
            <FormField id="confirm-namespace-deletion" label={<>Type <span className="font-mono">{namespace.name}</span> to confirm</>}>
              <Input id="confirm-namespace-deletion" value={confirm} onChange={(event) => setConfirm(event.target.value)} autoComplete="off" disabled={remove.isPending} />
            </FormField>
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            <DialogFooter>
              <Button type="button" variant="outline" disabled={remove.isPending} onClick={() => changeOpen(false)}>Cancel</Button>
              <Button type="submit" variant="destructive" disabled={confirm !== namespace.name || remove.isPending}>
                {remove.isPending ? "Requesting deletion…" : action}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </SectionCard>
  );
}
