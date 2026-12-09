import type { NamespaceLimitCode, NamespaceLimits, NamespaceLimitsStatus } from "../../types/sutra.types";

/**
 * Namespace limits form and display helpers (pure, unit-tested in tests/limits.test.mjs).
 * The checks mirror the server (internal/api/limits.go); the server checks again.
 */

export const NO_LIMITS: NamespaceLimits = { max_start_rate: null, start_burst: null, max_open_runs: null, max_storage_bytes: null };

/** Text fields of the limits form. Empty = no limit. Storage is in GiB (1 GiB = 1024³ bytes). */
export interface LimitsForm {
  rate: string;
  burst: string;
  openRuns: string;
  storageGiB: string;
}

const GiB = 1024 ** 3;

export function limitsToForm(l: NamespaceLimits | undefined): LimitsForm {
  const s = (v: number | null | undefined) => (v === null || v === undefined ? "" : String(v));
  return {
    rate: s(l?.max_start_rate),
    burst: s(l?.start_burst),
    openRuns: s(l?.max_open_runs),
    storageGiB: l?.max_storage_bytes === null || l?.max_storage_bytes === undefined ? "" : String(+(l.max_storage_bytes / GiB).toFixed(3)),
  };
}

export type LimitsErrors = Partial<Record<keyof LimitsForm, string>>;

/** Parses the form. Returns the limits to send, or the errors to show. */
export function parseLimitsForm(f: LimitsForm): { limits: NamespaceLimits | null; errors: LimitsErrors } {
  const errors: LimitsErrors = {};
  const num = (v: string) => (v.trim() === "" ? null : Number(v.trim()));
  const rate = num(f.rate);
  const burst = num(f.burst);
  const open = num(f.openRuns);
  const gib = num(f.storageGiB);
  if (rate !== null && (!Number.isFinite(rate) || rate <= 0 || rate > 1_000_000)) errors.rate = "More than 0 and at most 1,000,000 per second.";
  if (burst !== null && (!Number.isInteger(burst) || burst < 1 || burst > 1_000_000)) errors.burst = "A whole number from 1 to 1,000,000.";
  else if (burst !== null && rate === null) errors.burst = "Set a start rate first (burst only applies to it).";
  if (open !== null && (!Number.isInteger(open) || open < 0)) errors.openRuns = "A whole number, 0 or more.";
  if (gib !== null && (!Number.isFinite(gib) || gib < 0)) errors.storageGiB = "A number of GiB, 0 or more.";
  if (Object.keys(errors).length > 0) return { limits: null, errors };
  return {
    limits: { max_start_rate: rate, start_burst: burst, max_open_runs: open, max_storage_bytes: gib === null ? null : Math.round(gib * GiB) },
    errors,
  };
}

export function sameLimits(a: NamespaceLimits | undefined, b: NamespaceLimits | null): boolean {
  if (!a || !b) return false;
  return a.max_start_rate === b.max_start_rate && a.start_burst === b.start_burst && a.max_open_runs === b.max_open_runs && a.max_storage_bytes === b.max_storage_bytes;
}

export function hasLimits(l: NamespaceLimits | undefined): boolean {
  return !!l && (l.max_start_rate !== null || l.max_open_runs !== null || l.max_storage_bytes !== null);
}

/** Use as a percent of the limit (0..100+), or null when there is no limit or no use known. */
export function usePercent(used: number | null | undefined, limit: number | null | undefined): number | null {
  if (limit === null || limit === undefined || used === null || used === undefined) return null;
  if (limit === 0) return 100; // a 0 limit refuses every new run
  return (used / limit) * 100;
}

/** ok < 80%, warn 80–99%, full at 100% (new runs are refused). */
export function limitLevel(pct: number | null): "none" | "ok" | "warn" | "full" {
  if (pct === null) return "none";
  if (pct >= 100) return "full";
  if (pct >= 80) return "warn";
  return "ok";
}

export const LIMIT_CODE_LABEL: Record<NamespaceLimitCode, string> = {
  NAMESPACE_START_RATE_LIMITED: "Start rate",
  NAMESPACE_OPEN_RUNS_LIMIT: "Open runs",
  NAMESPACE_STORAGE_LIMIT: "Storage",
};

/** Total starts refused today. */
export function rejectedToday(st: NamespaceLimitsStatus | undefined): number {
  return Object.values(st?.starts_rejected_today ?? {}).reduce<number>((a, b) => a + (b ?? 0), 0);
}

/** The effective burst: what the server uses when start_burst is empty. */
export function effectiveBurst(l: NamespaceLimits): number | null {
  if (l.max_start_rate === null) return null;
  return l.start_burst ?? Math.max(1, Math.ceil(l.max_start_rate));
}
