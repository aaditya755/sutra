import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { REFRESH_MS } from "../../constants/api";
import { api, nsPath } from "../../services/api";
import { useNamespace } from "../namespace/namespaceStore";
import type { Stats } from "../../types/sutra.types";

export function useStats() {
  const ns = useNamespace();
  return useQuery({
    queryKey: ["stats", ns],
    queryFn: () => api.get<Stats>(nsPath(ns, "/stats")),
    enabled: !!ns,
    staleTime: REFRESH_MS.overviewStats,
    refetchInterval: REFRESH_MS.overviewStats,
  });
}

export interface StatsSample {
  at: number;
  running: number;
  queued: number;
  blocked: number;
  failed24h: number;
  completed24h: number;
  schedules: number;
}

// Samples taken while the console is open (one per refresh), per namespace.
// The API has no history endpoint, so the sparklines show "since you opened this page".
const MAX_SAMPLES = 40;
const history = new Map<string, StatsSample[]>();

export function sampleOf(s: Stats, at: number): StatsSample {
  return {
    at,
    running: s.open.RUNNING ?? 0,
    queued: s.open.QUEUED ?? 0,
    blocked: s.blocked,
    failed24h: s.closed_24h.FAILED ?? 0,
    completed24h: s.closed_24h.COMPLETED ?? 0,
    schedules: s.schedules,
  };
}

/** Recent samples of the stats for small trend lines. */
export function useStatsHistory(ns: string, stats: Stats | undefined, at: number): StatsSample[] {
  const [samples, setSamples] = useState<StatsSample[]>(() => history.get(ns) ?? []);
  useEffect(() => {
    const list = history.get(ns) ?? [];
    if (stats && at && list[list.length - 1]?.at !== at) {
      list.push(sampleOf(stats, at));
      if (list.length > MAX_SAMPLES) list.shift();
      history.set(ns, list);
    }
    setSamples([...list]);
  }, [ns, stats, at]);
  return samples;
}
