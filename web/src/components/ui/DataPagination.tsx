import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "./button";
import { SelectField } from "./select";
import { cn } from "@/lib/utils";

export const PAGE_SIZE_OPTIONS = [25, 50, 100] as const;

/**
 * Pagination controls. Without `totalCount`, this assumes an offset-based
 * endpoint that doesn't return a total - "Next" is enabled only while the
 * current page came back full. With `totalCount` (e.g. a client-side page
 * over an already-fetched array), "Next"/the range label are exact instead.
 */
export function DataPagination({
  label = "Pagination",
  page,
  pageSize,
  rowsOnPage,
  totalCount,
  hasNext: hasNextProp,
  onPageChange,
  onPageSizeChange,
  isFetching,
  sizes = PAGE_SIZE_OPTIONS,
  className = "pt-3",
}: {
  label?: string;
  page: number; // 0-based
  pageSize: number;
  rowsOnPage: number;
  totalCount?: number;
  /** For cursor-paged endpoints that say whether more rows exist. */
  hasNext?: boolean;
  onPageChange: (page: number) => void;
  onPageSizeChange?: (size: number) => void;
  isFetching?: boolean;
  /** The "Rows per page" choices; the default suits long server-paged lists. */
  sizes?: readonly number[];
  className?: string;
}) {
  const from = page * pageSize + (rowsOnPage > 0 ? 1 : 0);
  const to = page * pageSize + rowsOnPage;
  const hasNext = hasNextProp ?? (totalCount != null ? to < totalCount : rowsOnPage === pageSize);

  return (
    <nav aria-label={label} className={cn("flex flex-wrap items-center justify-between gap-3", className)}>
      {onPageSizeChange && <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span>Rows per page</span>
        <SelectField
          label="Rows per page"
          value={pageSize}
          onChange={(size) => onPageSizeChange(size)}
          options={sizes.map((n) => ({ value: n, label: String(n) }))}
          className="h-8 w-[4.5rem]"
        />
      </div>}
      <div className="flex items-center gap-3">
        <span className="tabular-nums text-xs text-muted-foreground">
          {rowsOnPage === 1 ? from : rowsOnPage > 1 ? `${from}–${to}` : "0"}
          {totalCount != null ? ` of ${totalCount}` : ""}
        </span>
        <div className="flex items-center gap-1">
          <Button
            variant="outline"
            size="sm"
            disabled={page === 0 || isFetching}
            onClick={() => onPageChange(page - 1)}
          >
            <ChevronLeft />
            Prev
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={!hasNext || isFetching}
            onClick={() => onPageChange(page + 1)}
          >
            Next
            <ChevronRight />
          </Button>
        </div>
      </div>
    </nav>
  );
}
