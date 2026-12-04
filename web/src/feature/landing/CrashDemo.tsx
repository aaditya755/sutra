import { useEffect, useReducer, useRef, type ReactNode } from "react";
import { AnimatePresence, m, useReducedMotion } from "motion/react";
import { Check, Clock3, Database, Mail, Pause, Play, RotateCcw, Server, Skull, Unplug } from "lucide-react";
import { cn } from "@/lib/utils";
import { activeStep, DEMO_STEPS, demoReducer, initialDemo, type DemoState, type DemoStatus } from "./demoMachine";

const TICK_MS = 520;
const STATUS: Record<DemoStatus, { label: string; tone: string }> = {
  pending: { label: "queued", tone: "text-white/40 border-white/10" },
  running: { label: "running", tone: "text-sky-200 border-sky-300/40 bg-sky-300/10" },
  waiting: { label: "waiting", tone: "text-violet-200 border-violet-300/40 bg-violet-300/10" },
  retrying: { label: "needs retry", tone: "text-red-200 border-red-300/40 bg-red-400/10" },
  saved: { label: "saved", tone: "text-thread border-thread/40 bg-thread/10" },
};

/** Where the crash happened, so the status line can tell the whole recovery story. */
interface CrashNote { worker: number; step: number; saved: number }

function statusLine(s: DemoState, crash: CrashNote | null): string {
  const i = activeStep(s);
  const savedNames = (n: number) => DEMO_STEPS.slice(0, n).map((d) => d.name).join(", ");
  if (crash) {
    const head = `worker-${crash.worker + 1} crashed during ${DEMO_STEPS[crash.step].name}`;
    if (!s.alive) return s.lease > 0 ? `${head} · lease expires in ${s.lease}s · saved results are safe in Postgres` : `${head} · lease expired · start a new worker to continue`;
    const tail = crash.saved > 0 ? ` · ${savedNames(crash.saved)} ${crash.saved === 1 ? "was" : "were"} not run again` : "";
    return `${head} · lease expired · worker-${s.worker + 1} continued from step ${crash.step + 1}${tail}`;
  }
  if (!s.started) return "Start the order. While a step is running, crash its worker and watch what survives.";
  if (i === -1) return "Order complete. Every step's result is in the journal.";
  if (!s.playing) return "Paused. Nothing moves until you resume.";
  if (s.statuses[i] === "waiting") return DEMO_STEPS[i].kind === "signal" ? "Waiting for the approve signal. No worker is busy while it waits." : "Sleeping 3 days on a durable timer in Postgres (you can skip ahead).";
  return s.journal.length === 0 ? "Charge card is running. Crash now, or let it save first and crash during Reserve stock." : "Crash the worker now: saved steps stay saved.";
}

/**
 * "Workflow lab": a compact, browser-only simulation of one order. Steps run
 * on a worker, finished results land in the journal, and a crash shows the
 * lease expiring and a new worker continuing from the journal. Never calls
 * the backend. The model lives in demoMachine.ts (unit-tested).
 */
export function CrashDemo() {
  const [s, dispatch] = useReducer(demoReducer, undefined, initialDemo);
  const crash = useRef<CrashNote | null>(null);
  const reduce = useReducedMotion();
  const i = activeStep(s);
  const done = i === -1;
  const waiting = i >= 0 && s.statuses[i] === "waiting";
  const canCrash = s.playing && s.alive && i >= 0 && s.statuses[i] === "running";
  const reruns = s.journal.length - new Set(s.journal.map((j) => j.step)).size;

  useEffect(() => {
    if (!s.playing || !s.alive || done || waiting) return;
    const id = setInterval(() => dispatch({ type: "tick" }), TICK_MS);
    return () => clearInterval(id);
  }, [s.playing, s.alive, done, waiting]);
  useEffect(() => {
    if (s.alive || !s.playing || s.lease === 0) return;
    const id = setInterval(() => dispatch({ type: "lease" }), 800);
    return () => clearInterval(id);
  }, [s.alive, s.playing, s.lease]);

  function doCrash() {
    crash.current = { worker: s.worker, step: i, saved: s.journal.length };
    dispatch({ type: "crash" });
  }
  function reset() {
    crash.current = null;
    dispatch({ type: "reset" });
  }

  // One primary button that always offers the next sensible action.
  const primary: { label: string; icon: ReactNode; onClick: () => void; disabled?: boolean } = done
    ? { label: "Run again", icon: <RotateCcw size={15} />, onClick: reset }
    : !s.alive
      ? s.lease > 0
        ? { label: `Lease expires in ${s.lease}s`, icon: <Clock3 size={15} />, onClick: () => {}, disabled: true }
        : { label: `Start worker-${s.worker + 2}`, icon: <Server size={15} />, onClick: () => dispatch({ type: "replace" }) }
      : waiting && s.playing
        ? DEMO_STEPS[i].kind === "signal"
          ? { label: "Send approve", icon: <Mail size={15} />, onClick: () => dispatch({ type: "approve" }) }
          : { label: "Skip 3 days", icon: <Clock3 size={15} />, onClick: () => dispatch({ type: "advance" }) }
        : { label: !s.started ? "Start order" : s.playing ? "Pause" : "Resume", icon: s.playing ? <Pause size={15} /> : <Play size={15} />, onClick: () => dispatch({ type: "play" }) };

  const workerState = !s.started ? "idle" : !s.alive ? "crashed" : done ? "done" : waiting ? "free" : "busy";

  return (
    <div className="overflow-hidden rounded-3xl border border-white/10 bg-[oklch(0.16_0.035_280)] shadow-[0_30px_80px_-40px_oklch(0.3_0.2_285/60%)]" data-testid="workflow-lab">
      {/* Header: title, buttons, simulation tag */}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3 border-b border-white/8 px-4 py-3 sm:px-5">
        <div className="min-w-0">
          <h3 className="font-display text-base font-semibold text-white">Workflow lab</h3>
          <p className="text-xs text-white/45">order-1042 · 5 steps · runs in your browser</p>
        </div>
        <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
          <LabButton primary onClick={primary.onClick} disabled={primary.disabled}>{primary.icon}{primary.label}</LabButton>
          <LabButton danger onClick={doCrash} disabled={!canCrash}><Unplug size={15} />Crash worker</LabButton>
          <LabButton onClick={reset}><RotateCcw size={15} />Reset</LabButton>
        </div>
        <span className="rounded-full border border-thread/30 px-2.5 py-0.5 text-[11px] text-thread">Simulation</span>
      </div>
      <p className={cn("min-h-10 border-b border-white/8 px-4 py-2.5 text-[13px] leading-5 sm:px-5", !s.alive ? "bg-red-500/[0.06] text-red-100" : crash.current ? "bg-thread/[0.05] text-[oklch(0.92_0.06_80)]" : "text-white/70")} aria-live="polite">
        {statusLine(s, crash.current)}
      </p>

      <div className="grid gap-4 p-4 sm:p-5 lg:grid-cols-[1.05fr_1fr]">
        {/* Left: worker chip + the 5 steps */}
        <div>
          <div className="mb-2.5 flex items-center gap-2 text-xs">
            <span className="text-white/40">Worker</span>
            <AnimatePresence mode="wait" initial={false}>
              <m.span
                key={`${s.worker}-${s.alive}`}
                initial={{ opacity: 0, y: reduce ? 0 : 4 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0 }}
                transition={{ duration: 0.18 }}
                className={cn(
                  "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 font-mono",
                  workerState === "crashed" ? "border-red-300/40 bg-red-400/10 text-red-200 line-through decoration-red-300/60" : workerState === "busy" ? "border-sky-300/40 bg-sky-300/10 text-sky-100" : "border-white/15 text-white/70",
                )}
              >
                {workerState === "crashed" ? <Skull size={12} /> : <Server size={12} />}worker-{s.worker + 1}
                <span className="no-underline">· {workerState}</span>
              </m.span>
            </AnimatePresence>
            {s.crashes > 0 && s.alive && <span className="font-mono text-white/35 line-through">worker-{s.worker}</span>}
          </div>
          <ol className="space-y-1.5" aria-label="Workflow steps">
            {DEMO_STEPS.map((step, k) => {
              const st = s.statuses[k];
              const current = k === i && s.started;
              return (
                <li key={step.name} className={cn("relative flex h-10 items-center gap-3 overflow-hidden rounded-xl border px-3", current ? "border-white/20 bg-white/[0.05]" : "border-white/8 bg-white/[0.02]")}>
                  <span className={cn("flex h-6 w-6 shrink-0 items-center justify-center rounded-full border text-[11px]", st === "saved" ? "border-thread bg-thread text-[oklch(0.22_0.05_60)]" : st === "retrying" ? "border-red-300/60 text-red-200" : "border-white/20 text-white/60")}>
                    {st === "saved" ? <Check size={13} /> : step.kind === "signal" ? <Mail size={12} /> : step.kind === "timer" ? <Clock3 size={12} /> : k + 1}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-sm text-white">
                    {step.name}
                    <span className="ml-2 text-xs text-white/35">{step.kind}{s.attempts[k] > 1 ? ` · attempt ${s.attempts[k]}` : ""}</span>
                  </span>
                  <span className={cn("shrink-0 rounded-full border px-2 py-px text-[11px]", STATUS[st].tone)}>{STATUS[st].label}</span>
                  {st === "running" && (
                    <m.span className="absolute inset-x-0 bottom-0 h-0.5 origin-left bg-sky-300/70" initial={false} animate={{ scaleX: s.progress / 100 }} transition={{ duration: reduce ? 0 : 0.25 }} />
                  )}
                </li>
              );
            })}
          </ol>
        </div>

        {/* Right: the journal */}
        <div className="flex min-h-[15rem] flex-col rounded-2xl border border-thread/20 bg-black/20">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-white/8 px-3.5 py-2.5 text-xs">
            <span className="flex items-center gap-1.5 font-medium text-white"><Database size={14} className="text-thread" />Postgres journal</span>
            <span className="ml-auto flex gap-3 text-white/50">
              <span><b className="font-mono text-thread">{s.journal.length}</b>/5 saved</span>
              <span><b className="font-mono text-white/80">{s.crashes}</b> crashes</span>
              <span>saved steps re-run: <b className="font-mono text-emerald-300">{reruns}</b></span>
            </span>
          </div>
          {s.journal.length === 0 ? (
            <p className="m-auto max-w-xs px-4 py-6 text-center text-xs leading-5 text-white/40">Empty. Each finished step writes one row here: seq, step and result. A crash cannot remove it.</p>
          ) : (
            <ol className="divide-y divide-white/[0.06] px-1.5 py-1 font-mono text-[12px]">
              <AnimatePresence initial={false}>
                {s.journal.map((j) => (
                  <m.li key={j.step} initial={{ opacity: 0, y: reduce ? 0 : 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.2 }} className="flex items-center gap-3 px-2 py-2">
                    <span className="w-5 text-white/35">{j.step + 1}</span>
                    <span className="min-w-0 flex-1 truncate font-sans text-[13px] text-white">{DEMO_STEPS[j.step].name}</span>
                    <span className="truncate text-thread">{DEMO_STEPS[j.step].result}</span>
                    <span className="hidden shrink-0 text-[11px] text-white/35 sm:inline">w{j.worker + 1} · #{j.attempt}</span>
                  </m.li>
                ))}
              </AnimatePresence>
            </ol>
          )}
          <p className="mt-auto border-t border-white/8 px-3.5 py-2 text-[11px] leading-4 text-white/40">
            An interrupted activity can run again, so real activities use an idempotency key. Nothing here calls a server.
          </p>
        </div>
      </div>
    </div>
  );
}

function LabButton({ children, onClick, disabled, primary, danger }: { children: ReactNode; onClick: () => void; disabled?: boolean; primary?: boolean; danger?: boolean }) {
  return (
    <m.button
      type="button"
      onClick={onClick}
      disabled={disabled}
      whileTap={disabled ? undefined : { scale: 0.96 }}
      className={cn(
        "inline-flex h-9 items-center gap-1.5 rounded-xl border px-3.5 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-thread disabled:cursor-not-allowed disabled:opacity-45",
        primary && "border-transparent bg-thread text-[oklch(0.22_0.05_60)] hover:brightness-110",
        danger && "border-red-300/40 bg-red-400/10 text-red-100 hover:bg-red-400/20",
        !primary && !danger && "border-white/15 bg-white/[0.04] text-white hover:bg-white/10",
      )}
    >
      {children}
    </m.button>
  );
}
