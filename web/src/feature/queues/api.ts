import { api, nsPath } from "../../services/api";
import type { ConcurrencyGroup, QueueInfo, QueuePatch, WorkerLoad } from "../../types/sutra.types";

export const queuesApi = {
  workers: (ns: string) => api.get<{ workers: WorkerLoad[] }>(nsPath(ns, "/workers")),
  list: (ns: string) => api.get<{ queues: QueueInfo[] }>(nsPath(ns, "/queues")),
  patch: (ns: string, queue: string, body: QueuePatch) => api.patch<unknown>(nsPath(ns, `/queues/${encodeURIComponent(queue)}`), body),
  groups: (ns: string) => api.get<{ groups: ConcurrencyGroup[] }>(nsPath(ns, "/concurrency-groups")),
  putGroup: (ns: string, key: string, maxRunning: number) =>
    api.put<unknown>(nsPath(ns, `/concurrency-groups/${encodeURIComponent(key)}`), { max_running: maxRunning }),
};
