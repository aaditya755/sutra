import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { useNamespace, namespaceKeys } from "../namespace/namespaceStore";
import { settingsApi } from "./api";
import type { CreateAPIKeyRequest } from "../../types/sutra.types";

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
    mutationFn: (body: CreateAPIKeyRequest) => settingsApi.createKey(ns, body),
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
