import { useSyncExternalStore } from "react";

/**
 * The current time, re-read every `stepMs`. One shared timer per step size
 * for the whole page, so a table of "5m ago" cells costs one interval, not
 * one per cell - and it stops while nothing on the page uses it.
 *
 * Each clock's subscribe function is created once and kept: a new one per
 * render makes React resubscribe on every render, which restarted the timer
 * and changed the time mid-render - an endless update loop.
 */
type Clock = { now: number; subscribe: (onChange: () => void) => () => void; get: () => number };

const clocks = new Map<number, Clock>();

function clock(stepMs: number): Clock {
  const existing = clocks.get(stepMs);
  if (existing) return existing;
  const listeners = new Set<() => void>();
  let timer: ReturnType<typeof setInterval> | undefined;
  const c: Clock = {
    now: Date.now(),
    get: () => c.now,
    subscribe: (onChange) => {
      listeners.add(onChange);
      if (!timer) {
        // Fresh after an idle spell; safe here because subscribe is stable,
        // so this runs once per mount, not once per render.
        c.now = Date.now();
        timer = setInterval(() => {
          c.now = Date.now();
          listeners.forEach((l) => l());
        }, stepMs);
      }
      return () => {
        listeners.delete(onChange);
        if (listeners.size === 0 && timer) {
          clearInterval(timer);
          timer = undefined;
        }
      };
    },
  };
  clocks.set(stepMs, c);
  return c;
}

export function useNow(stepMs = 15_000): number {
  const c = clock(stepMs);
  return useSyncExternalStore(c.subscribe, c.get);
}
