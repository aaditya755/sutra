import { useSyncExternalStore, type ReactNode } from "react";

export type Theme = "light" | "dark";

const STORAGE_KEY = "sutra-console-theme";

type Listener = () => void;
const listeners = new Set<Listener>();

function systemPrefersDark(): boolean {
  return (
    typeof window !== "undefined" &&
    window.matchMedia?.("(prefers-color-scheme: dark)").matches
  );
}

function readStoredTheme(): Theme | null {
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    return stored === "light" || stored === "dark" ? stored : null;
  } catch {
    return null;
  }
}

let theme: Theme = readStoredTheme() ?? (systemPrefersDark() ? "dark" : "light");

/** Reflect the current theme onto <html> so the `.dark` variant activates. */
function applyToDocument() {
  const root = document.documentElement;
  root.classList.toggle("dark", theme === "dark");
  root.style.colorScheme = theme;
}

// Apply immediately on module load so the first paint matches the theme.
applyToDocument();

function emit() {
  listeners.forEach((listener) => listener());
}

function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function setTheme(next: Theme) {
  if (next === theme) return;
  theme = next;
  try {
    localStorage.setItem(STORAGE_KEY, next);
  } catch {
    // Ignore storage failures (private mode, quota) — theme still applies for the session.
  }
  applyToDocument();
  emit();
}

export function toggleTheme() {
  setTheme(theme === "dark" ? "light" : "dark");
}

/** Subscribe a component to theme changes. Returns the active theme. */
export function useTheme(): Theme {
  return useSyncExternalStore(
    subscribe,
    () => theme,
    () => "light" as Theme,
  );
}

/**
 * The theme store is module-level (framework-free pub/sub), so no
 * React context is strictly required. This provider exists as the documented
 * mount point and keeps App.tsx symmetric with QueryProvider.
 */
export function ThemeProvider({ children }: { children: ReactNode }) {
  return <>{children}</>;
}
