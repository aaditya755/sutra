import { useSyncExternalStore } from "react";
import { API_BASE_URL, STORAGE_KEYS } from "../../constants/api";
import type { WhoAmI } from "../../types/sutra.types";

/**
 * Who is signed in. The API key lives in sessionStorage (cleared when the tab
 * closes) and is sent as `Authorization: Bearer <key>` on every request.
 * When the server runs with auth off, whoami says so and no key is needed.
 */
type AuthState =
  | { status: "loading" | "anonymous"; who: null; error: null }
  | { status: "authenticated"; who: WhoAmI; error: null }
  | { status: "error"; who: null; error: string };

let state: AuthState = { status: "loading", who: null, error: null };
const listeners = new Set<() => void>();
let started = false;

function update(next: AuthState) {
  state = next;
  listeners.forEach((l) => l());
}

export function subscribeAuth(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
export function getAuthState(): AuthState {
  return state;
}
export function useAuth() {
  return useSyncExternalStore(subscribeAuth, getAuthState, getAuthState);
}

export function getApiKey(): string | null {
  try {
    return sessionStorage.getItem(STORAGE_KEYS.apiKey);
  } catch {
    return memoryKey;
  }
}
// Fallback when sessionStorage is blocked: the key lasts for this page only.
let memoryKey: string | null = null;
function setApiKey(key: string | null) {
  memoryKey = key;
  try {
    if (key) sessionStorage.setItem(STORAGE_KEYS.apiKey, key);
    else sessionStorage.removeItem(STORAGE_KEYS.apiKey);
  } catch {
    /* storage disabled: keep the in-memory copy */
  }
}

export class AuthError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

async function fetchWhoAmI(key: string | null): Promise<WhoAmI> {
  let res: Response;
  try {
    res = await fetch(`${API_BASE_URL}/whoami`, {
      cache: "no-store",
      headers: key ? { Authorization: `Bearer ${key}` } : {},
    });
  } catch {
    throw new AuthError(0, "Can't reach the Sutra server. Check that it is running.");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const message =
      res.status === 401
        ? "This API key is not valid, or it was revoked."
        : (data as { message?: string }).message || `Sign-in check failed (${res.status}).`;
    throw new AuthError(res.status, message);
  }
  return data as WhoAmI;
}

/** Checks the stored key (or auth-off mode) once at startup. */
export function startAuth() {
  if (started) return;
  started = true;
  void refreshAuth();
}

export async function refreshAuth() {
  const key = getApiKey();
  try {
    const who = await fetchWhoAmI(key);
    update({ status: "authenticated", who, error: null });
  } catch (err) {
    if (err instanceof AuthError && err.status === 401) {
      setApiKey(null);
      update({ status: "anonymous", who: null, error: null });
    } else {
      update({ status: "error", who: null, error: err instanceof Error ? err.message : "Unable to check your API key." });
    }
  }
}

/** Signs in with an API key. Throws AuthError when the key is rejected. */
export async function login(key: string) {
  const trimmed = key.trim();
  const who = await fetchWhoAmI(trimmed);
  setApiKey(trimmed);
  update({ status: "authenticated", who, error: null });
}

export function logout() {
  setApiKey(null);
  update({ status: "anonymous", who: null, error: null });
}

/** Any 401 from the API: forget the key and go back to the login page. */
export function handleUnauthorized() {
  if (state.status === "authenticated" && state.who.auth_off) return;
  setApiKey(null);
  update({ status: "anonymous", who: null, error: null });
}
