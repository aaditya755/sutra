import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { REFRESH_MS } from "../../constants/api";
import { useNamespace } from "../namespace/namespaceStore";
import { queuesApi } from "./api";
import type { QueuePatch } from "../../types/sutra.types";

export const queueKeys = {
  queues: (ns: string) => ["queues", ns] as const,
  groups: (ns: string) => ["groups", ns] as const,
};

export function useWorkers() {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["workers", ns],
    queryFn: () => queuesApi.workers(ns),
    select: d => d.workers ?? [],
    enabled: !!ns,
    refetchInterval: REFRESH_MS.overview,
  });
}

export function useQueues() {
  const ns = useNamespace();
  return useQuery({
    queryKey: queueKeys.queues(ns),
    queryFn: () => queuesApi.list(ns),
    select: (d) => [...(d.queues ?? [])].sort((a, b) => a.name.localeCompare(b.name)),
    enabled: !!ns,
    refetchInterval: REFRESH_MS.overview,
  });
}

export function useGroups() {
  const ns = useNamespace();
  return useQuery({
    queryKey: queueKeys.groups(ns),
    queryFn: () => queuesApi.groups(ns),
    select: (d) => [...(d.groups ?? [])].sort((a, b) => a.key.localeCompare(b.key)),
    enabled: !!ns,
    refetchInterval: REFRESH_MS.overview,
  });
}

export function usePatchQueue() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ queue, patch }: { queue: string; patch: QueuePatch }) => queuesApi.patch(ns, queue, patch),
    onSuccess: (_d, { queue, patch }) => {
      toast.success(
        patch.paused === true ? `Queue ${queue} paused` : patch.paused === false ? `Queue ${queue} resumed` : `Limits for ${queue} saved`,
      );
      void qc.invalidateQueries({ queryKey: queueKeys.queues(ns) });
      void qc.invalidateQueries({ queryKey: ["stats", ns] });
    },
  });
}

export function usePutGroup() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ key, maxRunning }: { key: string; maxRunning: number }) => queuesApi.putGroup(ns, key, maxRunning),
    onSuccess: (_d, { key }) => {
      toast.success(`Limit for ${key} saved`);
      void qc.invalidateQueries({ queryKey: queueKeys.groups(ns) });
      void qc.invalidateQueries({ queryKey: ["stats", ns] });
    },
  });
}
