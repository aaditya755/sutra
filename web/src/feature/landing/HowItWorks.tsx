import { useRef, useState } from "react";
import { m } from "motion/react";
import { cn } from "@/lib/utils";
import { SectionTitle } from "./Reveal";
import { ScrollTrigger, useGSAP } from "./gsap";

/**
 * Four steps, all visible at once. The code lines are real: sdk/client.go
 * (StartWorkflow), internal/api/api.go (poll route), internal/store/tasks.go
 * (claim + fencing queries), migrations/0001_init.sql (steps table) and
 * internal/reaper. A small diagram highlights the part the step in view is about.
 */
const STEPS = [
  {
    title: "Start once",
    body: "Your service calls StartWorkflow with a workflow ID. Only one run per ID can be open, and a retried call with the same RequestID gets the same run back. The run and its first task are saved in one Postgres transaction.",
    code: ['c.StartWorkflow(ctx, sutra.StartOptions{ID: "order-1042", Queue: "orders"},', '    "OrderWorkflow", order)'],
  },
  {
    title: "Workers pull",
    body: "Workers long-poll their task queue; the server never pushes. A task is claimed with SKIP LOCKED, so two workers never get the same one, and the claim comes with a fresh lease token.",
    code: ["POST /api/v1/namespaces/{ns}/queues/{queue}/workflow-tasks/poll", "UPDATE tasks SET lease_token = gen_random_uuid() … FOR UPDATE SKIP LOCKED"],
  },
  {
    title: "Every step is saved",
    body: "Each finished activity, timer and signal becomes a row in the steps journal. When workflow code runs again it gets the saved results back instead of repeating the work. Heartbeats keep the lease of a long activity alive.",
    code: ["steps(run_id, seq, kind, name, status, output)"],
  },
  {
    title: "Crash → continue",
    body: "If a worker dies, its heartbeats stop and the lease expires. The reaper (every second) frees the task and another worker retries it. A late result from the old worker fails the lease-token check and is rejected; completed steps never run again.",
    code: ["WHERE id = $1 AND ns = $2 AND lease_token = $3 FOR UPDATE", "-- no row → LEASE_LOST, result dropped"],
  },
];

export function HowItWorks() {
  const root = useRef<HTMLElement>(null);
  const [active, setActive] = useState(0);

  useGSAP(
    () => {
      // Follow the step nearest the middle of the screen (not motion, so it runs with reduced motion too).
      const triggers = gsap_steps(root.current).map((el, i) =>
        ScrollTrigger.create({ trigger: el, start: "top 62%", end: "bottom 62%", onToggle: (self) => self.isActive && setActive(i) }),
      );
      return () => triggers.forEach((t) => t.kill());
    },
    { scope: root },
  );

  return (
    <section id="how" ref={root} className="relative mx-auto max-w-6xl scroll-mt-20 px-5 py-16 sm:px-8">
      <SectionTitle eyebrow="How it works" title="Four steps hold the thread" sub="What actually happens to an order, with the lines of code and SQL that do it." />
      <div className="mt-8 grid gap-6 lg:grid-cols-[1fr_340px] lg:gap-10">
        <div className="mx-auto w-full max-w-sm lg:sticky lg:top-24 lg:order-2 lg:max-w-none lg:self-start">
          <Diagram step={active} />
        </div>
        <ol className="space-y-2.5 lg:order-1">
          {STEPS.map((s, i) => (
            <li
              key={s.title}
              data-how-step
              data-reveal
              className={cn("rounded-2xl border px-4 py-3.5 transition-colors duration-300 sm:px-5", active === i ? "border-thread/40 bg-thread/[0.05]" : "border-white/10 bg-white/[0.02]")}
            >
              <div className="flex items-baseline gap-3">
                <span className={cn("font-mono text-sm", active === i ? "text-thread" : "text-white/35")}>0{i + 1}</span>
                <h3 className="font-display text-base font-semibold text-white sm:text-lg">{s.title}</h3>
              </div>
              <p className="mt-1.5 text-[13.5px] leading-6 text-white/60">{s.body}</p>
              <pre className="mt-2.5 overflow-x-auto rounded-lg border border-white/8 bg-black/30 px-3 py-1.5 font-mono text-[11.5px] leading-5 text-[oklch(0.88_0.07_80)]">
                {s.code.join("\n")}
              </pre>
            </li>
          ))}
        </ol>
      </div>
    </section>
  );
}

function gsap_steps(root: HTMLElement | null) {
  return root ? Array.from(root.querySelectorAll<HTMLElement>("[data-how-step]")) : [];
}

const THREAD = "oklch(0.8 0.15 72)";
const DIM = "oklch(1 0 0 / 14%)";
const CRASH = "oklch(0.7 0.19 25)";

/** service -> Sutra/Postgres -> workers. Highlights follow the step in view. */
function Diagram({ step }: { step: number }) {
  const on = (...steps: number[]) => steps.includes(step);
  const box = (x: number, y: number, w: number, h: number, lit: boolean, label: string, sub: string, tone?: "crash") => (
    <g>
      <m.rect x={x} y={y} width={w} height={h} rx="10" initial={false} animate={{ stroke: tone === "crash" ? CRASH : lit ? THREAD : DIM, fill: tone === "crash" ? "oklch(0.3 0.1 25 / 30%)" : lit ? "oklch(0.8 0.15 72 / 10%)" : "oklch(1 0 0 / 3%)" }} transition={{ duration: 0.3 }} strokeWidth="1.5" />
      <text x={x + w / 2} y={y + h / 2 - 2} textAnchor="middle" fontSize="12" fill="white" fontWeight="600" style={{ textDecoration: tone === "crash" ? "line-through" : undefined }}>{label}</text>
      <text x={x + w / 2} y={y + h / 2 + 13} textAnchor="middle" fontSize="9.5" fill="oklch(1 0 0 / 50%)">{sub}</text>
    </g>
  );
  const edge = (d: string, lit: boolean, tone?: "crash") => (
    <m.path d={d} fill="none" strokeWidth="2" strokeLinecap="round" initial={false} animate={{ stroke: tone === "crash" ? CRASH : lit ? THREAD : DIM }} transition={{ duration: 0.3 }} />
  );
  const captions = ["StartWorkflow → run + task in one transaction", "worker-1 long-polls and leases the task", "results land in the steps journal", "lease expires → worker-2 retries; old result rejected"];
  return (
    <figure className="rounded-2xl border border-white/10 bg-white/[0.03] p-3">
      <svg viewBox="0 0 320 200" className="h-auto w-full" role="img" aria-label={`Diagram: ${captions[step]}`}>
        {edge("M78 100 H118", on(0))}
        {edge("M202 86 C230 86 232 48 248 48", on(1, 2))}
        {edge("M202 114 C230 114 232 152 248 152", on(3))}
        {box(6, 76, 72, 48, on(0), "service", "Go SDK / HTTP")}
        <m.rect x="118" y="44" width="84" height="112" rx="10" strokeWidth="1.5" initial={false} animate={{ stroke: on(0, 1, 3) ? THREAD : DIM, fill: on(0, 1, 3) ? "oklch(0.8 0.15 72 / 8%)" : "oklch(1 0 0 / 3%)" }} transition={{ duration: 0.3 }} />
        <text x="160" y="64" textAnchor="middle" fontSize="12" fill="white" fontWeight="600">Sutra</text>
        <text x="160" y="78" textAnchor="middle" fontSize="9.5" fill="oklch(1 0 0 / 50%)">server ×2</text>
        {/* Postgres journal inside the server column */}
        <rect x="128" y="96" width="64" height="48" rx="6" fill="oklch(0 0 0 / 30%)" stroke={on(0, 2) ? THREAD : DIM} />
        <text x="160" y="112" textAnchor="middle" fontSize="9" fill="oklch(1 0 0 / 75%)">Postgres</text>
        {[0, 1, 2].map((k) => (
          <m.circle key={k} cx={146 + k * 14} cy="128" r="3.6" initial={false} animate={{ fill: step >= 2 && (k < 2 || step === 3) ? THREAD : "oklch(1 0 0 / 15%)" }} transition={{ duration: 0.3, delay: k * 0.08 }} />
        ))}
        {box(248, 24, 66, 48, on(1, 2), "worker-1", step === 3 ? "lease expired" : "leased", step === 3 ? "crash" : undefined)}
        {box(248, 128, 66, 48, on(3), "worker-2", step === 3 ? "retries step" : "long poll")}
      </svg>
      <figcaption className="px-1 pt-1 text-center text-xs text-white/55">
        <span className="font-mono text-thread">0{step + 1}</span> · {captions[step]}
      </figcaption>
    </figure>
  );
}
