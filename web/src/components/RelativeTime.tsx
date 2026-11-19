import { useNow } from "@/hooks/useNow";
import { formatDateTime, formatRelative, toMs } from "@/lib/format";
import { cn } from "@/lib/utils";

/** "3m ago" / "in 2h", with the full date and time on hover. */
export function RelativeTime({ value, className, empty = "—" }: { value?: string | null; className?: string; empty?: string }) {
  const now = useNow(10_000);
  const ms = toMs(value);
  if (ms === null) return <span className={cn("text-muted-foreground", className)}>{empty}</span>;
  return (
    <time dateTime={new Date(ms).toISOString()} title={formatDateTime(ms)} className={cn("tabular-nums", className)}>
      {formatRelative(ms, now)}
    </time>
  );
}
