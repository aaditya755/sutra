import { useSyncExternalStore } from "react";

const COLLAPSED_KEY = "sutra-console-sidebar-collapsed";
const COLLAPSED_GROUPS_KEY = "sutra-console-sidebar-collapsed-groups";

type Listener = () => void;
const listeners = new Set<Listener>();

function emit() {
  listeners.forEach((listener) => listener());
}

function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function readCollapsed(): boolean {
  try {
    return localStorage.getItem(COLLAPSED_KEY) === "1";
  } catch {
    return false;
  }
}

let collapsed = readCollapsed();

export function setSidebarCollapsed(next: boolean) {
  if (next === collapsed) return;
  collapsed = next;
  try {
    localStorage.setItem(COLLAPSED_KEY, next ? "1" : "0");
  } catch {
    // Ignore storage failures — the collapse still applies for the session.
  }
  emit();
}

export function toggleSidebarCollapsed() {
  setSidebarCollapsed(!collapsed);
}

/** Desktop-only preference (the mobile drawer always shows the full nav). */
export function useSidebarCollapsed(): boolean {
  return useSyncExternalStore(subscribe, () => collapsed, () => false);
}

// Nav groups (e.g. "ETL Pipelines") default to expanded - this stores only the
// ones a user has explicitly collapsed, keyed by the group's `to` path, so a
// freshly added group with no stored preference still starts expanded.
function readCollapsedGroups(): Set<string> {
  try {
    const raw = localStorage.getItem(COLLAPSED_GROUPS_KEY);
    return raw ? new Set(JSON.parse(raw)) : new Set();
  } catch {
    return new Set();
  }
}

let collapsedGroups = readCollapsedGroups();

export function toggleGroupExpanded(groupTo: string) {
  const next = new Set(collapsedGroups);
  if (next.has(groupTo)) next.delete(groupTo);
  else next.add(groupTo);
  collapsedGroups = next;
  try {
    localStorage.setItem(COLLAPSED_GROUPS_KEY, JSON.stringify([...next]));
  } catch {
    // Ignore storage failures — the toggle still applies for the session.
  }
  emit();
}

export function useIsGroupExpanded(groupTo: string): boolean {
  return useSyncExternalStore(subscribe, () => !collapsedGroups.has(groupTo), () => true);
}
