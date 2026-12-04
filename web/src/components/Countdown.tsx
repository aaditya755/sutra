import { useNow } from "@/hooks/useNow";
import { formatCountdown, formatDateTime, toMs } from "@/lib/format";
import { cn } from "@/lib/utils";

/**
 * A live "in 4m 12s" countdown to a moment, ticking every second, with the
 * full date and time on hover. Once the moment has passed it says `due`.
 */
export function Countdown({
  to,
  className,
  prefix = "in ",
  due = "due now",
}: {
  to?: string | null;
  className?: string;
  prefix?: string;
  due?: string;
}) {
  const now = useNow(1_000);
  const ms = toMs(to);
  if (ms === null) return <span className={cn("text-muted-foreground", className)}>—</span>;
  const left = ms - now;
  return (
    <time dateTime={new Date(ms).toISOString()} title={formatDateTime(ms)} className={cn("tabular-nums", className)}>
      {left >= 1000 ? `${prefix}${formatCountdown(left)}` : due}
    </time>
  );
}
