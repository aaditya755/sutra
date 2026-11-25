import { API_BASE_URL } from "../constants/api";
import { getApiKey, handleUnauthorized } from "../feature/auth/authStore";
import type { APIErrorBody } from "../types/sutra.types";

/** A non-2xx answer from the Sutra API: `{code, message}`. */
export class ApiError extends Error {
  code: string;
  status: number;

  constructor(status: number, body: Partial<APIErrorBody>) {
    super(body.message || defaultMessage(status));
    this.name = "ApiError";
    this.code = body.code || "UNKNOWN";
    this.status = status;
  }
}

function defaultMessage(status: number): string {
  switch (status) {
    case 401:
      return "Your API key is missing or no longer valid. Please sign in again.";
    case 403:
      return "Your API key's role does not allow this action.";
    case 404:
      return "Not found.";
    case 409:
      return "This conflicts with the current state. Refresh and try again.";
    case 413:
      return "The payload is too large.";
    default:
      return `Request failed (${status}).`;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const key = getApiKey();
  let res: Response;
  try {
    res = await fetch(`${API_BASE_URL}${path}`, {
      ...init,
      credentials: "same-origin",
      cache: "no-store",
      headers: {
        "Content-Type": "application/json",
        ...(key ? { Authorization: `Bearer ${key}` } : {}),
        ...init?.headers,
      },
    });
  } catch {
    throw new ApiError(0, { code: "NETWORK", message: "Can't reach the Sutra server. Check that it is running." });
  }

  if (res.status === 204) return undefined as T;

  const text = await res.text();
  let data: unknown = undefined;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { message: text.trim().slice(0, 300) };
    }
  }

  if (!res.ok) {
    if (res.status === 401) handleUnauthorized();
    throw new ApiError(res.status, (data ?? {}) as Partial<APIErrorBody>);
  }
  return data as T;
}

const body = (value: unknown) => (value === undefined ? undefined : JSON.stringify(value));

export const api = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, value?: unknown) => request<T>(path, { method: "POST", body: body(value ?? {}) }),
  put: <T>(path: string, value?: unknown) => request<T>(path, { method: "PUT", body: body(value ?? {}) }),
  patch: <T>(path: string, value?: unknown) => request<T>(path, { method: "PATCH", body: body(value ?? {}) }),
  delete: <T>(path: string, value?: unknown) => request<T>(path, { method: "DELETE", body: body(value) }),
};

/** `/namespaces/{ns}` + path, with the namespace escaped. */
export function nsPath(ns: string, path: string): string {
  return `/namespaces/${encodeURIComponent(ns)}${path}`;
}

/** Builds `?a=1&b=2`, skipping empty values. */
export function toQuery(params: Record<string, string | number | undefined | null>): string {
  const search = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") search.set(k, String(v));
  }
  const s = search.toString();
  return s ? `?${s}` : "";
}
