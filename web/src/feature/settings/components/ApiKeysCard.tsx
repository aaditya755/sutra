import { useId, useState } from "react";
import { KeyRound, Plus, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TableSkeleton } from "@/components/ui/TableSkeleton";
import { ErrorCard } from "@/components/ErrorCard";
import { RelativeTime } from "@/components/RelativeTime";
import { SectionCard } from "@/components/SectionCard";
import { cn } from "@/lib/utils";
import type { APIKey } from "@/types/sutra.types";
import { useApiKeys, useRevokeApiKey } from "../hooks";
import { CreateKeyDialog } from "./CreateKeyDialog";

const ROLE_VARIANT = { admin: "info", client: "verified", worker: "neutral", reader: "neutral" } as const;

export function ApiKeysCard() {
  const keys = useApiKeys();
  const revoke = useRevokeApiKey();
  const [source, setSource] = useState<APIKey | null>(null);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<APIKey | null>(null);
  const [showRevoked, setShowRevoked] = useState(false);
  const showRevokedId = useId();
  const allKeys = keys.data ?? [];
  const activeKeys = allKeys.filter((key) => !key.revoked_at);
  const replaced = new Set(activeKeys.map(k => k.replaces_id));
  const visibleKeys = showRevoked ? allKeys : activeKeys;

  return (
    <SectionCard
      title="API keys"
      padded={false}
      actions={
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          {activeKeys.length < allKeys.length && !keys.isError && (
            <label htmlFor={showRevokedId} className="flex cursor-pointer items-center gap-2 text-sm text-muted-foreground">
              <Checkbox id={showRevokedId} checked={showRevoked} onCheckedChange={(checked) => setShowRevoked(checked === true)} />
              Show revoked keys
            </label>
          )}
          <Button size="sm" onClick={() => { setSource(null); setCreating(true); }}>
            <Plus /> Create key
          </Button>
        </div>
      }
    >
      {keys.isLoading ? (
        <div className="p-4">
          <TableSkeleton rows={3} />
        </div>
      ) : keys.isError ? (
        <div className="p-4">
          <ErrorCard title="API keys couldn't be loaded" error={keys.error} onRetry={() => keys.refetch()} />
        </div>
      ) : visibleKeys.length === 0 ? (
        <div className="p-4">
          <EmptyState
            icon={<KeyRound />}
            title={allKeys.length ? "No active API keys" : "No API keys"}
            description={allKeys.length ? "Turn on Show revoked keys to see past keys." : "Create a key for each worker, service or person that talks to Sutra."}
          />
        </div>
      ) : (
        <Table>
          <TableHeader className="bg-muted/40">
            <TableRow className="hover:bg-transparent">
              <TableHead className="pl-4">Name</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>Prefix</TableHead>
              <TableHead>Created</TableHead>
              <TableHead>Last used</TableHead>
              <TableHead>Status</TableHead>
              <TableHead className="pr-4 text-right">Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {visibleKeys.map((k) => (
              <TableRow key={k.id} className={cn(k.revoked_at && "opacity-60")}>
                <TableCell className="pl-4 font-medium">
                  {k.name}
                  {k.replaces_id && <span className="block text-xs text-muted-foreground">Replacement for {allKeys.find(old => old.id === k.replaces_id)?.prefix ?? k.replaces_id}…</span>}
                  {k.namespace === "*" && <span className="ml-1.5 text-[11px] text-muted-foreground">(all namespaces)</span>}
                </TableCell>
                <TableCell>
                  <Badge variant={ROLE_VARIANT[k.role as keyof typeof ROLE_VARIANT] ?? "neutral"}>{k.role}</Badge>
                </TableCell>
                <TableCell className="font-mono text-xs">{k.prefix}…</TableCell>
                <TableCell className="text-xs">
                  <RelativeTime value={k.created_at} />
                </TableCell>
                <TableCell className="text-xs">
                  <RelativeTime value={k.last_used_at} empty="Never" />
                </TableCell>
                <TableCell>
                  {k.revoked_at ? (
                    <Badge variant="destructive" title={`Revoked ${new Date(k.revoked_at).toLocaleString()}`}>
                      Revoked
                    </Badge>
                  ) : k.expires_at && Date.parse(k.expires_at) <= Date.now() ? (
                    <Badge variant="destructive">Expired</Badge>
                  ) : (
                    <span><Badge variant="success">Active</Badge>
                      {k.expires_at && <span className="block text-xs">Expires {new Date(k.expires_at).toLocaleString()}</span>}
                    </span>
                  )}
                </TableCell>
                <TableCell className="pr-4 text-right">
                  {!k.revoked_at && !replaced.has(k.id) && (!k.expires_at || Date.parse(k.expires_at) > Date.now()) && (
                    <Button size="sm" variant="outline" onClick={() => { setSource(k); setCreating(true); }}>Rotate</Button>
                  )}
                  {!k.revoked_at && (
                    <Button size="sm" variant="destructiveOutline" onClick={() => setRevoking(k)}>
                      <Trash2 /> Revoke
                    </Button>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <CreateKeyDialog source={source} open={creating} onOpenChange={setCreating} />
      <ConfirmDialog
        open={!!revoking}
        title={`Revoke "${revoking?.name}"?`}
        description="Anything using this key (workers, services, people) gets 401 errors right away. This can't be undone."
        confirmLabel="Revoke key"
        tone="danger"
        loading={revoke.isPending}
        onConfirm={() => revoking && revoke.mutate(revoking.id, { onSuccess: () => setRevoking(null) })}
        onCancel={() => setRevoking(null)}
      />
    </SectionCard>
  );
}
