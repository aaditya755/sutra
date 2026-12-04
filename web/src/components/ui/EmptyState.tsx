import type { ReactNode } from "react";

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: ReactNode;
  title: string;
  description?: string;
  action?: ReactNode;
}) {
  return (
    <div className="relative flex min-h-48 flex-col items-center justify-center overflow-hidden rounded-xl border border-dashed bg-card/60 px-5 py-10 text-center sm:px-6 sm:py-12">
      {icon && (
        <div className="relative mb-3 flex size-11 items-center justify-center rounded-full bg-thread/12 text-thread-strong ring-1 ring-thread/25 dark:text-thread [&_svg]:size-5">
          {icon}
        </div>
      )}
      <p className="font-display text-[15px] font-semibold text-foreground">{title}</p>
      {description && <p className="mt-1.5 max-w-md text-sm leading-6 text-muted-foreground">{description}</p>}
      {action && <div className="mt-4 flex flex-wrap justify-center gap-2">{action}</div>}
    </div>
  );
}
