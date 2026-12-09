import { api, nsPath } from "../../services/api";
import type { APIKey, CreateAPIKeyRequest, CreateAPIKeyResponse, Namespace, NamespaceLimits, NamespaceLimitsStatus, RecountOpenRunsResponse } from "../../types/sutra.types";

export const settingsApi = {
  setRetention: (ns: string, retentionDays: number) =>
    api.put<Namespace>(`/namespaces/${encodeURIComponent(ns)}`, { retention_days: retentionDays }),
  keys: (ns: string) => api.get<{ keys: APIKey[] }>(nsPath(ns, "/api-keys")),
  createKey: (ns: string, body: CreateAPIKeyRequest) => api.post<CreateAPIKeyResponse>(nsPath(ns, "/api-keys"), body),
  revokeKey: (ns: string, id: string) => api.delete<unknown>(nsPath(ns, `/api-keys/${encodeURIComponent(id)}`)),
  /** Limits and current use (any role that can read the namespace). */
  limits: (ns: string) => api.get<NamespaceLimitsStatus>(nsPath(ns, "/limits")),
  /** Global admin key only. */
  setLimits: (ns: string, limits: NamespaceLimits) => api.put<NamespaceLimitsStatus>(nsPath(ns, "/limits"), limits),
  recountOpenRuns: (ns: string) => api.post<RecountOpenRunsResponse>(nsPath(ns, "/limits/recount"), {}),
};
