import { api, nsPath } from "../../services/api";
import type { APIKey, CreateAPIKeyRequest, CreateAPIKeyResponse, Namespace } from "../../types/sutra.types";

export const settingsApi = {
  setRetention: (ns: string, retentionDays: number) =>
    api.put<Namespace>(`/namespaces/${encodeURIComponent(ns)}`, { retention_days: retentionDays }),
  keys: (ns: string) => api.get<{ keys: APIKey[] }>(nsPath(ns, "/api-keys")),
  createKey: (ns: string, body: CreateAPIKeyRequest) => api.post<CreateAPIKeyResponse>(nsPath(ns, "/api-keys"), body),
  revokeKey: (ns: string, id: string) => api.delete<unknown>(nsPath(ns, `/api-keys/${encodeURIComponent(id)}`)),
};
