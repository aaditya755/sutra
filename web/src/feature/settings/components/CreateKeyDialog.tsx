import { useEffect, useState } from "react";
import { AlertTriangle, Check, Copy } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FormField } from "@/components/ui/Field";
import { Input } from "@/components/ui/input";
import { SelectField } from "@/components/ui/select";
import type { APIKey, Role } from "@/types/sutra.types";
import { useRoles } from "../Access";
import { useNamespace } from "../../namespace/namespaceStore";
import { useCreateApiKey } from "../hooks";

const ROLE_OPTIONS: { value: Role; label: string; help: string }[] = [
  { value: "client", label: "Client", help: "Start, signal and read workflows; manage schedules. For apps and services." },
  { value: "worker", label: "Worker", help: "Poll for tasks and report results. For worker processes." },
  { value: "viewer", label: "Viewer", help: "View recent counts by queue, workflow type and status only." },
  { value: "reader", label: "Reader", help: "Read workflow contents and export history. Cannot change workflows or manage keys." },
  { value: "admin", label: "Admin", help: "Everything in this namespace, including limits, settings and keys." },
];

export function CreateKeyDialog({ open, onOpenChange, source }: { source: APIKey | null; open: boolean; onOpenChange: (open: boolean) => void }) {
  const create = useCreateApiKey();
  const ns = useNamespace();
  const roles = useRoles(ns);
  const options = [...ROLE_OPTIONS.filter(r=>ns!=="*" || r.value==="admin"), ...(roles.data?.roles ?? []).map(r=>({value:r.name,label:r.name,help:r.permissions.join(", ")}))];
  const [expiry, setExpiry] = useState("");
  const [name, setName] = useState("");
  const [role, setRole] = useState<Role>("client");
  const [secret, setSecret] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (open) {
      setName(source?.name ?? "");
      setRole(source?.role ?? (ns==="*" ? "admin" : "client"));
      setExpiry("");
      setSecret(null);
      setCopied(false);
      create.reset();
    } else {
      setSecret(null);
      create.reset();
    }
  }, [open, source]);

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
              <DialogDescription>Key "{name}" was created with the {role} role. {source && "Switch consumers to this key, verify usage, then revoke the previous key."}</DialogDescription>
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
              <DialogTitle>{source ? "Rotate API key" : "Create API key"}</DialogTitle>
              <DialogDescription>{source ? `Replace ${source.prefix}… with the same ${source.role} role. The old key stays valid until expiry or revocation.` : "The key works only in the current namespace."}</DialogDescription>
            </DialogHeader>
            <form
              id="create-key-form"
              className="space-y-4"
              onSubmit={async (e) => {
                e.preventDefault();
                if (!name.trim()) return;
                if (source && !expiry) return;
                const body = source
                  ? { replaces_id: source.id, expires_at: new Date(expiry).toISOString() }
                  : { name: name.trim(), role, expires_at: expiry ? new Date(expiry).toISOString() : undefined };
                create.mutate(body, { onSuccess: (res) => setSecret(res.key) });
              }}
            >
              {!source && <>
              <FormField id="key-name" label="Name" required hint="Who or what uses it, for example billing-worker.">
                <Input id="key-name" autoFocus value={name} onChange={(e) => setName(e.target.value)} />
              </FormField>
              <FormField id="key-role" label="Role" hint={options.find((r) => r.value === role)?.help}>
                <SelectField id="key-role" value={role} onChange={setRole} options={options.map((r) => ({ value: r.value, label: r.label }))} />
              </FormField>
              </>}
              <FormField id="key-expiry" label="Expires" required={!!source} hint={source ? "Choose a future local time." : "Local time. Leave blank only for a key with no expiry."}>
                <Input id="key-expiry" type="datetime-local" value={expiry} onChange={(e) => setExpiry(e.target.value)} />
              </FormField>
              {create.error && <p role="alert">{create.error.message}</p>}
            </form>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)} disabled={create.isPending}>
                Cancel
              </Button>
              <Button type="submit" form="create-key-form" loading={create.isPending} disabled={!name.trim() || (!!source && !expiry)}>
                {source ? "Create replacement" : "Create key"}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
