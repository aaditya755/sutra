import { Link } from "react-router-dom";
import { ArrowLeft, ArrowRight } from "lucide-react";
import { Logo } from "../components/brand/Logo";
import { useDocumentTitle } from "../hooks/useDocumentTitle";

const sections = [
  { title: "Start a workflow", body: "Register your workflow and activities in a Go worker, then start a run with the SDK or HTTP API. Give each business operation a stable workflow ID so retries of the start request do not create duplicate work." },
  { title: "Follow the saved history", body: "Open Workflows in the console and select a run. Filter the timeline to pending steps or steps with errors. Expand a step for its payloads, worker assignment, heartbeat and deadlines. Open Runs to follow child workflows and continue-as-new chains." },
  { title: "Find a worker", body: "Open Workers to see who holds workflow and activity tasks on each queue. Follow a queue to inspect its backlog. Idle workers appear after they pick up work." },
  { title: "Find an archived run", body: "In Workflows, enter the exact workflow ID and open the archive lookup. Archive records include available history and Parquet object paths." },
  { title: "Recover after a crash", body: "Workers hold a lease while processing a task. After a worker dies and its lease expires, another worker can take over. Workflow code replays against the journal and reads saved results instead of repeating completed activities. An activity interrupted before its result was saved can run again: use idempotency keys for payments, emails and other external effects." },
  { title: "Wait without keeping a worker busy", body: "Use durable timers to sleep and signals to receive approvals or other data. The console can send signals to open runs. The landing page's crash demo is a browser simulation; its three-day timer is deliberately sped up." },
  { title: "Schedule and control capacity", body: "Schedules support cron expressions or fixed intervals, a timezone, catch-up windows and overlap policies. Queues & limits controls queue capacity, rate limits and concurrency groups. Pausing a queue stops new work from being dispatched; it does not undo completed work." },
  { title: "Keep access scoped", body: "Sign in with an API key issued by your administrator. Keys have admin, client or worker roles and a namespace scope. Switch namespaces in the sidebar when your key permits it. The server checks permissions for every request." },
];

export default function GuidePage() {
  useDocumentTitle("Console guide");
  return (
    <div className="dark min-h-screen bg-[oklch(0.13_0.03_280)] text-white">
      <header className="border-b border-white/10">
        <div className="mx-auto flex max-w-5xl items-center justify-between gap-4 px-5 py-5 sm:px-8">
          <Link to="/" aria-label="Sutra home"><Logo tone="onDark" /></Link>
          <Link to="/console" className="focus-ring flex items-center gap-2 rounded-lg px-3 py-2 text-sm text-thread">Open console <ArrowRight className="h-4 w-4" /></Link>
        </div>
      </header>
      <main className="mx-auto max-w-3xl px-5 py-14 sm:px-8 sm:py-20">
        <Link to="/" className="focus-ring inline-flex items-center gap-2 rounded text-sm text-white/60"><ArrowLeft className="h-4 w-4" /> Back to Sutra</Link>
        <h1 className="mt-8 text-4xl font-medium tracking-tight sm:text-5xl">Sutra console guide</h1>
        <p className="mt-5 text-lg leading-8 text-white/65">A guide to Sutra's workflows and console. Sutra runs on your infrastructure with a Go server, Postgres and GCS for large payloads.</p>
        <a href={`${import.meta.env.BASE_URL}#code`} className="focus-ring mt-6 inline-flex rounded-lg border border-thread/40 px-4 py-2 text-sm text-thread">See the Go workflow example</a>
        <div className="mt-12 divide-y divide-white/10">
          {sections.map((section) => (
            <section key={section.title} className="py-7">
              <h2 className="text-xl font-medium">{section.title}</h2>
              <p className="mt-3 text-[15px] leading-7 text-white/65">{section.body}</p>
            </section>
          ))}
        </div>
        <aside className="mt-8 rounded-xl border border-thread/25 bg-thread/5 p-5 text-sm leading-7 text-white/70">
          <h2 className="font-semibold text-thread">Deployment and SDK reference</h2>
          <p className="mt-2">The source repository includes <code className="text-white">docs/</code> for architecture, API and operations, and <code className="text-white">examples/hello/</code> for a runnable workflow. Ask your platform team for repository access and the server URL. This console does not install or deploy the server.</p>
        </aside>
      </main>
    </div>
  );
}
