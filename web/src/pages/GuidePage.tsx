import { Link } from "react-router-dom";
import { ArrowLeft, ArrowRight, BookOpen, HeartPulse, Search, Workflow } from "lucide-react";
import { Logo } from "../components/brand/Logo";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { useHashScroll } from "../hooks/useHashScroll";

const topics = [
  { id: "first-run", label: "First run" },
  { id: "find-runs", label: "Find runs" },
  { id: "investigate", label: "Investigate" },
  { id: "operate", label: "Operate" },
] as const;
const link = "text-thread underline-offset-4 hover:underline focus-visible:underline";

export default function GuidePage() {
  useDocumentTitle("Console guide");
  useHashScroll();
  return (
    <div className="dark min-h-screen bg-[oklch(0.13_0.03_280)] text-white" style={{ colorScheme: "dark" }}>
      <a href="#guide-main" className="focus-ring sr-only rounded-lg bg-thread px-4 py-2 text-black focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50">Skip to guide</a>
      <header className="border-b border-white/10">
        <div className="mx-auto flex max-w-6xl items-center justify-between gap-4 px-5 py-5 sm:px-8">
          <Link to="/" aria-label="Sutra home"><Logo tone="onDark" /></Link>
          <Link to="/console" className="focus-ring flex items-center gap-2 rounded-lg px-3 py-2 text-sm text-thread hover:bg-white/5">Open console <ArrowRight className="h-4 w-4" /></Link>
        </div>
      </header>
      <main id="guide-main" className="mx-auto max-w-6xl px-5 pb-24 pt-12 sm:px-8 sm:pt-16">
        <Link to="/" className="focus-ring inline-flex items-center gap-2 rounded text-sm text-white/60 hover:text-white"><ArrowLeft className="h-4 w-4" /> Back to Sutra</Link>
        <div className="mt-9 max-w-3xl">
          <p className="font-mono text-xs uppercase tracking-[0.2em] text-thread">Sutra / field guide</p>
          <h1 className="mt-3 font-display text-4xl font-medium tracking-tight sm:text-5xl">From first run to recovery.</h1>
          <p className="mt-5 text-lg leading-8 text-white/65">The short path through the Go SDK and console: start work, find it again, understand what it is waiting for, and operate it safely.</p>
        </div>
        <div className="mt-10 grid gap-3 sm:grid-cols-3">
          <Link to="/#code" className="rounded-xl border border-white/10 bg-white/[0.035] p-5 transition-colors hover:border-thread/40 hover:bg-white/[0.06]">
            <Workflow className="h-5 w-5 text-thread" /><strong className="mt-4 block font-display text-lg">See the Go example</strong><span className="mt-2 block text-sm leading-6 text-white/55">Activities, a signal and a durable timer.</span>
          </Link>
          <Link to="/console/workflows" className="rounded-xl border border-white/10 bg-white/[0.035] p-5 transition-colors hover:border-thread/40 hover:bg-white/[0.06]">
            <Search className="h-5 w-5 text-thread" /><strong className="mt-4 block font-display text-lg">Search workflows</strong><span className="mt-2 block text-sm leading-6 text-white/55">Filter runs and share the filtered URL.</span>
          </Link>
          <Link to="/console" className="rounded-xl border border-white/10 bg-white/[0.035] p-5 transition-colors hover:border-thread/40 hover:bg-white/[0.06]">
            <HeartPulse className="h-5 w-5 text-thread" /><strong className="mt-4 block font-display text-lg">Check the system</strong><span className="mt-2 block text-sm leading-6 text-white/55">Review backlog, blocked runs and failures.</span>
          </Link>
        </div>
        <div className="mt-14 grid gap-10 lg:grid-cols-[12rem_minmax(0,1fr)] lg:gap-16">
          <nav aria-label="Guide sections" className="self-start lg:sticky lg:top-8">
            <p className="mb-3 text-xs font-semibold uppercase tracking-widest text-white/40">On this page</p>
            <div className="flex flex-wrap gap-2 lg:flex-col lg:items-start">
              {topics.map(topic => <a key={topic.id} href={`#${topic.id}`} className="focus-ring rounded-lg border border-white/10 px-3 py-1.5 text-sm text-white/65 hover:border-thread/40 hover:text-white lg:border-transparent">{topic.label}</a>)}
            </div>
          </nav>
          <div className="min-w-0 space-y-14 text-[15px] leading-7 text-white/65">
            <section id="first-run" className="scroll-mt-8 border-t border-white/10 pt-7">
              <p className="font-mono text-xs text-thread">01 / BUILD</p>
              <h2 className="mt-2 font-display text-2xl font-semibold text-white">Start a workflow</h2>
              <p className="mt-4">Register a workflow and its activities on a Go worker. Start that worker on the same queue you use when starting a run. The <Link to="/#code" className={link}>order example</Link> shows a charge activity, an approval signal and a durable timer.</p>
              <ol className="mt-5 space-y-3 rounded-xl border border-white/10 bg-white/[0.035] p-5 pl-10 marker:font-mono marker:text-thread">
                <li>From the source repository, run <code className="text-white">make dev</code>, then <code className="text-white">go run ./examples/hello</code>. It starts a worker and run, sends <code className="text-white">approve</code> and prints the result.</li>
                <li>For your own operation, use a stable workflow ID and a queue your worker polls. Set a stable request ID when your application may retry a start call later.</li>
                <li>Or use <Link to="/console/workflows" className={link}>Workflows → Start workflow</Link>. Enter the registered type, queue and JSON input. Signal with start delivers a signal to an open run or creates one first, atomically.</li>
              </ol>
              <p className="mt-4">Execution timeout limits the whole workflow across continue-as-new runs; run timeout limits one run. Both are optional. A run that passes either limit closes as <code className="text-white">TIMED_OUT</code>.</p>
            </section>
            <section id="find-runs" className="scroll-mt-8 border-t border-white/10 pt-7">
              <p className="font-mono text-xs text-thread">02 / FIND</p>
              <h2 className="mt-2 font-display text-2xl font-semibold text-white">Find and act on runs</h2>
              <p className="mt-4">In <Link to="/console/workflows" className={link}>Workflows</Link>, filter by status, type, queue, workflow ID prefix, tags or time. Change the order and page size as needed. Filters live in the URL so you can bookmark or share a search. Counting matches is optional.</p>
              <div className="mt-5 grid gap-3 sm:grid-cols-2">
                <div className="rounded-xl border border-white/10 p-5"><h3 className="font-semibold text-white">One run</h3><p className="mt-2">Open it for status, attempts, pending steps, event history and related runs. Send a signal, cancel or terminate an open run if your key permits it.</p></div>
                <div className="rounded-xl border border-white/10 p-5"><h3 className="font-semibold text-white">Many runs</h3><p className="mt-2">Select runs or act on a search. Preview the match count before canceling, terminating or signaling. <Link to="/console/bulk" className={link}>Bulk operations</Link> shows progress and per-run results. Admin access is required.</p></div>
              </div>
              <p className="mt-4">For a run removed by retention, enter its exact workflow ID in Workflows and choose the archive lookup. It shows available history and Parquet paths.</p>
            </section>
            <section id="investigate" className="scroll-mt-8 border-t border-white/10 pt-7">
              <p className="font-mono text-xs text-thread">03 / INVESTIGATE</p>
              <h2 className="mt-2 font-display text-2xl font-semibold text-white">Understand a slow or failed run</h2>
              <p className="mt-4">Start at <Link to="/console" className={link}>Overview</Link> for running, queued and blocked workflows, queue backlog, concurrency groups, retrying activities and recent failures. A blocked run needs compatible workflow code. Inspect its diagnostics, deploy code that can replay its history, then retry its task.</p>
              <p className="mt-4">On a run, filter the timeline to pending steps or errors. Open a step to see attempts, worker assignment, heartbeat and deadlines. The time axis shows elapsed time; event history gives the ordered record. After a worker crash another worker can resume once its lease expires. Completed activities use saved results during replay, but an activity whose result was never saved may run again. Make external effects idempotent.</p>
              <p className="mt-4"><Link to="/console/workers" className={link}>Workers</Link> shows identities holding active task leases, not every idle poller. Check <Link to="/console/queues" className={link}>Queues & limits</Link> for waiting tasks and queue capacity. Worker process health comes from the SDK health handler and server health probes, outside the Workers list.</p>
            </section>
            <section id="operate" className="scroll-mt-8 border-t border-white/10 pt-7">
              <p className="font-mono text-xs text-thread">04 / OPERATE</p>
              <h2 className="mt-2 font-display text-2xl font-semibold text-white">Schedule work and control capacity</h2>
              <p className="mt-4"><Link to="/console/schedules" className={link}>Schedules</Link> use cron or a fixed interval with a timezone, overlap policy and catch-up window. From a schedule detail, preview and start a backfill for past fire times. Track it there; canceling a backfill stops future starts while runs already started continue.</p>
              <p className="mt-4"><Link to="/console/queues" className={link}>Queues & limits</Link> shows backlog, rate and running limits. Pausing a queue stops new task dispatch. A concurrency group holds extra runs as <code className="text-white">QUEUED</code> until a slot is free.</p>
              <p className="mt-4"><Link to="/console/settings" className={link}>Settings</Link> contains namespace retention and API keys. Keys have roles and namespace scope; the console shows only actions your key can use. <Link to="/console/usage" className={link}>Usage</Link> shows action and storage totals.</p>
            </section>
            <aside className="rounded-xl border border-thread/25 bg-thread/5 p-6">
              <BookOpen className="h-5 w-5 text-thread" /><h2 className="mt-3 font-display text-lg font-semibold text-white">Need the full reference?</h2>
              <p className="mt-2">The source repository has the runnable <code className="text-white">examples/hello/</code>, SDK and HTTP API references, deployment instructions and an operator guide under <code className="text-white">docs/</code>. Ask your platform team for repository access and the server URL.</p>
            </aside>
          </div>
        </div>
      </main>
    </div>
  );
}
