/** Cursor trail saved on the Workflows history entry for return navigation. */
export interface WorkflowPaging {
  key: string;
  page: number;
  cursors: string[];
  count?: { count: number; capped?: boolean };
}

export function restoreWorkflowPaging(state: unknown, key: string): WorkflowPaging {
  const fallback: WorkflowPaging = { key, page: 0, cursors: [""] };
  if (!state || typeof state !== "object" || !("workflowsPaging" in state)) return fallback;
  const p = state.workflowsPaging;
  if (!p || typeof p !== "object" || !("key" in p) || p.key !== key || !("page" in p) || !Number.isSafeInteger(p.page) || (p.page as number) < 0 || !("cursors" in p) || !Array.isArray(p.cursors)) return fallback;
  const cursors = p.cursors as unknown[];
  if (cursors.length <= (p.page as number) || cursors[0] !== "" || !cursors.every(c => typeof c === "string")) return fallback;
  const count = "count" in p && p.count && typeof p.count === "object" && "count" in p.count && typeof p.count.count === "number" ? p.count as WorkflowPaging["count"] : undefined;
  return { key, page: p.page as number, cursors: cursors as string[], count };
}

export interface WorkflowListReturn {
  to: string;
  paging: WorkflowPaging;
}

export function getWorkflowListReturn(state: unknown): WorkflowListReturn | null {
  if (!state || typeof state !== "object" || !("workflowListReturn" in state)) return null;
  const value = state.workflowListReturn;
  if (!value || typeof value !== "object" || !("to" in value) || typeof value.to !== "string" || !/^\/console\/workflows(?:\?|$)/.test(value.to) || !("paging" in value)) return null;
  const paging = value.paging;
  if (!paging || typeof paging !== "object" || !("key" in paging) || typeof paging.key !== "string") return null;
  return { to: value.to, paging: restoreWorkflowPaging({ workflowsPaging: paging }, paging.key) };
}
