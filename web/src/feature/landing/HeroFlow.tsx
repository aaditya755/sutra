import { useEffect, useRef, useState, type ReactNode } from "react";
import { m } from "motion/react";
import { Cloud, Database, Layers, Pause, Play, Server } from "lucide-react";
import { cn } from "@/lib/utils";
import { LAYOUTS, SERVICES, WORKERS, pct, place, type Anchor, type Box, type FlowLayout } from "./flowGeometry";
import { MOTION_OK, REDUCED, ScrollTrigger, gsap, useGSAP } from "./gsap";

const THREAD = "oklch(0.8 0.15 72)";
const CRASH = "oklch(0.68 0.2 25)";
const BEADS = ["Charge", "approve", "3d timer", "Ship"];
const FINAL_CAPTION = "order-1042 finished. Saved steps never ran again; only the interrupted Ship was retried.";

function useCompact() {
  const query = "(max-width: 639px)";
  const [compact, setCompact] = useState(() => typeof window !== "undefined" && !!window.matchMedia?.(query).matches);
  useEffect(() => {
    const mq = window.matchMedia(query);
    const on = () => setCompact(mq.matches);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);
  return compact;
}

/**
 * The signature hero animation, drawn from the real architecture: your
 * services start work through the Go SDK or HTTP API, the Sutra server (two
 * replicas) commits every state change to Postgres (big payloads to GCS), and
 * a pool of workers long-polls for tasks. One order's saffron thread runs from
 * the service to worker-2; worker-2 crashes, its lease expires, and the thread
 * continues on worker-3 from the last saved step. GSAP: DrawSVG for the
 * thread, MotionPath for the messages, ScrollTrigger to pause off-screen.
 * Phones get a vertical layout; reduced motion shows the finished frame.
 */
export function HeroFlow() {
  const compact = useCompact();
  const L = compact ? LAYOUTS.compact : LAYOUTS.wide;
  const root = useRef<HTMLDivElement>(null);
  const timelines = useRef<gsap.core.Timeline[]>([]);
  const visible = useRef(true);
  const pausedRef = useRef(false);
  const [paused, setPaused] = useState(false);
  const [reduce, setReduce] = useState(false);

  useEffect(() => {
    pausedRef.current = paused;
    const run = !paused && visible.current;
    timelines.current.forEach((tl) => (run ? tl.play() : tl.pause()));
  }, [paused]);

  useGSAP(
    () => {
      const q = gsap.utils.selector(root);
      const one = <T extends Element>(sel: string) => q<T>(sel)[0];
      const svc = q<SVGPathElement>("[data-svc-path]");
      const wrk = q<SVGPathElement>("[data-wrk-path]");
      const pgPath = one<SVGPathElement>("[data-pg-path]");
      const gcsPath = one<SVGPathElement>("[data-gcs-path]");
      const pills = q<HTMLElement>("[data-pill]");
      const dots = q<HTMLElement>("[data-dot]");
      const caption = one<HTMLElement>("[data-caption]");
      const along = (path: SVGPathElement, start = 0, end = 1) => ({ path, align: path, alignOrigin: [0.5, 0.5], start, end });
      const setWorker = (j: number, state: string, status: string) => {
        const card = one<HTMLElement>(`[data-worker="${j}"]`);
        const text = one<HTMLElement>(`[data-wstatus="${j}"]`);
        if (card) card.dataset.state = state;
        if (text) text.textContent = status;
      };
      const setBeads = (n: number) => q<HTMLElement>("[data-bead]").forEach((b, i) => (b.dataset.on = String(i < n)));
      const say = (text: string) => { if (caption) caption.textContent = text; };
      const fill = (pill: HTMLElement | undefined, text: string, tone: "thread" | "crash" | "plain" = "plain") => {
        if (!pill) return;
        pill.textContent = text;
        pill.dataset.tone = tone;
      };

      mm(REDUCED, () => {
        setReduce(true);
        setWorker(0, "polling", "long poll");
        setWorker(1, "dead", "crashed");
        setWorker(2, "busy", "Ship ✓");
        setBeads(4);
        say(FINAL_CAPTION);
        gsap.set(q("[data-thread='svc'], [data-thread='w3']"), { drawSVG: "100%" });
        fill(pills[0], "StartWorkflow order-1042", "thread");
        gsap.set(pills[0], { autoAlpha: 1, motionPath: along(svc[0], 0.5, 0.5) });
        fill(pills[1], "lease expired → retry", "crash");
        gsap.set(pills[1], { autoAlpha: 1, motionPath: along(wrk[2], 0.55, 0.55) });
        return () => setReduce(false);
      });

      mm(MOTION_OK, () => {
        gsap
          .timeline({ defaults: { ease: "power2.out" } })
          .from(q("[data-card]"), { autoAlpha: 0, y: 8, duration: 0.45, stagger: 0.04 })
          .from(q("[data-line]"), { drawSVG: "0%", duration: 0.9, stagger: 0.04, ease: "power1.inOut" }, 0.2);

        const amb = gsap
          .timeline()
          .to(q("[data-flow]"), { strokeDashoffset: 48, duration: 2.2, ease: "none", repeat: -1 }, 0)
          .to(q("[data-poll]"), { autoAlpha: 0.25, duration: 0.9, yoyo: true, repeat: -1, ease: "sine.inOut", stagger: 0.3 }, 0);

        let p = 0;
        let d = 0;
        const tl = gsap.timeline({ repeat: -1, repeatDelay: 1.6, delay: 1.2 });
        const pill = (text: string, path: SVGPathElement, at: number, dur: number, opts: { back?: boolean; tone?: "thread" | "crash" | "plain" } = {}) => {
          const el = pills[p++ % pills.length];
          // Stop short of the cards at both ends so a pill never covers a card's label.
          const [s, e] = opts.back ? [0.8, 0.2] : [0.2, 0.8];
          tl.call(() => fill(el, text, opts.tone), undefined, at)
            .fromTo(el, { autoAlpha: 0, scale: 0.8 }, { autoAlpha: 1, scale: 1, duration: 0.2, immediateRender: false }, at)
            .fromTo(el, { motionPath: along(path, s, s) }, { motionPath: along(path, s, e), duration: dur, ease: "power1.inOut", immediateRender: false }, at)
            .to(el, { autoAlpha: 0, scale: 0.75, duration: 0.18 }, at + dur - 0.12);
        };
        const dot = (path: SVGPathElement | undefined, color: string, at: number, dur = 0.55) => {
          if (!path) return;
          const el = dots[d++ % dots.length];
          tl.set(el, { backgroundColor: color, color }, at)
            .fromTo(el, { autoAlpha: 0 }, { autoAlpha: 1, duration: 0.1, immediateRender: false }, at)
            .fromTo(el, { motionPath: along(path, 0, 0) }, { motionPath: along(path), duration: dur, ease: "power1.in", immediateRender: false }, at)
            .to(el, { autoAlpha: 0, duration: 0.1 }, at + dur - 0.05);
        };
        const flash = (sel: string, at: number) =>
          tl.fromTo(q(sel), { boxShadow: `0 0 0 1px ${THREAD}, 0 0 24px -4px ${THREAD}` }, { boxShadow: "0 0 0 1px transparent, 0 0 0px 0px transparent", duration: 0.9, immediateRender: false }, at);
        const thread = (key: string) => q(`[data-thread='${key}']`);

        // Reset to the start of the story (now, and at the start of every loop).
        const reset = () => {
          setWorker(0, "polling", "long poll");
          setWorker(1, "polling", "long poll");
          setWorker(2, "polling", "long poll");
          setBeads(0);
          say("import-service starts order-1042 through the Go SDK.");
        };
        reset();
        gsap.set(q("[data-thread]"), { drawSVG: "0%", stroke: THREAD });
        tl.call(reset, undefined, 0).set(q("[data-thread]"), { drawSVG: "0%", stroke: THREAD }, 0);

        pill("StartWorkflow order-1042", svc[0], 0, 1.3, { tone: "thread" });
        tl.to(thread("svc"), { drawSVG: "100%", duration: 1.3, ease: "power1.inOut" }, 0);
        flash("[data-replica='0']", 1.3);
        dot(pgPath, THREAD, 1.3);
        tl.call(() => say("A server replica commits the run and its first task to Postgres."), undefined, 1.3);

        tl.call(() => say("worker-2 long-polls and claims the task with a lease."), undefined, 2.1);
        pill("task + lease", wrk[1], 2.1, 1.1, { tone: "thread" });
        tl.to(thread("w2"), { drawSVG: "100%", duration: 1.1, ease: "power1.inOut" }, 2.1)
          .call(() => setWorker(1, "busy", "Charge…"), undefined, 3.2);

        pill("activity Charge ✓", wrk[1], 3.6, 1.0, { back: true });
        flash("[data-replica='1']", 4.6);
        dot(pgPath, THREAD, 4.6);
        dot(gcsPath, "oklch(0.75 0.13 230)", 4.6, 0.8);
        tl.call(() => { setBeads(1); say("The result is saved in the journal. A big receipt goes to GCS."); }, undefined, 5.15);

        pill("signal approve", svc[2], 5.6, 1.1);
        tl.call(() => say("billing sends the signal approve. It is stored, in order, once."), undefined, 5.6);
        dot(pgPath, THREAD, 6.7);
        tl.call(() => setBeads(2), undefined, 7.25);

        pill("timer 3d", pgPath, 7.4, 0.8);
        tl.call(() => say("A 3-day timer waits in Postgres. No worker is held (sped up here)."), undefined, 7.4)
          .call(() => { setBeads(3); setWorker(1, "busy", "Ship…"); }, undefined, 8.2);

        pill("heartbeat", wrk[1], 8.5, 0.9, { back: true });
        tl.call(() => say("worker-2 runs Ship and heartbeats to keep its lease."), undefined, 8.5);

        tl.call(() => { setWorker(1, "dead", "crashed"); say("worker-2 crashes in the middle of Ship."); }, undefined, 9.6)
          .set(thread("w2"), { stroke: CRASH }, 9.6)
          .to(thread("w2"), { drawSVG: "0%", duration: 0.7, ease: "power2.in" }, 10.0);

        pill("lease expired → retry", wrk[2], 10.9, 1.3, { tone: "crash" });
        tl.call(() => say("Its lease expires. The task is retried on worker-3, from the last saved step."), undefined, 10.9)
          .to(thread("w3"), { drawSVG: "100%", duration: 1.3, ease: "power1.inOut" }, 10.9)
          .call(() => setWorker(2, "busy", "Ship · attempt 2"), undefined, 12.2);

        pill("activity Ship ✓", wrk[2], 12.8, 1.0, { back: true });
        flash("[data-replica='0']", 13.8);
        dot(pgPath, THREAD, 13.8);
        tl.call(() => { setBeads(4); setWorker(2, "polling", "Ship ✓"); say(FINAL_CAPTION); }, undefined, 14.35)
          .to({}, { duration: 2.4 }, 14.35);

        timelines.current = [tl, amb];
        const st = ScrollTrigger.create({
          trigger: root.current,
          start: "top bottom",
          end: "bottom top",
          onToggle: (self) => {
            visible.current = self.isActive;
            const run = self.isActive && !pausedRef.current;
            [tl, amb].forEach((x) => (run ? x.play() : x.pause()));
          },
        });
        if (pausedRef.current) [tl, amb].forEach((x) => x.pause());
        return () => {
          st.kill();
          timelines.current = [];
        };
      });

      function mm(query: string, fn: () => void | (() => void)) {
        gsap.matchMedia().add(query, fn);
      }
    },
    { scope: root, dependencies: [compact], revertOnUpdate: true },
  );

  return (
    <div className="relative">
      <div className="relative overflow-hidden rounded-3xl border border-white/10 bg-white/[0.03] p-3 shadow-[0_40px_100px_-40px_oklch(0.3_0.2_285/70%)] backdrop-blur-sm sm:p-5">
        <div className="mb-1 flex items-center gap-2 px-1 text-[11px] text-white/45 sm:text-xs">
          <span className="h-2 w-2 rounded-full bg-thread" />
          <span className="font-mono">order-1042 · one thread</span>
          {!reduce && (
            <m.button
              type="button"
              whileHover={{ scale: 1.04 }}
              whileTap={{ scale: 0.95 }}
              onClick={() => setPaused((v) => !v)}
              aria-pressed={paused}
              className="ml-auto inline-flex items-center gap-1.5 rounded-full border border-white/15 px-2.5 py-1 text-white/70 transition-colors hover:bg-white/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-thread"
            >
              {paused ? <Play className="h-3 w-3" /> : <Pause className="h-3 w-3" />}
              {paused ? "Play" : "Pause"}
              <span className="sr-only"> animation</span>
            </m.button>
          )}
        </div>

        <div ref={root} key={compact ? "c" : "w"}>
          <div className="relative w-full" style={{ aspectRatio: `${L.W} / ${L.H}` }}>
            <Lines L={L} />
            <Label L={L} at={L.servicesLabel}>your services · Go SDK / HTTP</Label>
            <Label L={L} at={L.workersLabel}>worker pool · long poll</Label>
            {L.services.map((b, i) => (
              <Card key={SERVICES[i]} box={b} L={L} title={SERVICES[i]} sub={compact ? undefined : "starts work"} mono />
            ))}
            <ServerBox L={L} compact={compact} />
            <Card box={L.postgres} L={L} lead={<Database className="h-3.5 w-3.5 text-thread" />} title="Postgres" sub="journal · tasks · timers" extra={<Beads />} accent />
            <Card box={L.gcs} L={L} lead={<Cloud className="h-3.5 w-3.5 text-white/55" />} title="GCS" sub="big payloads · archive" />
            {L.workers.map((b, j) => (
              <div
                key={WORKERS[j]}
                data-card
                data-worker={j}
                data-state="polling"
                className="group absolute flex items-center rounded-xl border border-white/12 bg-[oklch(0.2_0.05_280/92%)] px-2 transition-colors duration-300 data-[state=busy]:border-thread/60 data-[state=busy]:bg-[oklch(0.24_0.06_70/40%)] data-[state=dead]:border-red-400/60 data-[state=dead]:bg-red-500/10 sm:px-2.5"
                style={place(b, L)}
              >
                <span className="min-w-0 flex-1 leading-tight">
                  <span className="flex items-center gap-1.5 whitespace-nowrap font-mono text-[10px] font-medium text-white group-data-[state=dead]:line-through group-data-[state=dead]:decoration-red-300/70 sm:text-[12px]">
                    <span data-poll className="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-300 group-data-[state=busy]:bg-thread group-data-[state=dead]:bg-red-400" />
                    {WORKERS[j]}
                    <Server className="ml-auto hidden h-3.5 w-3.5 text-white/35 sm:inline" />
                  </span>
                  <span data-wstatus={j} className="mt-0.5 block truncate text-[9px] text-white/50 group-data-[state=busy]:text-thread group-data-[state=dead]:text-red-300 sm:text-[10.5px]">long poll</span>
                </span>
              </div>
            ))}

            {Array.from({ length: 3 }, (_, i) => (
              <span
                key={`p${i}`}
                data-pill
                className="pointer-events-none invisible absolute left-0 top-0 z-10 whitespace-nowrap rounded-full border px-2 py-0.5 font-mono text-[9px] shadow-[0_6px_20px_-6px_black] data-[tone=crash]:border-red-300/50 data-[tone=crash]:bg-[oklch(0.3_0.1_25)] data-[tone=crash]:text-red-100 data-[tone=plain]:border-white/20 data-[tone=plain]:bg-[oklch(0.18_0.05_280)] data-[tone=plain]:text-white data-[tone=thread]:border-thread/60 data-[tone=thread]:bg-[oklch(0.3_0.08_70)] data-[tone=thread]:text-[oklch(0.95_0.05_85)] sm:text-[10.5px]"
              />
            ))}
            {Array.from({ length: 4 }, (_, i) => (
              <span key={`d${i}`} data-dot className="pointer-events-none invisible absolute left-0 top-0 z-10 h-2 w-2 rounded-full shadow-[0_0_10px_2px_currentColor] sm:h-2.5 sm:w-2.5" />
            ))}
          </div>
          <p data-caption aria-live="off" className="mt-3 flex min-h-11 items-center justify-center rounded-xl border border-white/8 bg-black/20 px-3 py-2 text-center text-xs leading-5 text-white/75 sm:text-sm">
            {FINAL_CAPTION}
          </p>
        </div>
      </div>
    </div>
  );
}

function Lines({ L }: { L: FlowLayout }) {
  const base: { d: string; attr: Record<string, string> }[] = [
    ...L.svcPaths.map((d) => ({ d, attr: { "data-svc-path": "" } })),
    ...L.wrkPaths.map((d) => ({ d, attr: { "data-wrk-path": "" } })),
    { d: L.toPostgres, attr: { "data-pg-path": "" } },
    { d: L.toGcs, attr: { "data-gcs-path": "" } },
  ];
  const threads = [
    { key: "svc", d: L.svcPaths[0] },
    { key: "w2", d: L.wrkPaths[1] },
    { key: "w3", d: L.wrkPaths[2] },
  ];
  return (
    <svg
      viewBox={`0 0 ${L.W} ${L.H}`}
      className="absolute inset-0 h-full w-full overflow-visible"
      role="img"
      aria-label="Your services start workflows on the Sutra server, which runs as two replicas and keeps journal, tasks and timers in Postgres and big payloads in GCS. Three workers long-poll for tasks. worker-2 crashes; its lease expires and worker-3 continues from the last saved step."
    >
      <defs>
        <filter id="sutra-glow" x="-20%" y="-50%" width="140%" height="200%">
          <feGaussianBlur stdDeviation="3" result="b" />
          <feMerge>
            <feMergeNode in="b" />
            <feMergeNode in="SourceGraphic" />
          </feMerge>
        </filter>
      </defs>
      {base.map((p, i) => (
        <g key={i}>
          <path d={p.d} data-line {...p.attr} fill="none" stroke="oklch(0.75 0.06 285 / 40%)" strokeWidth="1.5" strokeLinecap="round" />
          <path d={p.d} data-flow fill="none" stroke="oklch(1 0 0 / 22%)" strokeWidth="1.2" strokeDasharray="2 10" strokeLinecap="round" />
        </g>
      ))}
      {threads.map((t) => (
        <path key={t.key} d={t.d} data-thread={t.key} fill="none" stroke={THREAD} strokeWidth="3" strokeLinecap="round" filter="url(#sutra-glow)" style={{ strokeDasharray: "0 9999" }} />
      ))}
    </svg>
  );
}

function Label({ L, at, children }: { L: FlowLayout; at: Anchor; children: string }) {
  const shift = at.align === "left" ? "" : at.align === "right" ? "-translate-x-full" : "-translate-x-1/2";
  return (
    <span
      data-card
      className={cn("absolute -translate-y-1/2 whitespace-nowrap text-[9.5px] uppercase tracking-[0.12em] text-white/40 sm:text-[10.5px]", shift)}
      style={{ left: pct(at.x, L.W), top: pct(at.y, L.H) }}
    >
      {children}
    </span>
  );
}

function Card({ box, L, icon, lead, title, sub, extra, mono, accent }: { box: Box; L: FlowLayout; icon?: ReactNode; lead?: ReactNode; title: string; sub?: string; extra?: ReactNode; mono?: boolean; accent?: boolean }) {
  return (
    <div data-card className={cn("absolute flex items-center gap-2 rounded-xl border bg-[oklch(0.2_0.05_280/92%)] px-2 sm:gap-2.5 sm:px-3", accent ? "border-thread/30" : "border-white/12")} style={place(box, L)}>
      {icon && <span className={cn("hidden h-8 w-8 shrink-0 items-center justify-center rounded-lg sm:flex", accent ? "bg-thread/12 text-thread" : "bg-white/[0.06] text-white/70")}>{icon}</span>}
      <span className="min-w-0 flex-1 leading-tight">
        <span className={cn("flex items-center gap-1.5 truncate text-[10px] font-medium text-white sm:text-[12px]", mono && "font-mono")}>{lead && <span className="hidden shrink-0 sm:inline">{lead}</span>}{title}</span>
        {sub && <span className="mt-0.5 block truncate text-[9px] text-white/50 sm:text-[10.5px]">{sub}</span>}
        {extra}
      </span>
    </div>
  );
}

function Beads() {
  return (
    <span className="mt-1 flex items-center gap-1" aria-hidden>
      {BEADS.map((b) => (
        <span key={b} data-bead data-on="true" title={b} className="h-2 w-2 rounded-full border border-thread/50 bg-transparent transition-colors duration-300 data-[on=true]:bg-thread data-[on=true]:shadow-[0_0_6px_oklch(0.8_0.15_72)] sm:h-2.5 sm:w-2.5" />
      ))}
    </span>
  );
}

function ServerBox({ L, compact }: { L: FlowLayout; compact: boolean }) {
  return (
    <>
      <div data-card className="absolute rounded-2xl border border-thread/25 bg-[oklch(0.18_0.06_280/90%)] shadow-[0_0_40px_-10px_oklch(0.6_0.18_285/60%)]" style={place(L.server, L)}>
        <span className={cn("absolute inset-x-2.5 flex items-center gap-1.5 whitespace-nowrap text-[10px] font-semibold text-white sm:inset-x-3 sm:text-[12px]", compact ? "top-1.5" : "top-2.5")}>
          <Layers className="h-3.5 w-3.5 shrink-0 text-thread" /> Sutra server
          <span className="ml-auto font-normal text-white/45">×2</span>
        </span>
      </div>
      {L.replicas.map((r, i) => (
        <div key={i} data-card data-replica={i} className="absolute flex items-center justify-between rounded-lg border border-white/10 bg-white/[0.05] px-2 font-mono text-[9px] text-white/75 sm:text-[11px]" style={place(r, L)}>
          <span>sutra-{i + 1}</span>
          <span className="h-1.5 w-1.5 rounded-full bg-emerald-300" />
        </div>
      ))}
    </>
  );
}
