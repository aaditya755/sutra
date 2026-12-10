import { api, nsPath, toQuery } from "../../services/api";
import type {
  EventsResponse,
  HistoryResponse,
  PendingActivitiesResponse,
  RunSummary,
  SearchRunsResponse,
  SearchOrder,
  ListArchivedResponse,
  ListRunsResponse,
  ListSignalsResponse,
  Run,
  SignalRequest,
  Step,
  SignalWithStartRequest,
  SignalWithStartResponse,
  StartWorkflowRequest,
  StartWorkflowResponse,
} from "../../types/sutra.types";

export interface WorkflowFilters {
  status?: string;
  type?: string;
  idPrefix?: string;
  /** "key=value" */
  tag?: string;
  order?: SearchOrder;
  limit?: number;
}

const wf = (ns: string, wid: string, rest = "") => nsPath(ns, `/workflows/${encodeURIComponent(wid)}${rest}`);

export function listQuery(f: WorkflowFilters): string {
  const params: Record<string, string | number | undefined> = {
    status: f.status,
    type: f.type?.trim(),
    id_prefix: f.idPrefix?.trim(),
    order: f.order,
    limit: f.limit,
  };
  const tag = f.tag?.trim();
  if (tag && tag.includes("=")) {
    const i = tag.indexOf("=");
    const key = tag.slice(0, i).trim();
    if (key) params[`tag.${key}`] = tag.slice(i + 1).trim();
  }
  return toQuery(params);
}

export interface EventsQuery {
  cursor?: string;
  /** 1..1000 */
  limit?: number;
  order?: "asc" | "desc";
  /** Event types; empty = all. */
  types?: string[];
  /** Only this step's events. */
  seq?: number;
}

export interface NamespacePendingQuery {
  state?: string;
  queue?: string;
  name?: string;
  min_attempt?: number;
  limit?: number;
}

export const workflowsApi = {
  /** GET /workflows with a full search query (see search.ts searchQuery). */
  search: (ns: string, query: string) => api.get<SearchRunsResponse>(nsPath(ns, `/workflows${query}`)),
  list: (ns: string, f: WorkflowFilters) => api.get<ListRunsResponse>(nsPath(ns, `/workflows${listQuery(f)}`)),
  start: (ns: string, body: StartWorkflowRequest) => api.post<StartWorkflowResponse>(nsPath(ns, "/workflows"), body),
  /** Signals the open run of `wid`, or starts one and signals it, in one transaction. */
  signalWithStart: (ns: string, wid: string, body: SignalWithStartRequest) => api.post<SignalWithStartResponse>(wf(ns, wid, "/signal-with-start"), body),
  get: (ns: string, wid: string, runId: string | undefined, view: string) => api.get<Run>(wf(ns, wid, toQuery({ run_id: runId, view }))),
  history: (ns: string, wid: string, runId?: string) => api.get<HistoryResponse>(wf(ns, wid, `/history${toQuery({ run_id: runId, view: "summary" })}`)),
  step: (ns: string, wid: string, runId: string, seq: number) =>
    api.get<Step>(wf(ns, wid, `/steps/${seq}${toQuery({ run_id: runId })}`)),
  runs: (ns: string, wid: string) => api.get<ListRunsResponse>(wf(ns, wid, "/runs")),
  children: (ns: string, wid: string, runId?: string) => api.get<ListRunsResponse>(wf(ns, wid, `/children${toQuery({ run_id: runId })}`)),
  signals: (ns: string, wid: string, runId?: string) => api.get<ListSignalsResponse>(wf(ns, wid, `/signals${toQuery({ run_id: runId })}`)),
  summary: (ns: string, wid: string, runId?: string) => api.get<RunSummary>(wf(ns, wid, `/summary${toQuery({ run_id: runId })}`)),
  pendingActivities: (ns: string, wid: string, runId?: string) =>
    api.get<PendingActivitiesResponse>(wf(ns, wid, `/pending-activities${toQuery({ run_id: runId })}`)),
  events: (ns: string, wid: string, runId: string | undefined, q: EventsQuery) =>
    api.get<EventsResponse>(
      wf(ns, wid, `/events${toQuery({ run_id: runId, cursor: q.cursor, limit: q.limit, order: q.order, seq: q.seq, type: q.types?.length ? q.types.join(",") : undefined })}`),
    ),
  namespacePending: (ns: string, q: NamespacePendingQuery) =>
    api.get<PendingActivitiesResponse>(nsPath(ns, `/pending-activities${toQuery({ ...q })}`)),
  archived: (ns: string, wid: string) => api.get<ListArchivedResponse>(wf(ns, wid, "/archived")),
  signal: (ns: string, wid: string, runId: string, body: SignalRequest) => api.post<unknown>(wf(ns, wid, `/runs/${encodeURIComponent(runId)}/signals`), body),
  cancel: (ns: string, wid: string, runId: string, reason: string) => api.post<unknown>(wf(ns, wid, `/runs/${encodeURIComponent(runId)}/cancel`), { reason }),
  terminate: (ns: string, wid: string, runId: string, reason: string) => api.post<unknown>(wf(ns, wid, `/runs/${encodeURIComponent(runId)}/terminate`), { reason }),
  retryTask: (ns: string, wid: string, runId: string) => api.post<unknown>(wf(ns, wid, `/runs/${encodeURIComponent(runId)}/retry-task`), {}),
};
