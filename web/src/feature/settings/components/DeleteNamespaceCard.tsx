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
      <div className="flex flex-wrap items-start justify-between gap-3">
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
      </div>
      <Dialog open={open} onOpenChange={changeOpen}>
        <DialogContent className="max-w-md" hideClose={remove.isPending}>
          <DialogHeader>
            <DialogTitle>{action}</DialogTitle>
            <DialogDescription>
              Sutra revokes the namespace’s API keys and removes its workflow history, schedules, queue limits,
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
