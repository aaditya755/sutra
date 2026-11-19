/** Browser-only teaching model. Does not start or mutate real workflows. */
export const DEMO_STEPS = [
  { name: "Charge card", kind: "activity", result: '"receipt-8812"', detail: "An external payment call. The same idempotency key is used if this activity needs another attempt." },
  { name: "Reserve stock", kind: "activity", result: '{"reserved":2}', detail: "Reserve the order's items. Crash here to see the saved payment result survive while this interrupted attempt retries." },
  { name: "Wait for approval", kind: "signal", result: '"approved"', detail: "The workflow waits for an external signal. Send an approval to let this order continue." },
  { name: "Sleep 3 days", kind: "timer", result: '"timer fired"', detail: "A durable timer lives in Postgres. No worker needs to stay busy during these three days. Advance time to continue." },
  { name: "Ship order", kind: "activity", result: '"TRK-5521"', detail: "Shipping runs after approval and the timer. Its result is saved like any other activity." },
] as const;
export type DemoStatus = "pending" | "running" | "waiting" | "retrying" | "saved";
export interface DemoState {
  started: boolean;
  playing: boolean;
  alive: boolean;
  worker: number;
  lease: number;
  progress: number;
  statuses: DemoStatus[];
  attempts: number[];
  journal: { step: number; worker: number; attempt: number }[];
  events: string[];
  crashes: number;
  recovered: number;
}
export type DemoAction = { type: "play" | "tick" | "crash" | "lease" | "replace" | "approve" | "advance" | "reset" };
export function initialDemo(): DemoState {
  return { started: false, playing: false, alive: true, worker: 0, lease: 0, progress: 0, statuses: DEMO_STEPS.map(() => "pending"), attempts: DEMO_STEPS.map(() => 0), journal: [], events: ["Ready. Start the order, then try crashing its worker."], crashes: 0, recovered: 0 };
}
export const activeStep = (s: DemoState) => s.statuses.findIndex((status) => status !== "saved");
const note = (s: DemoState, event: string): DemoState => ({ ...s, events: [event, ...s.events].slice(0, 20) });
function save(s: DemoState, i: number): DemoState {
  const statuses = [...s.statuses]; statuses[i] = "saved";
  const done = statuses.every((status) => status === "saved");
  return note({ ...s, statuses, progress: 0, playing: done ? false : s.playing, journal: [...s.journal, { step: i, worker: s.worker, attempt: s.attempts[i] }] }, done ? "Order completed. All five results are in the journal." : `${DEMO_STEPS[i].name}: result saved to the journal.`);
}
export function demoReducer(s: DemoState, a: DemoAction): DemoState {
  const i = activeStep(s);
  switch (a.type) {
    case "reset": return initialDemo();
    case "play":
      if (!s.alive || i === -1) return s;
      return note({ ...s, started: true, playing: !s.playing }, !s.playing ? "Worker is processing the order." : "Simulation paused. No time passes until you resume.");
    case "tick": {
      if (!s.playing || !s.alive || i === -1 || s.statuses[i] === "waiting") return s;
      if (s.statuses[i] === "pending" || s.statuses[i] === "retrying") {
        const statuses = [...s.statuses]; const attempts = [...s.attempts]; attempts[i] += 1;
        statuses[i] = DEMO_STEPS[i].kind === "activity" ? "running" : "waiting";
        return note({ ...s, statuses, attempts, progress: 0 }, `${DEMO_STEPS[i].name}: ${statuses[i] === "waiting" ? "waiting durably; worker is free" : `attempt ${attempts[i]} started`}.`);
      }
      if (s.progress < 75) return { ...s, progress: s.progress + 25 };
      return save(s, i);
    }
    case "crash": {
      if (!s.playing || !s.alive || i === -1 || s.statuses[i] !== "running") return s;
      const statuses = [...s.statuses]; statuses[i] = "retrying";
      return note({ ...s, statuses, alive: false, lease: 3, progress: 0, crashes: s.crashes + 1 }, `worker-${s.worker + 1} crashed during ${DEMO_STEPS[i].name}. Saved results remain in Postgres.`);
    }
    case "lease":
      if (s.alive || !s.playing || s.lease === 0) return s;
      return s.lease === 1 ? note({ ...s, lease: 0 }, "Lease expired. The interrupted task is available for a replacement worker.") : { ...s, lease: s.lease - 1 };
    case "replace":
      if (s.alive || s.lease !== 0) return s;
      return note({ ...s, alive: true, worker: s.worker + 1, recovered: s.journal.length }, `worker-${s.worker + 2} reads ${s.journal.length} saved results and retries the interrupted activity.`);
    case "approve":
      return s.alive && s.playing && i >= 0 && DEMO_STEPS[i].kind === "signal" && s.statuses[i] === "waiting" ? save(note(s, "Approval signal received and persisted."), i) : s;
    case "advance":
      return s.alive && s.playing && i >= 0 && DEMO_STEPS[i].kind === "timer" && s.statuses[i] === "waiting" ? save(note(s, "Simulated clock advanced three days. The server fires the durable timer."), i) : s;
  }
}
