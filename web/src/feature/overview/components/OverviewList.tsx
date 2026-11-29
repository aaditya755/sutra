import type { ReactNode } from "react";
import { DataPagination } from "@/components/ui/DataPagination";
import { useClientPagination } from "@/hooks/useClientPagination";

const PAGE_SIZE = 4;

export function OverviewList<T>({ items, label, empty, renderItem }: {
  items: T[];
  label: string;
  empty: ReactNode;
  renderItem: (item: T) => ReactNode;
}) {
  const paging = useClientPagination(items, PAGE_SIZE);
  return (
    <>
      <div key={paging.page} role="region" aria-label={label} tabIndex={0} className="h-76 overflow-auto overscroll-contain focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring">
        {items.length ? <ul className="divide-y">{paging.pageItems.map(renderItem)}</ul> : empty}
      </div>
      {items.length > PAGE_SIZE && (
        <DataPagination
          {...paging}
          label={`${label} pagination`}
          rowsOnPage={paging.pageItems.length}
          onPageChange={paging.setPage}
          className="justify-end border-t bg-muted/25 px-4 py-2"
        />
      )}
    </>
  );
}
