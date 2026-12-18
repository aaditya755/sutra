import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { useNamespace, namespaceKeys } from "../namespace/namespaceStore";
import { settingsApi } from "./api";
import type { CreateAPIKeyRequest, NamespaceLimits } from "../../types/sutra.types";

const keysKey = (ns: string) => ["api-keys", ns] as const;

export function useApiKeys() {
  const ns = useNamespace();
  return useQuery({
    queryKey: keysKey(ns),
    queryFn: () => settingsApi.keys(ns),
    select: (d) => [...(d.keys ?? [])].sort((a, b) => Number(!!a.revoked_at) - Number(!!b.revoked_at) || a.name.localeCompare(b.name)),
    enabled: !!ns,
  });
}

export function useCreateApiKey() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    gcTime: 0,
    mutationFn: (body: CreateAPIKeyRequest | { replaces_id: string; expires_at: string }) =>
      "replaces_id" in body ? settingsApi.replaceKey(ns, body.replaces_id, body.expires_at) : settingsApi.createKey(ns, body),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keysKey(ns) }),
  });
}

export function useRevokeApiKey() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => settingsApi.revokeKey(ns, id),
    onSuccess: () => {
      toast.success("API key revoked. It stops working right away.");
      void qc.invalidateQueries({ queryKey: keysKey(ns) });
    },
  });
}

export function useSetRetention() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (days: number) => settingsApi.setRetention(ns, days),
    onSuccess: (_d, days) => {
      toast.success(`Retention for ${ns} set to ${days} day${days === 1 ? "" : "s"}`);
      void qc.invalidateQueries({ queryKey: namespaceKeys.list });
    },
  });
}

const limitsKey = (ns: string) => ["namespace-limits", ns] as const;

/** Limits and current use; refreshes every 15 seconds. */
export function useNamespaceLimits() {
  const ns = useNamespace();
  return useQuery({
    queryKey: limitsKey(ns),
    queryFn: () => settingsApi.limits(ns),
    enabled: !!ns && ns !== "*",
    refetchInterval: 15_000,
  });
}

export function useSetNamespaceLimits() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (limits: NamespaceLimits) => settingsApi.setLimits(ns, limits),
    onSuccess: (st) => {
      qc.setQueryData(limitsKey(ns), st);
      toast.success(`Limits for ${ns} saved. Every server applies them within a few seconds.`);
    },
  });
}

export function useRecountOpenRuns() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => settingsApi.recountOpenRuns(ns),
    onSuccess: (r) => {
      toast.success(r.before === r.after ? `Open runs recounted: ${r.after.toLocaleString()} (no change).` : `Open runs recounted: was ${r.before.toLocaleString()}, now ${r.after.toLocaleString()}.`);
      void qc.invalidateQueries({ queryKey: limitsKey(ns) });
    },
  });
}
