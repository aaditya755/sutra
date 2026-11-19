import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { cn } from "@/lib/utils";

export type StatTone = "primary" | "success" | "warning" | "destructive" | "neutral" | "info" | "thread";

const TONE: Record<StatTone, { icon: string; line: string; stroke: string }> = {
  primary: { icon: "bg-primary/10 text-primary", line: "bg-primary", stroke: "var(--primary)" },
  info: { icon: "bg-info/12 text-info", line: "bg-info", stroke: "var(--info)" },
  success: { icon: "bg-success/12 text-success", line: "bg-success", stroke: "var(--success)" },
  warning: { icon: "bg-warning/15 text-warning", line: "bg-warning", stroke: "var(--warning)" },
  destructive: { icon: "bg-destructive/12 text-destructive", line: "bg-destructive", stroke: "var(--destructive)" },
  neutral: { icon: "bg-muted text-muted-foreground", line: "bg-muted-foreground/40", stroke: "var(--muted-foreground)" },
  thread: { icon: "bg-thread/15 text-thread-strong dark:text-thread", line: "bg-thread", stroke: "var(--thread)" },
};

/** A tiny line of recent values (samples taken while this page is open). */
export function Sparkline({ values, stroke, className }: { values: number[]; stroke: string; className?: string }) {
  if (values.length < 2) return null;
  const w = 100;
  const h = 28;
  const max = Math.max(...values, 1);
  const min = Math.min(...values, 0);
  const span = max - min || 1;
  const pts = values.map((v, i) => [(i / (values.length - 1)) * w, h - 2 - ((v - min) / span) * (h - 4)] as const);
  const d = pts.map(([x, y], i) => `${i ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
  return (
    <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" className={cn("h-7 w-full", className)} aria-hidden>
      <path d={`${d} L${w},${h} L0,${h} Z`} fill={stroke} opacity={0.1} />
      <path d={d} fill="none" stroke={stroke} strokeWidth={1.6} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  );
}

/** A KPI tile: label, big value, tinted icon, optional hint and sparkline. Optionally a link. */
export function StatCard({
  label,
  value,
  icon: Icon,
  tone = "neutral",
  to,
  hint,
  spark,
  emphasis,
}: {
  label: string;
  value: ReactNode;
  icon: LucideIcon;
  tone?: StatTone;
  to?: string;
  hint?: ReactNode;
  /** Recent values for a small trend line. */
  spark?: number[];
  /** Draw attention (e.g. blocked runs > 0). */
  emphasis?: boolean;
}) {
  const t = TONE[tone];
  const body = (
    <>
      <span className={cn("absolute inset-x-0 top-0 h-[3px] opacity-80", t.line)} aria-hidden />
      <div className="flex items-start justify-between gap-2">
        <p className="text-[13px] font-medium text-muted-foreground">{label}</p>
        <span className={cn("flex h-8 w-8 shrink-0 items-center justify-center rounded-lg", t.icon)}>
          <Icon className="h-4 w-4" />
        </span>
      </div>
      <p className="mt-1 font-display text-[2rem] font-semibold leading-none tracking-tight tabular-nums">{value}</p>
      <div className="mt-2 min-h-7">
        {spark && spark.length > 1 ? (
          <Sparkline values={spark} stroke={t.stroke} />
        ) : hint ? (
          <p className="text-xs leading-5 text-muted-foreground">{hint}</p>
        ) : null}
      </div>
    </>
  );
  const base = cn(
    "relative block overflow-hidden rounded-xl border bg-card p-4 shadow-card transition-all",
    emphasis && "border-warning/50 ring-1 ring-warning/30",
  );
  return to ? (
    <Link to={to} className={cn(base, "hover:-translate-y-0.5 hover:border-primary/30 hover:shadow-lift focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring")}>
      {body}
    </Link>
  ) : (
    <div className={base}>{body}</div>
  );
}
