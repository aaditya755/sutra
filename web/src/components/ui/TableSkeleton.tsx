import { Skeleton } from "./skeleton";

/** Placeholder rows shown while a list/table is loading. */
export function TableSkeleton({ rows = 5 }: { rows?: number }) {
  return (
    <div className="overflow-hidden rounded-xl border bg-card" aria-label="Loading table" aria-busy="true">
      <div className="space-y-2 p-4">
        {Array.from({ length: rows }).map((_, i) => (
          <div key={i} className="flex min-h-12 items-center gap-4 rounded-lg px-1">
            <div className="min-w-32 flex-1 space-y-1.5">
              <Skeleton className="h-4 w-36 max-w-full" />
              <Skeleton className="h-3 w-24 max-w-full" />
            </div>
            <Skeleton className="hidden h-4 w-40 sm:block" />
            <Skeleton className="hidden h-4 w-24 md:block" />
            <Skeleton className="h-5 w-16 rounded-full" />
            <Skeleton className="hidden h-4 w-28 lg:block" />
          </div>
        ))}
      </div>
    </div>
  );
}
