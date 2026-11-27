import { api, nsPath } from "../../services/api";
import type {
  Backfill,
  BackfillPreview,
  BackfillRequest,
  ListBackfillsResponse,
  PauseScheduleRequest,
  Schedule,
  ScheduleDetail,
  ScheduleInput,
  TriggerScheduleResponse,
} from "../../types/sutra.types";

const one = (ns: string, id: string, rest = "") => nsPath(ns, `/schedules/${encodeURIComponent(id)}${rest}`);

export const schedulesApi = {
  list: (ns: string) => api.get<{ schedules: Schedule[] }>(nsPath(ns, "/schedules")),
  get: (ns: string, id: string) => api.get<ScheduleDetail>(one(ns, id)),
  create: (ns: string, body: ScheduleInput) => api.post<Schedule>(nsPath(ns, "/schedules"), body),
  update: (ns: string, id: string, body: ScheduleInput) => api.put<Schedule>(one(ns, id), body),
  remove: (ns: string, id: string) => api.delete<unknown>(one(ns, id)),
  pause: (ns: string, id: string, body: PauseScheduleRequest) => api.post<unknown>(one(ns, id, "/pause"), body),
  trigger: (ns: string, id: string) => api.post<TriggerScheduleResponse>(one(ns, id, "/trigger"), {}),
  /** Lists the fire times a backfill would cover; writes nothing. */
  previewBackfill: (ns: string, id: string, body: BackfillRequest) => api.post<BackfillPreview>(one(ns, id, "/backfill-preview"), body),
  createBackfill: (ns: string, id: string, body: BackfillRequest) => api.post<Backfill>(one(ns, id, "/backfills"), body),
  backfills: (ns: string, id: string) => api.get<ListBackfillsResponse>(one(ns, id, "/backfills")),
  cancelBackfill: (ns: string, id: string, bid: string) => api.post<Backfill>(one(ns, id, `/backfills/${encodeURIComponent(bid)}/cancel`), {}),
};
