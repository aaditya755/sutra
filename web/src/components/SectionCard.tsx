import type { ReactNode } from "react";
import { Card, CardContent, CardHeader, CardTitle } from "./ui/card";
import { cn } from "@/lib/utils";

/**
 * Card with an optional header row (title + actions) and padded content — the
 * common "section" pattern on detail pages. Thin, app-level convenience over the
 * shadcn Card primitives so section markup stays concise.
 */
export function SectionCard({
  title,
  actions,
  children,
  className,
  contentClassName,
  headerClassName,
  padded = true,
}: {
  title?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
  contentClassName?: string;
  headerClassName?: string;
  /** Set false for full-bleed content (e.g. a table that manages its own padding). */
  padded?: boolean;
}) {
  return (
    <Card className={cn("overflow-hidden", className)}>
      {(title || actions) && (
        <CardHeader className={cn("flex flex-row flex-wrap items-center justify-between gap-3 space-y-0 border-b px-5 py-3 sm:px-5 sm:py-3", headerClassName)}>
          {title && <CardTitle className="font-display text-[15px] font-semibold">{title}</CardTitle>}
          {actions && <div className="flex items-center gap-2">{actions}</div>}
        </CardHeader>
      )}
      {padded ? (
        // CardContent drops its top padding (`pt-0`, also at `sm:`) for the
        // shadcn header layout. A SectionCard's content is always its own
        // box, so the padding is set at both sizes here, and a padding in
        // contentClassName (e.g. `p-4`) applies at `sm:` too - otherwise the
        // base `sm:pt-0` would survive it and leave no top padding on wide
        // screens.
        <CardContent className={cn("p-5 sm:p-6", contentClassName, smPadding(contentClassName))}>{children}</CardContent>
      ) : (
        children
      )}
    </Card>
  );
}

/** The padding classes of `className` (p-4, px-3, pt-0 ...) again at `sm:`. */
function smPadding(className?: string): string {
  return (className ?? "")
    .split(/\s+/)
    .filter((c) => /^p[xytrbl]?-/.test(c))
    .map((c) => `sm:${c}`)
    .join(" ");
}
