import type { ReactNode } from "react";

/**
 * Page title block: a gold-thread eyebrow, a display-font title, an optional
 * description and a right-aligned actions slot.
 */
export function PageHeader({
  title,
  description,
  actions,
  eyebrow,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  eyebrow?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-4 @2xl:flex-row @2xl:items-end @2xl:justify-between">
      <div className="min-w-0 flex-1">
        {eyebrow && (
          <div className="mb-2 flex items-center gap-2 text-thread-strong dark:text-thread">
            <span className="thread-line h-[2px] w-6 rounded-full" aria-hidden />
            <span className="eyebrow">{eyebrow}</span>
          </div>
        )}
        <h1 className="font-display text-[1.75rem] font-semibold leading-tight tracking-[-0.03em] text-foreground sm:text-[2rem]">{title}</h1>
        {description && <p className="mt-1.5 max-w-3xl text-sm leading-6 text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-2 @2xl:justify-end">{actions}</div>}
    </div>
  );
}
