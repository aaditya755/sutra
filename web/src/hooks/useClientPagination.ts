import { useEffect, useMemo, useState } from "react";

/**
 * Pages an already-fetched array in the browser. Clamps the current page whenever
 * `items` shrinks below the current page (e.g. a filter narrows the results,
 * or the last row on the last page gets deleted), so the caller never lands
 * on a page rendering nothing while earlier pages have rows.
 */
export function useClientPagination<T>(items: T[], initialPageSize = 25) {
  const [requestedPage, setPage] = useState(0);
  const [pageSize, setPageSize] = useState<number>(initialPageSize);

  const pageCount = Math.max(1, Math.ceil(items.length / pageSize));

  const page = Math.min(requestedPage, pageCount - 1);

  useEffect(() => {
    if (requestedPage !== page) setPage(page);
  }, [requestedPage, page]);

  const pageItems = useMemo(
    () => items.slice(page * pageSize, page * pageSize + pageSize),
    [items, page, pageSize],
  );

  return {
    page,
    pageSize,
    pageItems,
    totalCount: items.length,
    setPage,
    setPageSize: (size: number) => {
      setPageSize(size);
      setPage(0);
    },
    /** Call when a filter/search input changes, to avoid landing on a now-empty page. */
    resetPage: () => setPage(0),
  };
}
