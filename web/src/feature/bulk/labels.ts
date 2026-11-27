/** Shared labels and colours for bulk operations. Pure (no React). */
export const BULK_STATUS: Record<string, { label: string; variant: "info" | "success" | "warning" | "destructive" | "slate" }> = {
  PENDING: { label: "Pending", variant: "slate" },
  RUNNING: { label: "Running", variant: "info" },
  COMPLETED: { label: "Completed", variant: "success" },
  CANCELED: { label: "Canceled", variant: "warning" },
  FAILED: { label: "Failed", variant: "destructive" },
};

export const ITEM_STATUS: Record<string, { label: string; variant: "slate" | "success" | "neutral" | "destructive" }> = {
  PENDING: { label: "Pending", variant: "slate" },
  SUCCEEDED: { label: "Succeeded", variant: "success" },
  SKIPPED: { label: "Skipped", variant: "neutral" },
  FAILED: { label: "Failed", variant: "destructive" },
};

export const ACTION_LABEL: Record<string, string> = { cancel: "Cancel", terminate: "Terminate", signal: "Signal" };

/** Share of items handled (succeeded + skipped + failed), 0..1. */
export function bulkDone(o: { total: number; succeeded: number; skipped: number; failed: number }): number {
  if (!o.total) return 1;
  return Math.min(1, (o.succeeded + o.skipped + o.failed) / o.total);
}

/** Rough time left at the operation's rate, in ms; null when finished or unknown. */
export function bulkEta(o: { pending: number; rate: number }): number | null {
  if (!o.pending || !o.rate) return null;
  return (o.pending / o.rate) * 1000;
}
