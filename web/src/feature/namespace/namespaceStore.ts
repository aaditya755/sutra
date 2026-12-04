import { useEffect, useSyncExternalStore } from "react";
import { useQuery } from "@tanstack/react-query";
import { STORAGE_KEYS } from "../../constants/api";
import { api } from "../../services/api";
import { useAuth } from "../auth/authStore";
import type { Namespace } from "../../types/sutra.types";

/**
 * The namespace the console is looking at. A key bound to one namespace is
 * fixed to it; a key with namespace "*" can switch, and the choice is kept in
 * localStorage.
 */
const listeners = new Set<() => void>();
function read(): string {
  try {
    return localStorage.getItem(STORAGE_KEYS.namespace) ?? "";
  } catch {
    return "";
  }
}
let selected = read();

function subscribe(l: () => void) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

export function setNamespace(ns: string) {
  if (ns === selected) return;
  selected = ns;
  try {
    localStorage.setItem(STORAGE_KEYS.namespace, ns);
  } catch {
    /* storage disabled: still applies for this tab */
  }
  listeners.forEach((l) => l());
}

export const namespaceKeys = { list: ["namespaces"] as const };

export function useNamespaces(enabled = true) {
  return useQuery({
    queryKey: namespaceKeys.list,
    queryFn: () => api.get<{ namespaces: Namespace[] }>("/namespaces"),
    select: (d) => [...(d.namespaces ?? [])].sort((a, b) => a.name.localeCompare(b.name)),
    enabled,
    staleTime: 60_000,
    refetchInterval: (query) => query.state.data?.namespaces?.some((ns) => ns.deleting && !ns.deletion_error) ? 2_000 : false,
  });
}

/** True when this key may switch between namespaces. */
export function useCanSwitchNamespace(): boolean {
  const { who } = useAuth();
  return who?.namespace === "*";
}

/**
 * The active namespace. For a "*" key it is the stored choice, else "default"
 * when it exists, else the first one listed.
 */
export function useNamespace(): string {
  const { who } = useAuth();
  const stored = useSyncExternalStore(subscribe, () => selected, () => selected);
  const multi = who?.namespace === "*";
  const list = useNamespaces(multi);
  const names = list.data?.map((n) => n.name) ?? [];
  const fallback = names.includes("default") ? "default" : (names[0] ?? "default");
  const valid = stored && (names.length === 0 || names.includes(stored));
  const current = !who ? "" : !multi ? who.namespace : valid ? stored : fallback;

  useEffect(() => {
    if (multi && list.isSuccess && !valid && fallback) setNamespace(fallback);
  }, [multi, list.isSuccess, valid, fallback]);

  return current;
}
