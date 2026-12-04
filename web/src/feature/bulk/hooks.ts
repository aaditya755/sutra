import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { REFRESH_MS } from "../../constants/api";
import { useNamespace } from "../namespace/namespaceStore";
import { bulkApi } from "./api";
import type { BulkPreviewRequest, CreateBulkOperationRequest } from "../../types/sutra.types";

const live = (s?: string) => s === "RUNNING" || s === "PENDING";

export function useBulkOperations(cursor?: string, limit = 50) {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["bulk", ns, "list", cursor ?? "", limit],
    queryFn: () => bulkApi.list(ns, cursor, limit),
    enabled: !!ns,
    placeholderData: (prev) => prev,
    refetchInterval: (q) => ((q.state.data?.operations ?? []).some((o) => live(o.status)) ? 2_000 : REFRESH_MS.list),
  });
}

/** One operation; polls every 2s while it is PENDING or RUNNING. */
export function useBulkOperation(id: string) {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["bulk", ns, "one", id],
    queryFn: () => bulkApi.get(ns, id),
    enabled: !!ns && !!id,
    refetchInterval: (q) => (live(q.state.data?.status) ? 2_000 : false),
  });
}

export function useBulkItems(id: string, q: { status?: string; cursor?: string; limit: number }, running: boolean) {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["bulk", ns, "one", id, "items", q],
    queryFn: () => bulkApi.items(ns, id, q),
    enabled: !!ns && !!id,
    placeholderData: (prev) => prev,
    refetchInterval: running ? 2_000 : false,
  });
}

export function useBulkActions() {
  const ns = useNamespace();
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ["bulk", ns] });
    void qc.invalidateQueries({ queryKey: ["workflows", ns] });
  };
  return {
    preview: useMutation({ mutationFn: (body: BulkPreviewRequest) => bulkApi.preview(ns, body) }),
    create: useMutation({
      mutationFn: (body: CreateBulkOperationRequest) => bulkApi.create(ns, body),
      onSuccess: (res) => {
        toast.success(res.created ? `Bulk ${res.operation.action} started for ${res.operation.total} runs` : "This bulk operation was already started");
        refresh();
      },
    }),
    cancel: useMutation({
      mutationFn: (id: string) => bulkApi.cancel(ns, id),
      onSuccess: () => {
        toast.success("Bulk operation canceled. Runs already handled stay as they are.");
        refresh();
      },
    }),
  };
}
