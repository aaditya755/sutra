import { formatNumber } from "@/lib/format";
import type { BulkOperation } from "@/types/sutra.types";

/** A stacked bar: succeeded (green), skipped (grey), failed (red), pending (track). */
export function BulkProgress({ op, showText = true }: { op: BulkOperation; showText?: boolean }) {
  const pct = (n: number) => `${op.total ? (n / op.total) * 100 : 0}%`;
  return (
    <div className="min-w-0">
      <div
        className="flex h-2 overflow-hidden rounded-full bg-muted"
        role="progressbar"
        aria-label="Bulk operation progress"
        aria-valuemin={0}
        aria-valuemax={op.total}
        aria-valuenow={op.succeeded + op.skipped + op.failed}
      >
        <span className="h-full bg-success" style={{ width: pct(op.succeeded) }} />
        <span className="h-full bg-slate/45" style={{ width: pct(op.skipped) }} />
        <span className="h-full bg-destructive" style={{ width: pct(op.failed) }} />
      </div>
      {showText && (
        <p className="mt-1 text-xs tabular-nums text-muted-foreground">
          <span className="font-medium text-success">{formatNumber(op.succeeded)}</span> succeeded · {formatNumber(op.skipped)} skipped ·{" "}
          <span className={op.failed ? "font-medium text-destructive" : undefined}>{formatNumber(op.failed)} failed</span> · {formatNumber(op.pending)} pending /{" "}
          {formatNumber(op.total)}
        </p>
      )}
    </div>
  );
}
