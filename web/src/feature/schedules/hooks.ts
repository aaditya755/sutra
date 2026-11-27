import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { REFRESH_MS } from "../../constants/api";
import { useNamespace } from "../namespace/namespaceStore";
import { schedulesApi } from "./api";
import type { BackfillRequest, ScheduleInput } from "../../types/sutra.types";

export const scheduleKeys = {
  all: (ns: string) => ["schedules", ns] as const,
  list: (ns: string) => ["schedules", ns, "list"] as const,
  one: (ns: string, id: string) => ["schedules", ns, "one", id] as const,
};

export function useSchedules() {
  const ns = useNamespace();
  return useQuery({
    queryKey: scheduleKeys.list(ns),
    queryFn: () => schedulesApi.list(ns),
    select: (d) => [...(d.schedules ?? [])].sort((a, b) => a.id.localeCompare(b.id)),
    enabled: !!ns,
    refetchInterval: REFRESH_MS.list,
  });
}

export function useSchedule(id: string, refresh = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: scheduleKeys.one(ns, id),
    queryFn: () => schedulesApi.get(ns, id),
    enabled: !!ns && !!id,
    refetchInterval: refresh ? REFRESH_MS.list : false,
  });
}

export function useSaveSchedule(existingId?: string) {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ScheduleInput) => (existingId ? schedulesApi.update(ns, existingId, body) : schedulesApi.create(ns, body)),
    onSuccess: (s) => {
      toast.success(existingId ? `Schedule ${s.id} saved` : `Schedule ${s.id} created`);
      void qc.invalidateQueries({ queryKey: scheduleKeys.all(ns) });
      void qc.invalidateQueries({ queryKey: ["stats", ns] });
    },
  });
}

export function useScheduleActions(id: string) {
  const ns = useNamespace();
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: scheduleKeys.all(ns) });
    void qc.invalidateQueries({ queryKey: ["stats", ns] });
  };
  return {
    pause: useMutation({
      mutationFn: (v: { paused: boolean; note?: string }) => schedulesApi.pause(ns, id, v),
      onSuccess: (_d, v) => {
        toast.success(v.paused ? "Schedule paused" : "Schedule resumed");
        refresh();
      },
    }),
    trigger: useMutation({
      mutationFn: () => schedulesApi.trigger(ns, id),
      onSuccess: (res) => {
        toast.success(`Started ${res.workflow_id}`);
        refresh();
        void qc.invalidateQueries({ queryKey: ["workflows", ns] });
      },
    }),
    remove: useMutation({
      mutationFn: () => schedulesApi.remove(ns, id),
      onSuccess: () => {
        toast.success(`Schedule ${id} deleted`);
        qc.removeQueries({ queryKey: scheduleKeys.one(ns, id) });
        refresh();
      },
    }),
  };
}

/** The schedule's backfills, newest first; polls every 3s while one is RUNNING. */
export function useBackfills(id: string) {
  const ns = useNamespace();
  return useQuery({
    queryKey: [...scheduleKeys.one(ns, id), "backfills"],
    queryFn: () => schedulesApi.backfills(ns, id),
    select: (d) => [...(d.backfills ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at)),
    enabled: !!ns && !!id,
    refetchInterval: (q) => ((q.state.data?.backfills ?? []).some((b) => b.status === "RUNNING") ? 3_000 : REFRESH_MS.list),
  });
}

export function useBackfillActions(id: string) {
  const ns = useNamespace();
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: scheduleKeys.one(ns, id) });
    void qc.invalidateQueries({ queryKey: ["workflows", ns] });
  };
  return {
    preview: useMutation({ mutationFn: (body: BackfillRequest) => schedulesApi.previewBackfill(ns, id, body) }),
    create: useMutation({
      mutationFn: (body: BackfillRequest) => schedulesApi.createBackfill(ns, id, body),
      onSuccess: (b) => {
        toast.success(`Backfill started: ${b.total} fire times, ${b.max_concurrent} at a time`);
        refresh();
      },
    }),
    cancel: useMutation({
      mutationFn: (bid: string) => schedulesApi.cancelBackfill(ns, id, bid),
      onSuccess: () => {
        toast.success("Backfill canceled. No more runs start; runs already started keep going.");
        refresh();
      },
    }),
  };
}
