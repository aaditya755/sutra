import { api, nsPath, toQuery } from "../../services/api";
import type { UsageResponse } from "../../types/sutra.types";

export const usageApi = {
  /** Daily usage between two UTC dates (YYYY-MM-DD, inclusive). Empty = this month so far. */
  get: (ns: string, from?: string, to?: string) => api.get<UsageResponse>(nsPath(ns, `/usage${toQuery({ from, to })}`)),
};
