import type { ReactNode } from "react";

export type PageWidth = "md" | "lg" | "xl" | "wide" | "full";

const WIDTH_CLASSES: Record<PageWidth, string> = {
  md: "max-w-4xl", // forms
  lg: "max-w-6xl", // lists & detail pages
  xl: "max-w-7xl", // dashboards
  wide: "max-w-[136rem]", // data-dense pages that should use big screens (run detail, usage, overview)
  full: "max-w-none",
};

/** Standard page shell: centered, width-capped column with consistent padding and rhythm. */
export function PageContainer({ width = "lg", children }: { width?: PageWidth; children: ReactNode }) {
  return (
    <div className={`@container mx-auto w-full min-w-0 ${WIDTH_CLASSES[width]} space-y-6 px-4 py-6 sm:px-6 lg:px-10 lg:py-8`}>
      {children}
    </div>
  );
}
