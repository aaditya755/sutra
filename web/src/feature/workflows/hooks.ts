import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { REFRESH_MS } from "../../constants/api";
import { useNamespace } from "../namespace/namespaceStore";
import { workflowsApi, type EventsQuery, type NamespacePendingQuery, type WorkflowFilters } from "./api";
import { isOpen } from "./status";
import { searchQuery } from "./search";
import type { RunFilter, SearchOrder } from "../../types/sutra.types";
import type { SignalRequest, SignalWithStartRequest, StartWorkflowRequest } from "../../types/sutra.types";

export const workflowKeys = {
  all: (ns: string) => ["workflows", ns] as const,
  list: (ns: string, f: WorkflowFilters) => ["workflows", ns, "list", f] as const,
  one: (ns: string, wid: string) => ["workflows", ns, "one", wid] as const,
  run: (ns: string, wid: string, runId?: string) => ["workflows", ns, "one", wid, "run", runId ?? ""] as const,
  history: (ns: string, wid: string, runId?: string) => ["workflows", ns, "one", wid, "history", runId ?? ""] as const,
  runs: (ns: string, wid: string) => ["workflows", ns, "one", wid, "runs"] as const,
  children: (ns: string, wid: string, runId?: string) => ["workflows", ns, "one", wid, "children", runId ?? ""] as const,
  signals: (ns: string, wid: string, runId?: string) => ["workflows", ns, "one", wid, "signals", runId ?? ""] as const,
  archived: (ns: string, wid: string) => ["workflows", ns, "one", wid, "archived"] as const,
  summary: (ns: string, wid: string, runId?: string) => ["workflows", ns, "one", wid, "summary", runId ?? ""] as const,
  pending: (ns: string, wid: string, runId?: string) => ["workflows", ns, "one", wid, "pending", runId ?? ""] as const,
  events: (ns: string, wid: string, runId: string | undefined, q: EventsQuery) => ["workflows", ns, "one", wid, "events", runId ?? "", q] as const,
};

export function useWorkflows(filters: WorkflowFilters) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.list(ns, filters),
    queryFn: () => workflowsApi.list(ns, filters),
    select: (d) => d.runs ?? [],
    enabled: !!ns,
    staleTime: REFRESH_MS.overviewActivity,
    refetchInterval: REFRESH_MS.overviewActivity,
  });
}

/** The run itself, refreshed every few seconds while it is still open. */
export function useRun(wid: string, runId: string | undefined, view: string) {
  const ns = useNamespace();
  return useQuery({
    queryKey: [...workflowKeys.run(ns, wid, runId), view],
    queryFn: () => workflowsApi.get(ns, wid, runId, view),
    enabled: !!ns && !!wid,
    refetchInterval: (q) => (q.state.data && isOpen(q.state.data.status) ? REFRESH_MS.openRun : false),
  });
}

export function useHistory(wid: string, runId: string | undefined, enabled: boolean) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.history(ns, wid, runId),
    queryFn: () => workflowsApi.history(ns, wid, runId),
    enabled: enabled && !!ns && !!runId,
    refetchInterval: (q) => isOpen(q.state.data?.run.status) ? REFRESH_MS.openRun : false,
  });
}

export function useStep(wid: string, runId: string, seq: number, live: boolean) {
  const ns = useNamespace();
  return useQuery({
    queryKey: [...workflowKeys.one(ns, wid), "step", runId, seq],
    queryFn: () => workflowsApi.step(ns, wid, runId, seq),
    enabled: !!ns,
    refetchInterval: q => live && !q.state.data?.closed_at ? REFRESH_MS.openRun : false,
  });
}

export function useRunsOfWorkflow(wid: string, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.runs(ns, wid),
    queryFn: () => workflowsApi.runs(ns, wid),
    select: (d) => d.runs ?? [],
    enabled: enabled && !!ns && !!wid,
  });
}

export function useChildren(wid: string, runId: string | undefined, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.children(ns, wid, runId),
    queryFn: () => workflowsApi.children(ns, wid, runId),
    select: (d) => d.runs ?? [],
    enabled: enabled && !!ns && !!wid,
  });
}

export function useSignals(wid: string, runId: string | undefined, live: boolean, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.signals(ns, wid, runId),
    queryFn: () => workflowsApi.signals(ns, wid, runId),
    select: (d) => d.signals ?? [],
    enabled: enabled && !!ns && !!wid,
    refetchInterval: live ? REFRESH_MS.openRun : false,
  });
}

export function useArchivedRuns(wid: string, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.archived(ns, wid),
    queryFn: () => workflowsApi.archived(ns, wid),
    select: (d) => d.runs ?? [],
    enabled: enabled && !!ns && !!wid,
  });
}

export function useStartWorkflow() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: StartWorkflowRequest) => workflowsApi.start(ns, body),
    onSuccess: (res, body) => {
      toast.success(res.started ? `Started workflow ${body.workflow_id}` : `Workflow ${body.workflow_id} was already started by this request`);
      void qc.invalidateQueries({ queryKey: workflowKeys.all(ns) });
    },
  });
}

/** Signal-With-Start: the toast says whether a run was started or the open run was signaled. */
export function useSignalWithStart() {
  const ns = useNamespace();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { workflowId: string; body: SignalWithStartRequest }) => workflowsApi.signalWithStart(ns, v.workflowId, v.body),
    onSuccess: (res, v) => {
      toast.success(
        res.started
          ? `Started a new run of ${v.workflowId} and delivered signal "${v.body.signal_name}"`
          : `${v.workflowId} was already running - signal "${v.body.signal_name}" was sent to the open run`,
      );
      void qc.invalidateQueries({ queryKey: workflowKeys.all(ns) });
    },
  });
}

/** Signal, cancel, terminate and retry: each refreshes this workflow afterwards. */
export function useWorkflowActions(wid: string, runId: string) {
  const ns = useNamespace();
  const qc = useQueryClient();
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: workflowKeys.one(ns, wid) });
    void qc.invalidateQueries({ queryKey: ["workflows", ns, "list"] });
    void qc.invalidateQueries({ queryKey: ["stats", ns] });
  };
  return {
    signal: useMutation({
      mutationFn: (body: SignalRequest) => workflowsApi.signal(ns, wid, runId, body),
      onSuccess: (_d, body) => {
        toast.success(`Signal "${body.name}" sent`);
        refresh();
      },
    }),
    cancel: useMutation({
      mutationFn: (reason: string) => workflowsApi.cancel(ns, wid, runId, reason),
      onSuccess: () => {
        toast.success("Cancel requested. The workflow will close as soon as its code handles it.");
        refresh();
      },
    }),
    terminate: useMutation({
      mutationFn: (reason: string) => workflowsApi.terminate(ns, wid, runId, reason),
      onSuccess: () => {
        toast.success("Workflow terminated");
        refresh();
      },
    }),
    retryTask: useMutation({
      mutationFn: () => workflowsApi.retryTask(ns, wid, runId),
      onSuccess: () => {
        toast.success("Retry requested. A worker will run the workflow task again.");
        refresh();
      },
    }),
  };
}

/** The run header: size, actions, and what an open run waits on. Refreshes while open. */
export function useRunSummary(wid: string, runId: string | undefined, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.summary(ns, wid, runId),
    queryFn: () => workflowsApi.summary(ns, wid, runId),
    enabled: enabled && !!ns && !!wid && !!runId,
    refetchInterval: (q) => (isOpen(q.state.data?.run.status) ? REFRESH_MS.openRun : false),
  });
}

/** Activities of this run that have not finished yet. */
export function usePendingActivities(wid: string, runId: string | undefined, live: boolean, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.pending(ns, wid, runId),
    queryFn: () => workflowsApi.pendingActivities(ns, wid, runId),
    select: (d) => d.pending_activities ?? [],
    enabled: enabled && !!ns && !!wid && !!runId,
    refetchInterval: live ? REFRESH_MS.openRun : false,
  });
}

/** One page of the run's event history (server cursor paging). */
export function useEvents(wid: string, runId: string | undefined, q: EventsQuery, live: boolean, enabled = true) {
  const ns = useNamespace();
  return useQuery({
    queryKey: workflowKeys.events(ns, wid, runId, q),
    queryFn: () => workflowsApi.events(ns, wid, runId, q),
    enabled: enabled && !!ns && !!wid && !!runId,
    placeholderData: (prev) => prev,
    refetchInterval: live ? REFRESH_MS.openRun : false,
  });
}

/** Pending activities across the namespace, e.g. everything waiting to retry. */
export function useNamespacePendingActivities(q: NamespacePendingQuery) {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["pending-activities", ns, q],
    queryFn: () => workflowsApi.namespacePending(ns, q),
    select: (d) => d.pending_activities ?? [],
    enabled: !!ns,
    staleTime: REFRESH_MS.overviewActivity,
    refetchInterval: REFRESH_MS.overviewActivity,
  });
}

/** One page of a workflow search. The filter must already have presets resolved. */
export function useSearchRuns(filter: RunFilter, opts: { order: SearchOrder; limit: number; cursor?: string; count?: boolean }) {
  const ns = useNamespace();
  const q = searchQuery(filter, opts);
  return useQuery({
    queryKey: ["workflows", ns, "search", q],
    queryFn: () => workflowsApi.search(ns, q),
    enabled: !!ns,
    placeholderData: (prev) => prev,
    refetchInterval: REFRESH_MS.list,
    meta: { silentError: true },
  });
}
