import { isZeroDuration } from "../../lib/format";
import type { OverlapPolicy, ScheduleSpec } from "../../types/sutra.types";

export const OVERLAP_OPTIONS: { value: OverlapPolicy; label: string; help: string }[] = [
  { value: "SKIP", label: "Skip", help: "If the last run is still open, skip this fire. (Default)" },
  { value: "BUFFER_ONE", label: "Buffer one", help: "Keep one fire waiting and start it when the last run closes." },
  { value: "ALLOW_ALL", label: "Allow all", help: "Start a new run every time, even if earlier runs are still open." },
  { value: "CANCEL_OTHER", label: "Cancel other", help: "Ask the open run to cancel, then start the new one." },
  { value: "TERMINATE_OTHER", label: "Terminate other", help: "Stop the open run right away, then start the new one." },
];

export function overlapLabel(value?: string): string {
  return OVERLAP_OPTIONS.find((o) => o.value === (value || "SKIP"))?.label ?? value ?? "Skip";
}

/** "Cron 0 9 * * MON-FRI" / "Every 15m", plus the timezone. */
export function describeSpec(spec: ScheduleSpec): { when: string; tz: string } {
  const when = spec.cron ? spec.cron : !isZeroDuration(spec.interval) ? `Every ${spec.interval}` : "—";
  return { when, tz: spec.timezone || "UTC" };
}
