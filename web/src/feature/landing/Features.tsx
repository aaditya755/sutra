import { m } from "motion/react";
import {
  Activity,
  Archive,
  BookMarked,
  CalendarClock,
  GitBranch,
  GitPullRequestArrow,
  Hourglass,
  KeyRound,
  Layers,
  Mail,
  PackageOpen,
  RotateCw,
} from "lucide-react";
import { SectionTitle } from "./Reveal";

// Each item maps to a "Done" concept page in sutra/docs/README.md.
const FEATURES = [
  { icon: BookMarked, title: "Durable steps, ordered replay", body: "Every finished step is saved in a journal. After a crash, code replays from the journal in the original order instead of running work again." },
  { icon: RotateCw, title: "Retries, timeouts, heartbeats", body: "Per-activity retry policy with backoff, start-to-close, schedule-to-close and heartbeat timeouts. Non-retryable errors fail at once." },
  { icon: Hourglass, title: "Durable timers", body: "Sleep for seconds or days. A sleeping run costs one database row and survives worker restarts, server restarts and deploys." },
  { icon: Mail, title: "Signals, Select and cancel scopes", body: "Send data into a running workflow. Wait on several things at once with Select, and cancel a branch with a cancel scope." },
  { icon: GitBranch, title: "Child workflows, continue-as-new", body: "Split big jobs into children with parent-close policies. Keep long loops small by starting a fresh run under the same ID." },
  { icon: GitPullRequestArrow, title: "GetVersion and BLOCKED runs", body: "Guard code changes with GetVersion. A run whose history no longer matches waits as BLOCKED, not FAILED, until a fix is deployed." },
  { icon: CalendarClock, title: "Schedules", body: "Cron or fixed intervals, with a timezone, jitter, an overlap policy and a catch-up window after downtime." },
  { icon: Layers, title: "Concurrency groups and queue limits", body: "Cap how many runs share a key; the rest wait as QUEUED. Set max running activities, a rate, or pause a queue." },
  { icon: PackageOpen, title: "Big payloads in GCS", body: "Inputs, results and signals over 64 KB go to Google Cloud Storage automatically. Postgres keeps a small reference." },
  { icon: KeyRound, title: "API keys and namespaces", body: "Admin, client and worker keys, each scoped to a namespace. The server checks the key on every request." },
  { icon: Activity, title: "Prometheus metrics and alerts", body: "Backlogs, lag, failures and BLOCKED runs on /metrics, with ready-made alert rules to route to Slack." },
  { icon: Archive, title: "Retention archive", body: "Closed runs older than a namespace's retention are written to GCS as one file each, then removed from Postgres." },
];

export function Features() {
  return (
    <section id="features" className="relative mx-auto max-w-6xl scroll-mt-20 px-5 py-24 sm:px-8">
      <SectionTitle eyebrow="What you get" title="Everything a long job needs" sub="The parts of Temporal we actually use, in a shape that fits our stack. Every item below is built and tested." />
      <div className="mt-12 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {FEATURES.map((f) => (
          <m.div
            key={f.title}
            data-reveal
            whileHover={{ y: -3 }}
            transition={{ type: "spring", stiffness: 320, damping: 24 }}
            className="group rounded-2xl border border-white/10 bg-white/[0.025] p-5 transition-colors hover:border-thread/35 hover:bg-white/[0.05]"
          >
            <span className="flex h-10 w-10 items-center justify-center rounded-xl bg-thread/10 text-thread ring-1 ring-thread/20 transition-transform group-hover:scale-105">
              <f.icon className="h-5 w-5" />
            </span>
            <h3 className="mt-4 font-display text-[15px] font-semibold text-white">{f.title}</h3>
            <p className="mt-1.5 text-sm leading-6 text-white/55">{f.body}</p>
          </m.div>
        ))}
      </div>
    </section>
  );
}
