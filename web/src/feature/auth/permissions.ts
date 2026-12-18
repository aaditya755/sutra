import { useAuth } from "./authStore";
import type { Role, WhoAmI } from "../../types/sutra.types";

/**
 * Things a user can do in the console. Roles (from sdk/api/types.go):
 * admin = everything in its namespace; client = start/signal/cancel/terminate/read and schedules;
 * worker = the worker API and reads. This is a UI hint only - the server
 * checks every request.
 */
export type Action =
  | "workflows.start"
  | "workflows.signal"
  | "workflows.operate" // cancel, terminate
  | "workflows.retry" // retry a blocked run now (admin)
  | "schedules.manage"
  | "queues.manage"
  | "settings.manage"
  | "workflows.bulk"; // bulk cancel / terminate / signal (admin)

const ROLE_ACTIONS: Record<Role, readonly Action[]> = {
  admin: ["workflows.start", "workflows.signal", "workflows.operate", "workflows.retry", "workflows.bulk", "schedules.manage", "queues.manage", "settings.manage"],
  client: ["workflows.start", "workflows.signal", "workflows.operate", "schedules.manage"],
  worker: [],
  reader: [],
  viewer: [],
};

export function allows(who: WhoAmI | null, action: Action): boolean {
  if (!who) return false;
  return (ROLE_ACTIONS[who.role] ?? []).includes(action);
}

export function useAccess(action: Action): boolean {
  return allows(useAuth().who, action);
}

/** Pages only some roles may open. */
const pageRules: [RegExp, Action][] = [
  [/^\/console\/settings(\/|$)/, "settings.manage"],
  [/^\/console\/schedules\/(new|[^/]+\/edit)$/, "schedules.manage"],
];
export function pageAccess(path: string): Action | undefined {
  return pageRules.find(([pattern]) => pattern.test(path))?.[1];
}
