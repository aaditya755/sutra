import { Fragment, type ReactNode } from "react";
import { useClientPagination } from "@/hooks/useClientPagination";
import { DataPagination, PAGE_SIZE_OPTIONS } from "./DataPagination";

export function PagedList<T>({ items, label, pageSize, renderPage }: {
  items: T[];
  label: string;
  pageSize?: number;
  renderPage: (items: T[]) => ReactNode;
}) {
  const paging = useClientPagination(items, pageSize ?? PAGE_SIZE_OPTIONS[0]);
  return (
    <>
      <Fragment key={`${paging.page}:${paging.pageSize}`}>{renderPage(paging.pageItems)}</Fragment>
      {items.length > (pageSize ?? PAGE_SIZE_OPTIONS[0]) && (
        <DataPagination
          {...paging}
          label={`${label} pagination`}
          rowsOnPage={paging.pageItems.length}
          onPageChange={paging.setPage}
          onPageSizeChange={pageSize == null ? paging.setPageSize : undefined}
          className="border-t px-4 py-2"
        />
      )}
    </>
  );
}
