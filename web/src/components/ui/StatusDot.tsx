import { cn } from "@/lib/utils";

export type StatusTone = "good" | "warning" | "critical" | "neutral" | "info";

const DOT: Record<StatusTone, string> = {
  good: "bg-success",
  warning: "bg-warning",
  critical: "bg-destructive",
  neutral: "bg-muted-foreground/50",
  info: "bg-info",
};

/**
 * A status as a small dot plus its label - never the colour alone, so it
 * reads the same to everyone. `pulse` marks live work in progress.
 */
export function StatusDot({
  tone,
  label,
  pulse,
  className,
  title,
}: {
  tone: StatusTone;
  label?: string;
  pulse?: boolean;
  className?: string;
  title?: string;
}) {
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-xs", className)} title={title}>
      <span className="relative flex h-2 w-2 shrink-0" aria-hidden>
        {pulse ? <span className={cn("absolute inline-flex h-full w-full animate-ping rounded-full opacity-60 motion-reduce:animate-none", DOT[tone])} /> : null}
        <span className={cn("relative inline-flex h-2 w-2 rounded-full", DOT[tone])} />
      </span>
      {label ? <span className="truncate">{label}</span> : null}
    </span>
  );
}
