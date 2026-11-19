import { PageContainer } from "./PageContainer";
import { Skeleton } from "./skeleton";

export function DetailPageSkeleton({ cards = 4 }: { cards?: number }) {
  return (
    <PageContainer>
      <div className="space-y-2">
        <Skeleton className="h-4 w-36" />
        <div className="flex flex-col gap-4 border-b pb-5 sm:flex-row sm:items-end sm:justify-between">
          <div className="space-y-2">
            <Skeleton className="h-8 w-72 max-w-full" />
            <Skeleton className="h-4 w-96 max-w-full" />
          </div>
          <Skeleton className="h-9 w-64 max-w-full" />
        </div>
      </div>
      <div className="grid gap-4 md:grid-cols-2" aria-label="Loading details" aria-busy="true">
        {Array.from({ length: cards }).map((_, index) => (
          <div key={index} className="space-y-4 rounded-xl border bg-card p-5">
            <Skeleton className="h-4 w-28" />
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-5/6" />
            <Skeleton className="h-3 w-2/3" />
          </div>
        ))}
      </div>
    </PageContainer>
  );
}
