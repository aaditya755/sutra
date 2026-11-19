import { api, nsPath } from "../../services/api";
import type { PauseScheduleRequest, Schedule, ScheduleDetail, ScheduleInput, TriggerScheduleResponse } from "../../types/sutra.types";

const one = (ns: string, id: string, rest = "") => nsPath(ns, `/schedules/${encodeURIComponent(id)}${rest}`);

export const schedulesApi = {
  list: (ns: string) => api.get<{ schedules: Schedule[] }>(nsPath(ns, "/schedules")),
  get: (ns: string, id: string) => api.get<ScheduleDetail>(one(ns, id)),
  create: (ns: string, body: ScheduleInput) => api.post<Schedule>(nsPath(ns, "/schedules"), body),
  update: (ns: string, id: string, body: ScheduleInput) => api.put<Schedule>(one(ns, id), body),
  remove: (ns: string, id: string) => api.delete<unknown>(one(ns, id)),
  pause: (ns: string, id: string, body: PauseScheduleRequest) => api.post<unknown>(one(ns, id, "/pause"), body),
  trigger: (ns: string, id: string) => api.post<TriggerScheduleResponse>(one(ns, id, "/trigger"), {}),
};
