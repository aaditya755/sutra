/**
 * Workflow search state: what the filter bar shows, how it is kept in the URL
 * (so a search can be shared or bookmarked), and how it becomes the API's query
 * parameters (GET /workflows) or a RunFilter (bulk operations).
 * Pure: no React and no path aliases, so the node tests can import it.
 */
import type { RunFilter, SearchOrder } from "../../types/sutra.types";

export type RangePreset = "1h" | "24h" | "7d";
export const RANGE_PRESETS: { value: RangePreset; label: string; ms: number }[] = [
  { value: "1h", label: "Last hour", ms: 3_600_000 },
  { value: "24h", label: "Last 24 hours", ms: 86_400_000 },
  { value: "7d", label: "Last 7 days", ms: 7 * 86_400_000 },
];

/** A time range: a moving preset ("last 24h", resolved when the search runs) or fixed bounds. */
export interface TimeRange {
  preset?: RangePreset;
  /** RFC3339, inclusive. */
  after?: string;
  /** RFC3339, exclusive. */
  before?: string;
}

export interface SearchState {
  statuses: string[];
  types: string[];
  queue: string;
  idPrefix: string;
  runId: string;
  /** [key, value] pairs; keys may contain dots. */
  tags: [string, string][];
  created: TimeRange;
  closed: TimeRange;
  scheduleId: string;
  parentRunId: string;
  concurrencyKey: string;
  hasTaskError: "" | "true" | "false";
  order: SearchOrder;
  size: number;
  /** Ask the server for an exact count (capped at 100,000). */
  count: boolean;
}

export const PAGE_SIZES = [25, 50, 100, 250] as const;
export const ORDERS: { value: SearchOrder; label: string }[] = [
  { value: "created_desc", label: "Newest first" },
  { value: "created_asc", label: "Oldest first" },
  { value: "closed_desc", label: "Recently closed" },
];

export const EMPTY_SEARCH: SearchState = {
  statuses: [],
  types: [],
  queue: "",
  idPrefix: "",
  runId: "",
  tags: [],
  created: {},
  closed: {},
  scheduleId: "",
  parentRunId: "",
  concurrencyKey: "",
  hasTaskError: "",
  order: "created_desc",
  size: 50,
  count: false,
};

const list = (v: string | null) =>
  (v ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

/** "key=value" -> [key, value]; the key is everything before the first "=". */
export function parseTag(text: string): [string, string] | null {
  const t = text.trim();
  const i = t.indexOf("=");
  if (i <= 0) return null;
  const key = t.slice(0, i).trim();
  return key ? [key, t.slice(i + 1).trim()] : null;
}

function readRange(p: URLSearchParams, name: "created" | "closed"): TimeRange {
  const preset = p.get(name);
  if (preset && RANGE_PRESETS.some((r) => r.value === preset)) return { preset: preset as RangePreset };
  const r: TimeRange = {};
  const after = p.get(`${name}_after`);
  const before = p.get(`${name}_before`);
  if (after && !Number.isNaN(Date.parse(after))) r.after = after;
  if (before && !Number.isNaN(Date.parse(before))) r.before = before;
  return r;
}

/** Reads the search from the page URL. Unknown or bad values fall back to defaults. */
export function parseSearchParams(p: URLSearchParams): SearchState {
  const order = p.get("order");
  const size = Number(p.get("size"));
  const hte = p.get("has_task_error");
  return {
    statuses: list(p.get("status")).map((s) => s.toUpperCase()),
    types: list(p.get("type")),
    queue: p.get("queue") ?? "",
    idPrefix: p.get("id_prefix") ?? "",
    runId: p.get("run_id") ?? "",
    tags: p.getAll("tag").map(parseTag).filter((t): t is [string, string] => !!t),
    created: readRange(p, "created"),
    closed: readRange(p, "closed"),
    scheduleId: p.get("schedule_id") ?? "",
    parentRunId: p.get("parent_run_id") ?? "",
    concurrencyKey: p.get("concurrency_key") ?? "",
    hasTaskError: hte === "true" || hte === "false" ? hte : "",
    order: ORDERS.some((o) => o.value === order) ? (order as SearchOrder) : "created_desc",
    size: (PAGE_SIZES as readonly number[]).includes(size) ? size : 50,
    count: p.get("count") === "1" || p.get("count") === "true",
  };
}

/** The search as URL parameters; defaults are left out so links stay short. */
export function toSearchParams(s: SearchState): URLSearchParams {
  const p = new URLSearchParams();
  if (s.statuses.length) p.set("status", s.statuses.join(","));
  if (s.types.length) p.set("type", s.types.join(","));
  if (s.queue.trim()) p.set("queue", s.queue.trim());
  if (s.idPrefix.trim()) p.set("id_prefix", s.idPrefix.trim());
  if (s.runId.trim()) p.set("run_id", s.runId.trim());
  for (const [k, v] of s.tags) p.append("tag", `${k}=${v}`);
  for (const name of ["created", "closed"] as const) {
    const r = s[name];
    if (r.preset) p.set(name, r.preset);
    else {
      if (r.after) p.set(`${name}_after`, r.after);
      if (r.before) p.set(`${name}_before`, r.before);
    }
  }
  if (s.scheduleId.trim()) p.set("schedule_id", s.scheduleId.trim());
  if (s.parentRunId.trim()) p.set("parent_run_id", s.parentRunId.trim());
  if (s.concurrencyKey.trim()) p.set("concurrency_key", s.concurrencyKey.trim());
  if (s.hasTaskError) p.set("has_task_error", s.hasTaskError);
  if (s.order !== "created_desc") p.set("order", s.order);
  if (s.size !== 50) p.set("size", String(s.size));
  if (s.count) p.set("count", "1");
  return p;
}

/** Fixed bounds for a range; a preset becomes "now minus N" at the moment of the search. */
export function resolveRange(r: TimeRange, now: number): { after?: string; before?: string } {
  if (r.preset) {
    const ms = RANGE_PRESETS.find((x) => x.value === r.preset)!.ms;
    return { after: new Date(now - ms).toISOString() };
  }
  return { after: r.after, before: r.before };
}

/** The filter part of a search, with presets resolved to fixed times. */
export function toRunFilter(s: SearchState, now: number): RunFilter {
  const f: RunFilter = {};
  if (s.statuses.length) f.status = [...s.statuses];
  if (s.types.length) f.type = [...s.types];
  if (s.queue.trim()) f.queue = s.queue.trim();
  if (s.idPrefix.trim()) f.id_prefix = s.idPrefix.trim();
  if (s.runId.trim()) f.run_id = s.runId.trim();
  if (s.tags.length) f.tags = Object.fromEntries(s.tags);
  const c = resolveRange(s.created, now);
  if (c.after) f.created_after = c.after;
  if (c.before) f.created_before = c.before;
  const d = resolveRange(s.closed, now);
  if (d.after) f.closed_after = d.after;
  if (d.before) f.closed_before = d.before;
  if (s.scheduleId.trim()) f.schedule_id = s.scheduleId.trim();
  if (s.parentRunId.trim()) f.parent_run_id = s.parentRunId.trim();
  if (s.concurrencyKey.trim()) f.concurrency_key = s.concurrencyKey.trim();
  if (s.hasTaskError) f.has_task_error = s.hasTaskError === "true";
  return f;
}

/** GET /workflows query string for a filter, order, page and count. */
export function searchQuery(f: RunFilter, opts: { order: SearchOrder; limit: number; cursor?: string; count?: boolean }): string {
  const p = new URLSearchParams();
  if (f.status?.length) p.set("status", f.status.join(","));
  if (f.type?.length) p.set("type", f.type.join(","));
  for (const k of ["queue", "id_prefix", "run_id", "created_after", "created_before", "closed_after", "closed_before", "schedule_id", "parent_run_id", "concurrency_key"] as const) {
    const v = f[k];
    if (v) p.set(k, v);
  }
  for (const [k, v] of Object.entries(f.tags ?? {})) p.set(`tag.${k}`, v);
  if (f.has_task_error !== undefined) p.set("has_task_error", String(f.has_task_error));
  if (opts.order !== "created_desc") p.set("order", opts.order);
  p.set("limit", String(opts.limit));
  if (opts.cursor) p.set("cursor", opts.cursor);
  if (opts.count) p.set("count", "true");
  return `?${p}`;
}

/** True when the search narrows anything (paging and order don't count). */
export function hasFilters(s: SearchState): boolean {
  const f = toRunFilter(s, Date.now());
  return Object.keys(f).length > 0;
}

const STATUS_WORD: Record<string, string> = {
  RUNNING: "Running",
  QUEUED: "Queued",
  COMPLETED: "Completed",
  FAILED: "Failed",
  CANCELED: "Canceled",
  TERMINATED: "Terminated",
  TIMED_OUT: "Timed out",
  CONTINUED_AS_NEW: "Continued as new",
  BLOCKED: "Blocked",
};

const when = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });

function rangeText(after?: string, before?: string): string {
  if (after && before) return `${when(after)} – ${when(before)}`;
  if (after) return `since ${when(after)}`;
  return `before ${when(before!)}`;
}

/** A filter in plain words, one entry per condition: ["Status: Running, Failed", "Tag sutra.backfill = 1234"]. */
export function describeFilter(f: RunFilter | undefined): string[] {
  if (!f) return [];
  const out: string[] = [];
  if (f.status?.length) out.push(`Status: ${f.status.map((s) => STATUS_WORD[s] ?? s).join(", ")}`);
  if (f.type?.length) out.push(`Type: ${f.type.join(", ")}`);
  if (f.queue) out.push(`Queue: ${f.queue}`);
  if (f.id_prefix) out.push(`ID starts with ${f.id_prefix}`);
  if (f.run_id) out.push(`Run ID ${f.run_id}`);
  for (const [k, v] of Object.entries(f.tags ?? {})) out.push(`Tag ${k} = ${v}`);
  if (f.created_after || f.created_before) out.push(`Started ${rangeText(f.created_after, f.created_before)}`);
  if (f.closed_after || f.closed_before) out.push(`Closed ${rangeText(f.closed_after, f.closed_before)}`);
  if (f.schedule_id) out.push(`Schedule: ${f.schedule_id}`);
  if (f.parent_run_id) out.push(`Parent run ${f.parent_run_id}`);
  if (f.concurrency_key) out.push(`Concurrency key: ${f.concurrency_key}`);
  if (f.has_task_error !== undefined) out.push(f.has_task_error ? "Has a task error" : "No task error");
  return out;
}

/** "1,234" or "100,000+" when the server stopped counting. */
export function countText(n: number, capped?: boolean): string {
  return `${n.toLocaleString()}${capped ? "+" : ""}`;
}
