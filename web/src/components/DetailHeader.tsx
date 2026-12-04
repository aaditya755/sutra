import type { ReactNode } from "react";

/**
 * Shared header for resource detail pages: a monospace PID line, the title with
 * inline status badges, an optional description, and a right-aligned actions cluster.
 */
export function DetailHeader({
  pid,
  title,
  badges,
  description,
  actions,
}: {
  pid: string;
  title: ReactNode;
  badges?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-4 @3xl:flex-row @3xl:items-end @3xl:justify-between">
      <div className="min-w-0 flex-1">
        <p className="truncate font-mono text-[11px] text-muted-foreground">{pid}</p>
        <div className="mt-1.5 flex flex-wrap items-center gap-2">
          <h1 className="min-w-0 font-display text-2xl font-semibold tracking-[-0.03em] text-foreground sm:text-[1.75rem]">
            {title}
          </h1>
          {badges}
        </div>
        {description && <p className="mt-1.5 max-w-3xl text-sm leading-6 text-muted-foreground">{description}</p>}
      </div>
      {actions && (
        <div className="flex w-full shrink-0 flex-wrap items-center gap-2 rounded-xl border bg-card p-1.5 shadow-card @3xl:w-auto @3xl:justify-end">
          {actions}
        </div>
      )}
    </div>
  );
}
