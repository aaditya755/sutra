import { useQuery } from "@tanstack/react-query";
import { useNamespace } from "../namespace/namespaceStore";
import { usageApi } from "./api";

/** Namespace usage for a date range; refreshes every minute. */
export function useUsage(from?: string, to?: string) {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["usage", ns, from ?? "", to ?? ""],
    queryFn: () => usageApi.get(ns, from, to),
    enabled: !!ns,
    placeholderData: (prev) => prev,
    refetchInterval: 60_000,
  });
}
