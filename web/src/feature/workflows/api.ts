import { api, nsPath, toQuery } from "../../services/api";
import type {
  HistoryResponse,
  ListArchivedResponse,
  ListRunsResponse,
  ListSignalsResponse,
  Run,
  SignalRequest,
  StartWorkflowRequest,
  StartWorkflowResponse,
} from "../../types/sutra.types";

export interface WorkflowFilters {
  status?: string;
  type?: string;
  idPrefix?: string;
  /** "key=value" */
  tag?: string;
  limit?: number;
}

const wf = (ns: string, wid: string, rest = "") => nsPath(ns, `/workflows/${encodeURIComponent(wid)}${rest}`);

export function listQuery(f: WorkflowFilters): string {
  const params: Record<string, string | number | undefined> = {
    status: f.status,
    type: f.type?.trim(),
    id_prefix: f.idPrefix?.trim(),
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

export const workflowsApi = {
  list: (ns: string, f: WorkflowFilters) => api.get<ListRunsResponse>(nsPath(ns, `/workflows${listQuery(f)}`)),
  start: (ns: string, body: StartWorkflowRequest) => api.post<StartWorkflowResponse>(nsPath(ns, "/workflows"), body),
  get: (ns: string, wid: string, runId?: string) => api.get<Run>(wf(ns, wid, toQuery({ run_id: runId }))),
  history: (ns: string, wid: string, runId?: string) => api.get<HistoryResponse>(wf(ns, wid, `/history${toQuery({ run_id: runId })}`)),
  runs: (ns: string, wid: string) => api.get<ListRunsResponse>(wf(ns, wid, "/runs")),
  children: (ns: string, wid: string, runId?: string) => api.get<ListRunsResponse>(wf(ns, wid, `/children${toQuery({ run_id: runId })}`)),
  signals: (ns: string, wid: string, runId?: string) => api.get<ListSignalsResponse>(wf(ns, wid, `/signals${toQuery({ run_id: runId })}`)),
  archived: (ns: string, wid: string) => api.get<ListArchivedResponse>(wf(ns, wid, "/archived")),
  signal: (ns: string, wid: string, body: SignalRequest) => api.post<unknown>(wf(ns, wid, "/signals"), body),
  cancel: (ns: string, wid: string, reason: string) => api.post<unknown>(wf(ns, wid, "/cancel"), { reason }),
  terminate: (ns: string, wid: string, reason: string) => api.post<unknown>(wf(ns, wid, "/terminate"), { reason }),
  retryTask: (ns: string, wid: string) => api.post<unknown>(wf(ns, wid, "/retry-task"), {}),
};
