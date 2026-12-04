import { useEffect, useState } from "react";
import { AlertTriangle, Check, Copy } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { SelectField } from "@/components/ui/select";
import type { Role } from "@/types/sutra.types";
import { useCreateApiKey } from "../hooks";

const ROLE_OPTIONS: { value: Role; label: string; help: string }[] = [
  { value: "client", label: "Client", help: "Start, signal and read workflows; manage schedules. For apps and services." },
  { value: "worker", label: "Worker", help: "Poll for tasks and report results. For worker processes." },
  { value: "admin", label: "Admin", help: "Everything in this namespace, including limits, settings and keys." },
];

export function CreateKeyDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const create = useCreateApiKey();
  const [name, setName] = useState("");
  const [role, setRole] = useState<Role>("client");
  const [secret, setSecret] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (open) {
      setName("");
      setRole("client");
      setSecret(null);
      setCopied(false);
      create.reset();
    }
  }, [open]);

  const copy = async () => {
    if (!secret) return;
    try {
      await navigator.clipboard.writeText(secret);
      setCopied(true);
    } catch {
      /* clipboard blocked: the user can select the text */
    }
  };

  return (
    <Dialog open={open} onOpenChange={(o) => !create.isPending && onOpenChange(o)}>
      <DialogContent className="max-w-lg" onInteractOutside={(e) => secret && e.preventDefault()}>
        {secret ? (
          <>
            <DialogHeader>
              <DialogTitle>Copy your new API key</DialogTitle>
              <DialogDescription>Key "{name}" was created with the {role} role.</DialogDescription>
            </DialogHeader>
            <Alert variant="warning">
              <AlertTriangle />
              <AlertTitle>This is the only time you will see this key</AlertTitle>
              <AlertDescription>Copy it now and store it somewhere safe, like your secret manager. Sutra keeps only a hash of it.</AlertDescription>
            </Alert>
            <div className="flex gap-2">
              <Input readOnly value={secret} className="font-mono text-xs" onFocus={(e) => e.currentTarget.select()} aria-label="New API key" />
              <Button type="button" variant="outline" onClick={copy}>
                {copied ? <Check className="text-success" /> : <Copy />}
                {copied ? "Copied" : "Copy"}
              </Button>
            </div>
            <DialogFooter>
              <Button onClick={() => onOpenChange(false)}>{copied ? "Done" : "I saved it, close"}</Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>Create API key</DialogTitle>
              <DialogDescription>The key works only in the current namespace.</DialogDescription>
            </DialogHeader>
            <form
              id="create-key-form"
              className="space-y-4"
              onSubmit={async (e) => {
                e.preventDefault();
                if (!name.trim()) return;
                const res = await create.mutateAsync({ name: name.trim(), role });
                setSecret(res.key);
              }}
            >
              <FormField id="key-name" label="Name" required hint="Who or what uses it, for example billing-worker.">
                <Input id="key-name" autoFocus value={name} onChange={(e) => setName(e.target.value)} />
              </FormField>
              <FormField id="key-role" label="Role" hint={ROLE_OPTIONS.find((r) => r.value === role)?.help}>
                <SelectField id="key-role" value={role} onChange={setRole} options={ROLE_OPTIONS.map((r) => ({ value: r.value, label: r.label }))} />
              </FormField>
            </form>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)} disabled={create.isPending}>
                Cancel
              </Button>
              <Button type="submit" form="create-key-form" loading={create.isPending} disabled={!name.trim()}>
                Create key
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
