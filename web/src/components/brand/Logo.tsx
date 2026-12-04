import { cn } from "@/lib/utils";

/**
 * The Sutra mark: one saffron thread rising through three beads (saved steps)
 * on an indigo tile. Kept deliberately simple so it reads at 16px.
 *
 * - "tile": saffron on the indigo square. Used in the nav, sidebar, login and favicon.
 * - "mono": the thread and beads alone in `currentColor`.
 * - `small`: thicker strokes and bigger beads for 16-20px use.
 *
 * public/favicon.svg is a static copy of the small tile; keep the two in sync.
 */
export function LogoMark({ className, title = "Sutra", variant = "tile", small = false }: { className?: string; title?: string; variant?: "tile" | "mono"; small?: boolean }) {
  const color = variant === "mono" ? "currentColor" : "#F5B23C";
  const r = small ? 3.1 : 2.8;
  return (
    <svg viewBox="0 0 32 32" className={cn("h-8 w-8 shrink-0", className)} role="img" aria-label={title}>
      {variant === "tile" && (
        <>
          <rect width="32" height="32" rx="8" fill="#1B1846" />
          <rect x="0.5" y="0.5" width="31" height="31" rx="7.5" fill="none" stroke="#FFFFFF" strokeOpacity="0.12" />
        </>
      )}
      <path d="M5 24.8L27 7.2" stroke={color} strokeWidth={small ? 2.4 : 2} strokeLinecap="round" />
      <circle cx="9" cy="21.6" r={r} fill={color} />
      <circle cx="16" cy="16" r={r} fill={color} />
      <circle cx="23" cy="10.4" r={r} fill={color} />
    </svg>
  );
}

/** Mark + wordmark. `tone` picks text colours for light or ink backgrounds. */
export function Logo({
  className,
  withTagline = false,
  tone = "auto",
}: {
  className?: string;
  withTagline?: boolean;
  tone?: "auto" | "onDark";
}) {
  return (
    <span className={cn("inline-flex items-center gap-2.5", className)}>
      <LogoMark />
      <span className="leading-none">
        <span
          className={cn(
            "flex items-baseline gap-1.5 font-display text-[17px] font-semibold tracking-tight",
            tone === "onDark" ? "text-white" : "text-foreground",
          )}
        >
          Sutra
          <span lang="sa" className="font-deva text-[13px] font-semibold text-thread">
            सूत्र
          </span>
        </span>
        {withTagline && (
          <span className={cn("mt-1 block text-[11px]", tone === "onDark" ? "text-white/55" : "text-muted-foreground")}>
            Workflow engine
          </span>
        )}
      </span>
    </span>
  );
}
