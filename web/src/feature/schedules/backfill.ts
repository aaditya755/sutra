/**
 * Pure helpers for the schedule backfill form: converting between a
 * `datetime-local` value in the schedule's timezone and UTC. No React and no
 * path aliases, so the node tests can import this file directly.
 */

/** How far `tz` is ahead of UTC at the instant `utcMs`, in ms (e.g. +5:30 = 19_800_000). */
export function tzOffsetMs(tz: string, utcMs: number): number {
  const fmt = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    hourCycle: "h23",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
  const p: Record<string, number> = {};
  for (const part of fmt.formatToParts(new Date(utcMs))) if (part.type !== "literal") p[part.type] = Number(part.value);
  const wall = Date.UTC(p.year, p.month - 1, p.day, p.hour % 24, p.minute, p.second);
  return wall - Math.floor(utcMs / 1000) * 1000;
}

/** Parses "YYYY-MM-DDTHH:mm" (or with seconds) as wall-clock numbers, read as if UTC. */
function wallMs(local: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(local.trim());
  if (!m) return null;
  return Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], m[6] ? +m[6] : 0);
}

/**
 * The UTC instant of a wall-clock time in `tz`. Two passes handle offset
 * changes (DST); a time inside a "spring forward" gap lands just after it.
 */
export function zonedToUtc(local: string, tz: string): number | null {
  const wall = wallMs(local);
  if (wall === null) return null;
  let t = wall - tzOffsetMs(tz, wall);
  t = wall - tzOffsetMs(tz, t);
  return t;
}

/** A UTC instant as a `datetime-local` value ("YYYY-MM-DDTHH:mm") in `tz`. */
export function utcToZonedInput(utcMs: number, tz: string): string {
  return new Date(utcMs + tzOffsetMs(tz, utcMs)).toISOString().slice(0, 16);
}

/** The default range: the last 30 minutes, ending at the current whole minute. */
export function defaultBackfillRange(now: number, tz: string): { start: string; end: string } {
  const end = Math.floor(now / 60_000) * 60_000;
  return { start: utcToZonedInput(end - 30 * 60_000, tz), end: utcToZonedInput(end, tz) };
}

/** "UTC+05:30" style label for the offset at an instant. */
export function offsetLabel(tz: string, utcMs: number): string {
  const off = tzOffsetMs(tz, utcMs) / 60_000;
  const sign = off < 0 ? "-" : "+";
  const abs = Math.abs(off);
  return `UTC${sign}${String(Math.floor(abs / 60)).padStart(2, "0")}:${String(abs % 60).padStart(2, "0")}`;
}

/** Share of a backfill's fire times already handled (started or skipped), 0..1. */
export function backfillProgress(b: { total: number; started: number; skipped: number }): number {
  if (!b.total) return 1;
  return Math.min(1, (b.started + b.skipped) / b.total);
}
