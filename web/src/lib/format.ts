/** Small formatting helpers shared by every page. */

export function toMs(value?: string | number | null): number | null {
  if (value === undefined || value === null || value === "") return null;
  const ms = typeof value === "number" ? value : Date.parse(value);
  return Number.isFinite(ms) ? ms : null;
}

/** "3m ago" / "in 2h" / "just now". */
export function formatRelative(value: string | number | null | undefined, now = Date.now()): string {
  const ms = toMs(value);
  if (ms === null) return "—";
  const diff = ms - now;
  const abs = Math.abs(diff);
  if (abs < 5_000) return "just now";
  const text = shortDuration(abs);
  return diff < 0 ? `${text} ago` : `in ${text}`;
}

/** Full local date and time, for tooltips. */
export function formatDateTime(value: string | number | null | undefined): string {
  const ms = toMs(value);
  if (ms === null) return "—";
  return new Date(ms).toLocaleString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    timeZoneName: "short",
  });
}

/** The largest unit only: "45s", "3m", "2h", "5d". */
export function shortDuration(ms: number): string {
  const s = Math.floor(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

/** Two largest units: "1.2s", "5m 12s", "2h 5m", "3d 4h". */
export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)}s`;
  const units: [number, string][] = [
    [86_400_000, "d"],
    [3_600_000, "h"],
    [60_000, "m"],
    [1000, "s"],
  ];
  const parts: string[] = [];
  let rest = Math.floor(ms);
  for (const [size, label] of units) {
    if (rest >= size) {
      parts.push(`${Math.floor(rest / size)}${label}`);
      rest %= size;
    }
    if (parts.length === 2) break;
  }
  return parts.join(" ");
}

/** Time between two timestamps; an open end uses `now`. */
export function durationBetween(start?: string | null, end?: string | null, now = Date.now()): number | null {
  const a = toMs(start);
  if (a === null) return null;
  const b = toMs(end) ?? now;
  return Math.max(0, b - a);
}

/** Seconds as "45s" / "5m 12s" / "2h 5m". */
export function formatSeconds(seconds: number): string {
  return formatDuration(seconds * 1000);
}

/** Go duration syntax, e.g. "90s", "1m30s", "1.5h". */
export const GO_DURATION_RE = /^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$/;

export function isGoDuration(value: string): boolean {
  return GO_DURATION_RE.test(value.trim());
}

/** A Go duration string as milliseconds, or null when it doesn't parse. */
export function parseGoDuration(value?: string | null): number | null {
  if (!value) return null;
  const v = value.trim();
  if (v === "0" || v === "0s") return 0;
  if (!GO_DURATION_RE.test(v)) return null;
  const factor: Record<string, number> = { ns: 1e-6, us: 1e-3, "µs": 1e-3, ms: 1, s: 1000, m: 60_000, h: 3_600_000 };
  let total = 0;
  for (const m of v.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/g)) total += Number(m[1]) * factor[m[2]];
  return total;
}

/** "0s"/empty Go durations read as not set. */
export function isZeroDuration(value?: string | null): boolean {
  return !value || parseGoDuration(value) === 0;
}

/** Pretty JSON for display. Strings that hold JSON are shown parsed. */
export function prettyJson(value: unknown): string {
  if (value === undefined) return "";
  if (typeof value === "string") {
    try {
      return JSON.stringify(JSON.parse(value), null, 2);
    } catch {
      return JSON.stringify(value);
    }
  }
  return JSON.stringify(value, null, 2);
}

export function hasValue(value: unknown): boolean {
  return value !== undefined && value !== null && !(typeof value === "string" && value === "");
}

export function formatNumber(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return "—";
  return n.toLocaleString();
}

export function plural(n: number, word: string, many = `${word}s`): string {
  return `${n.toLocaleString()} ${n === 1 ? word : many}`;
}
