import { useId, useState, type FormEvent } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { api } from "@/services/api";
import type { Namespace } from "@/types/sutra.types";
import { namespaceKeys, setNamespace } from "./namespaceStore";

export function CreateNamespaceDialog() {
  const id = useId();
  const [open, setOpen] = useState(false);
  const queryClient = useQueryClient();
  const create = useMutation({
    mutationFn: (body: { name: string; retention_days: number }) =>
      api.post<Namespace>("/namespaces", body),
    onSuccess: async (namespace) => {
      await queryClient.cancelQueries({ queryKey: namespaceKeys.list });
      queryClient.setQueryData<{ namespaces: Namespace[] }>(namespaceKeys.list, (cached) => ({
        namespaces: [...(cached?.namespaces ?? []).filter((item) => item.name !== namespace.name), namespace],
      }));
      setNamespace(namespace.name);
      setOpen(false);
      void queryClient.invalidateQueries({ queryKey: namespaceKeys.list });
    },
  });

  function changeOpen(next: boolean) {
    if (create.isPending) return;
    create.reset();
    setOpen(next);
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (create.isPending) return;
    const fields = new FormData(event.currentTarget);
    create.mutate({
      name: String(fields.get("name")),
      retention_days: Number(fields.get("retention")),
    });
  }

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogTrigger asChild>
        <button type="button" className="inline-flex items-center gap-1 rounded-sm px-1 py-1 text-xs font-medium text-thread hover:underline focus-visible:outline-2 focus-visible:outline-thread">
          <Plus className="size-3.5" aria-hidden="true" />
          Create namespace
        </button>
      </DialogTrigger>
      <DialogContent className="max-w-sm" hideClose={create.isPending}>
        <DialogHeader>
          <DialogTitle>Create namespace</DialogTitle>
          <DialogDescription>Choose a name and retention period for closed workflow runs.</DialogDescription>
        </DialogHeader>
        <form className="space-y-4" onSubmit={submit}>
          <FormField id={`${id}-name`} label="Namespace name" hint="Start with a letter or number. You can also use hyphens and underscores.">
            <Input id={`${id}-name`} name="name" required pattern={"[a-zA-Z0-9][a-zA-Z0-9_\\-]*"} aria-describedby={`${id}-name-hint`} disabled={create.isPending} />
          </FormField>
          <FormField id={`${id}-retention`} label="Retention (days)">
            <Input id={`${id}-retention`} name="retention" type="number" required min={1} max={3650} defaultValue={30} disabled={create.isPending} />
          </FormField>
          {create.error && <p role="alert" className="text-sm text-destructive">{create.error.message}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={create.isPending} onClick={() => changeOpen(false)}>Cancel</Button>
            <Button type="submit" disabled={create.isPending}>{create.isPending ? "Creating…" : "Create namespace"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
