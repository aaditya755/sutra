import { useEffect, useRef, useState } from "react";
import gsap from "gsap";
import { useGSAP } from "@gsap/react";
import { AnimatePresence, m, useReducedMotion } from "motion/react";
import { ArrowRight, Braces, Cloud, Database, Fingerprint, Layers, Monitor, Pause, Play, RotateCcw, Server, ShieldCheck, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";

gsap.registerPlugin(useGSAP);
type NodeId = "service" | "server" | "workers" | "console" | "postgres" | "gcs";
const NODES: { id: NodeId; title: string; subtitle: string; icon: LucideIcon; role: string; body: string; facts: string[] }[] = [
  { id: "service", title: "Your service", subtitle: "Go SDK / HTTP API", icon: Braces, role: "The beginning of the thread", body: "Your application starts workflows, sends signals and reads results. Stable workflow IDs make start requests safe to retry. API keys scope access to a namespace.", facts: ["Start · signal · cancel", "Namespace-scoped keys", "Input and workflow ID"] },
  { id: "server", title: "Sutra server", subtitle: "One Go binary · replicas", icon: Layers, role: "Coordination, without holding your work in memory", body: "Stateless server replicas authenticate requests, match long-polling workers to tasks and commit state changes. Timer, scheduler, lease-reaper and archiver loops run here too.", facts: ["API + task matcher", "Timers + schedules", "Lease reaper + archiver", "Embedded UI + /metrics"] },
  { id: "workers", title: "Your workers", subtitle: "Workflow + activity code", icon: Server, role: "The place your business logic runs", body: "Go SDK workers pull tasks from queues and execute your code. Each claim has a lease and fencing token. After a crash, a replacement can replay saved results and retry unfinished work.", facts: ["Long-poll queues", "Heartbeat leases", "Stale results rejected"] },
  { id: "console", title: "Console & metrics", subtitle: "Visibility + operations", icon: Monitor, role: "See and operate the thread", body: "The console reads the same API to show workflows, journals, schedules and queue limits. Prometheus scrapes the server's metrics endpoint. Neither is a separate source of workflow state.", facts: ["Timeline + saved state", "Signals + operations", "Prometheus /metrics"] },
  { id: "postgres", title: "Postgres", subtitle: "The source of truth", icon: Database, role: "The memory that survives a restart", body: "Runs, step results, tasks, leases, signals and timers live here. State transitions commit as transactions. Server replicas can restart because the workflow's durable progress is in Postgres.", facts: ["Step journal + results", "Queues + fencing tokens", "Signals + durable timers"] },
  { id: "gcs", title: "GCS", subtitle: "Large payloads + archive", icon: Cloud, role: "Large data, small database records", body: "Large inputs and results are stored in Google Cloud Storage, with pointers in Postgres. The retention archiver also copies old runs here before removing them from the active database.", facts: ["Large input / result blobs", "Retention archives", "References in Postgres"] },
];
const FLOWS: { name: string; icon: LucideIcon; route: NodeId[]; edges: string[]; captions: string[] }[] = [
  { name: "Run a task", icon: ArrowRight, route: ["service", "server", "postgres", "workers", "postgres"], edges: ["request", "state", "poll"], captions: ["Your service sends a workflow ID and input.", "A server replica validates the key and accepts the request.", "The run and its pending task are committed to Postgres.", "A polling worker claims a task, executes it and returns the result through the server.", "The result is committed to the journal. The next task can continue."] },
  { name: "Recover a crash", icon: RotateCcw, route: ["workers", "server", "postgres", "workers"], edges: ["poll", "state"], captions: ["A worker disappears before its current result is saved.", "The server's lease reaper notices the expired lease and makes work available again.", "Saved results remain in the journal. The task gets a new lease and token.", "A replacement worker reads history through the API and retries unfinished work. Stale results cannot overwrite it."] },
  { name: "Store a large payload", icon: Cloud, route: ["service", "server", "gcs", "postgres"], edges: ["request", "payload", "state"], captions: ["Your service supplies a large input or a worker returns a large result.", "Sutra's payload layer handles the large value.", "The blob is uploaded to the configured GCS bucket.", "Postgres stores its reference alongside the workflow state."] },
];
// A hop can include several API legs: workers never access Postgres directly.
const HOP_EDGES = [[[], ["request"], ["state"], ["poll"], ["poll", "state"]], [[], ["poll"], ["state"], ["state", "poll"]], [[], ["request"], ["payload"], ["state"]]];
const HOP_TITLES = [["Start an order", "Accept the request", "Commit the task", "Execute the activity", "Save the result"], ["Lose the worker", "Expire the lease", "Preserve the journal", "Replay and retry"], ["Receive the input", "Resolve the payload", "Upload the blob", "Commit the reference"]];
const EDGES = [{ id: "request", d: "M210 120 H365", label: "Start / signal", x: 285, y: 103 }, { id: "poll", d: "M700 120 H545", label: "Poll / complete", x: 621, y: 103 }, { id: "state", d: "M455 175 V300", label: "Transactions", x: 515, y: 243 }, { id: "payload", d: "M545 150 C650 150 790 220 790 300", label: "Blob I/O", x: 733, y: 236 }, { id: "observe", d: "M120 300 V225 Q120 210 140 210 H340 Q365 210 365 175", label: "API / metrics", x: 222, y: 232 }];

export function Architecture() {
  const [flow, setFlow] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [hop, setHop] = useState(0);
  const [selected, setSelected] = useState<NodeId>("service");
  const scope = useRef<HTMLDivElement>(null);
  const reduce = useReducedMotion();
  const current = FLOWS[flow];
  const activeEdges = HOP_EDGES[flow][hop];
  useEffect(() => {
    if (!playing) return;
    const id = setTimeout(() => {
      if (hop === current.route.length - 1) { setPlaying(false); return; }
      setHop(hop + 1); setSelected(current.route[hop + 1]);
    }, 2600);
    return () => clearTimeout(id);
  }, [playing, hop, current]);
  const node = NODES.find((item) => item.id === selected)!;
  useGSAP(() => {
    const paths = scope.current?.querySelectorAll<SVGPathElement>(".trace-path");
    if (!paths?.length) return;
    if (reduce) { gsap.set(paths, { strokeDashoffset: 0 }); return; }
    const timeline = gsap.timeline({ defaults: { duration: .8, ease: "power2.inOut" } });
    timeline.fromTo(paths, { strokeDashoffset: 1 }, { strokeDashoffset: 0, stagger: .35 }, 0);
    paths.forEach((path, i) => {
      const packet = path.parentElement?.querySelector(".architecture-packet");
      if (!packet) return;
      const progress = { value: 0 };
      const length = path.getTotalLength();
      timeline.to(progress, { value: 1, duration: 1.4, ease: "none", onUpdate: () => {
        const point = path.getPointAtLength(length * progress.value);
        gsap.set(packet, { attr: { cx: point.x, cy: point.y }, opacity: progress.value > .98 ? 0 : 1 });
      } }, i * .35);
    });
  }, { scope, dependencies: [flow, hop, reduce], revertOnUpdate: true });
  function chooseFlow(index: number) { setPlaying(false); setFlow(index); setHop(0); setSelected(FLOWS[index].route[0]); }
  function goTo(index: number) { setPlaying(false); setHop(index); setSelected(current.route[index]); }
  function nextHop() { setPlaying(false); const next = (hop + 1) % current.route.length; setHop(next); setSelected(current.route[next]); }
  return (
    <section id="architecture" className="landing-section scroll-mt-20">
      <div className="section-intro"><div><p className="section-kicker">Inside the thread</p><h2>A small system.<br />A clear place for everything.</h2></div><p>Click a component to look inside. Then trace a task, a recovery or a large payload through the actual architecture.</p></div>
      <div className="architecture-shell" ref={scope}>
        <div className="architecture-toolbar"><span className="inline-flex items-center gap-2 text-sm text-white/60"><Fingerprint size={16} className="text-thread" />Explore the architecture</span><div className="lab-segments" role="group" aria-label="Architecture flow">{FLOWS.map((item, i) => <button key={item.name} aria-pressed={flow === i} onClick={() => chooseFlow(i)}><item.icon size={14} />{item.name}</button>)}</div></div>
        <div className="architecture-body">
          <div className="architecture-map">
            <div className="architecture-map-label"><span className="live-dot" />Self-hosted in your infrastructure<span className="ml-auto">Click to inspect</span></div><div className="architecture-flow-summary"><strong>{HOP_TITLES[flow][hop]}</strong><span>{flow === 0 ? "Request → queue → execution → saved result" : flow === 1 ? "Failure → lease expiry → replay → retry" : "Large value → blob storage → durable reference"}</span></div>
            <div className="architecture-board">
              <svg viewBox="0 0 910 440" className="architecture-wires" aria-hidden>{EDGES.map((edge) => <g key={edge.id}><path d={edge.d} fill="none" stroke="white" strokeOpacity=".12" strokeWidth="1.5" />{activeEdges.includes(edge.id) && <path key={`${edge.id}-${flow}-${hop}`} className="trace-path" d={edge.d} pathLength="1" fill="none" stroke="var(--thread)" strokeWidth="2.5" strokeDasharray="1" />}{activeEdges.includes(edge.id) && !reduce && <circle className="architecture-packet" r="5" fill="#fff0cf" opacity="0" />}<text x={edge.x} y={edge.y} textAnchor="middle" fill={activeEdges.includes(edge.id) ? "#f2bd69" : "#8c8b9f"} fontSize="11">{edge.label}</text></g>)}</svg>
              {NODES.map((item) => <button type="button" key={item.id} data-node={item.id} aria-pressed={selected === item.id} onClick={() => setSelected(item.id)} className={cn("architecture-node", selected === item.id && "is-selected", current.route[hop] === item.id && "is-current", current.route.includes(item.id) && "in-path")}><span className="architecture-node-icon"><item.icon size={24} /></span><span className="architecture-node-role">{["service", "workers"].includes(item.id) ? "Your application" : item.id === "postgres" ? "Durable state" : item.id === "server" ? "Coordination" : item.id === "gcs" ? "Blob storage" : "Operations"}</span><strong>{item.title}</strong><span>{item.subtitle}</span>{selected === item.id && <span className="node-selected-mark" aria-hidden />}</button>)}
            </div>
            <div className="architecture-hop-list" aria-label="Flow steps">{current.route.map((_, i) => <button key={i} aria-pressed={hop === i} onClick={() => goTo(i)}><span>{i + 1}</span>{HOP_TITLES[flow][i]}</button>)}</div>
            <div className="architecture-trace"><span className="trace-count">{hop + 1}<span>/{current.route.length}</span></span><p aria-live="polite">{current.captions[hop]}</p><button className="lab-button" aria-pressed={playing} onClick={() => { if (!playing && hop === current.route.length - 1) { setHop(0); setSelected(current.route[0]); } setPlaying(!playing); }}>{playing ? <Pause size={14} /> : <Play size={14} />}{playing ? "Pause tour" : "Play flow"}</button><button className="lab-button primary" onClick={nextHop}>{hop === current.route.length - 1 ? "Trace again" : "Next hop"}<ArrowRight size={15} /></button></div>
          </div>
          <aside className="architecture-inspector" aria-label="Selected component details">
            <AnimatePresence mode="wait" initial={false}><m.div key={node.id} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: .15 }}><node.icon size={32} className="text-thread" /><p className="mt-7 text-xs text-white/40">Component details</p><h3>{node.title}</h3><p className="mt-2 text-sm font-medium text-thread">{node.role}</p><p className="mt-4 text-sm leading-7 text-white/60">{node.body}</p><ul className="mt-6 space-y-3">{node.facts.map((fact) => <li key={fact} className="flex gap-2 text-xs text-white/70"><ShieldCheck size={14} className="shrink-0 text-thread/70" />{fact}</li>)}</ul></m.div></AnimatePresence>
          </aside>
        </div>
        <div className="architecture-footnote"><Database size={15} /><span>Postgres holds workflow state. Workers exchange tasks through the server; they do not access Postgres directly. GCS holds blobs and archives.</span></div>
      </div>
    </section>
  );
}
