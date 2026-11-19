/** Parses a JSON text box. Empty text means "no value". */
export function parseJsonInput(text: string): { ok: true; value: unknown } | { ok: false; error: string } {
  const t = text.trim();
  if (!t) return { ok: true, value: undefined };
  try {
    return { ok: true, value: JSON.parse(t) };
  } catch (err) {
    return { ok: false, error: `Not valid JSON: ${err instanceof Error ? err.message : "parse error"}` };
  }
}

/** "key=value" lines (or comma separated) into a tags map. */
export function parseTags(text: string): { ok: true; value: Record<string, string> | undefined } | { ok: false; error: string } {
  const out: Record<string, string> = {};
  const parts = text
    .split(/[\n,]/)
    .map((p) => p.trim())
    .filter(Boolean);
  for (const part of parts) {
    const i = part.indexOf("=");
    if (i <= 0) return { ok: false, error: `"${part}" should look like key=value` };
    out[part.slice(0, i).trim()] = part.slice(i + 1).trim();
  }
  return { ok: true, value: parts.length ? out : undefined };
}

export function tagsToText(tags?: Record<string, unknown>): string {
  if (!tags) return "";
  return Object.entries(tags)
    .map(([k, v]) => `${k}=${typeof v === "string" ? v : JSON.stringify(v)}`)
    .join("\n");
}

export function jsonToText(value: unknown): string {
  if (value === undefined || value === null) return "";
  if (typeof value === "string") {
    try {
      return JSON.stringify(JSON.parse(value), null, 2);
    } catch {
      return JSON.stringify(value);
    }
  }
  return JSON.stringify(value, null, 2);
}
