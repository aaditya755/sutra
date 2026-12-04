import { FlaskConical, ShieldCheck } from "lucide-react";
import { SectionTitle } from "./Reveal";

/**
 * What Sutra promises, and what was measured. Sources: docs/ARCHITECTURE.md
 * section 10 (failures + guarantees), docs/concepts/*.md, and the saved test
 * runs in docs/testing/results/ (e2e log: test/e2e/last-run.log, 36/36 PASS;
 * load: 2026-11-17-load-phase3.md). Keep these in step with those files.
 */
const ROWS: { what: string; promise: string; how: string; tested: string; strong?: boolean }[] = [
  { what: "Workflow state change", promise: "Exactly once", how: "One Postgres transaction, checked with the task's fencing token.", tested: "F2, F3", strong: true },
  { what: "Activity", promise: "At least once", how: "A crash can repeat an attempt. Pass info.IdempotencyKey (<run_id>/<seq>, the same on every attempt) to the other system.", tested: "F1, F8, F9" },
  { what: "Signal", promise: "Never lost, in order, consumed once", how: "Each run has a mailbox in Postgres. Every signal is kept until the workflow receives it.", tested: "e2e burst, L5", strong: true },
  { what: "Timer", promise: "Fires at or after its time", how: "About a second of precision. Stored in Postgres, so it survives restarts; one due while servers are down fires when they return.", tested: "F10, L2" },
  { what: "Schedule", promise: "At most one run per fire time", how: "Missed fires inside the catch-up window are started after downtime; older ones are skipped.", tested: "S1-S5" },
  { what: "Duplicate start or signal", promise: "One effect", how: "Workflow IDs are unique and the API calls are idempotent.", tested: "F7", strong: true },
  { what: "Worker crash", promise: "Work moves to another worker", how: "Its lease expires (heartbeat timeout, or 30 s for a workflow task) and the task is retried elsewhere.", tested: "F1, F2, L4" },
  { what: "Late (zombie) worker", promise: "Its result is rejected", how: "The lease token no longer matches, so the late result is dropped and the journal is unchanged.", tested: "F3", strong: true },
  { what: "Server replica crash", promise: "No effect", how: "Replicas hold no workflow state. Calls go to the others; the SDK retries.", tested: "F4, L4", strong: true },
  { what: "All servers down", promise: "Nothing lost", how: "Workers finish what they hold, keep results and retry until a server is back.", tested: "F5", strong: true },
  { what: "Postgres restart or failover", promise: "Short pause, committed state safe", how: "Server and SDK retry with backoff. A Cloud SQL failover means about a minute of errors.", tested: "F6 (restart)" },
  { what: "Code change breaks replay", promise: "Run waits as BLOCKED", how: "Not FAILED. Deploy a fix and the run resumes from its journal.", tested: "F12, P8" },
];

const TESTED = [
  { value: "36 / 36", label: "end-to-end tests passed", note: "crashes, outages, duplicates and every feature" },
  { value: "~1,800", label: "tasks per second", note: "5,000 short workflows, 2 server replicas" },
  { value: "5.6 s", label: "p99 timer lag", note: "20,000 timers waking at the same moment" },
  { value: "0 lost · 0 stuck", label: "under chaos", note: "workers kill -9'd and servers restarted mid-run" },
];

export function Guarantees() {
  return (
    <section id="guarantees" className="relative mx-auto max-w-6xl scroll-mt-20 px-5 py-24 sm:px-8">
      <SectionTitle
        eyebrow="Guarantees"
        title="What the thread promises"
        sub="Straight from the design and the test runs. Where a promise is weaker - activities run at least once - it says so."
      />

      <div data-reveal className="mt-12 hidden overflow-hidden rounded-2xl border border-white/10 md:block">
        <table className="w-full text-left text-sm">
          <thead className="bg-white/[0.04] text-xs uppercase tracking-wider text-white/45">
            <tr>
              <th scope="col" className="px-5 py-3 font-medium">When</th>
              <th scope="col" className="px-5 py-3 font-medium text-thread">Sutra promises</th>
              <th scope="col" className="px-5 py-3 font-medium">How</th>
              <th scope="col" className="px-5 py-3 font-medium">Tested by</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-white/[0.07]">
            {ROWS.map((r) => (
              <tr key={r.what} className="align-top transition-colors hover:bg-white/[0.025]">
                <th scope="row" className="px-5 py-3.5 font-medium text-white">{r.what}</th>
                <td className="px-5 py-3.5">
                  <span className={r.strong ? "inline-flex items-center gap-1.5 text-thread" : "inline-flex items-center gap-1.5 text-white/85"}>
                    <ShieldCheck className="h-3.5 w-3.5 shrink-0" /> {r.promise}
                  </span>
                </td>
                <td className="max-w-md px-5 py-3.5 leading-6 text-white/60">{r.how}</td>
                <td className="whitespace-nowrap px-5 py-3.5 font-mono text-xs text-white/45">{r.tested}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <ul className="mt-10 space-y-3 md:hidden">
        {ROWS.map((r) => (
          <li key={r.what} data-reveal className="rounded-2xl border border-white/10 bg-white/[0.03] p-4">
            <div className="flex items-baseline justify-between gap-3">
              <h3 className="font-medium text-white">{r.what}</h3>
              <span className="shrink-0 font-mono text-[11px] text-white/40">{r.tested}</span>
            </div>
            <p className={r.strong ? "mt-1.5 flex items-center gap-1.5 text-sm text-thread" : "mt-1.5 flex items-center gap-1.5 text-sm text-white/85"}>
              <ShieldCheck className="h-3.5 w-3.5 shrink-0" /> {r.promise}
            </p>
            <p className="mt-2 text-sm leading-6 text-white/55">{r.how}</p>
          </li>
        ))}
      </ul>

      <div data-reveal className="mt-10 rounded-2xl border border-thread/20 bg-thread/[0.04] p-5 sm:p-6">
        <p className="flex flex-wrap items-center gap-2 text-xs text-white/55">
          <FlaskConical className="h-4 w-4 text-thread" />
          <span className="font-semibold uppercase tracking-wider text-thread">Tested</span>
          <span>Measured on a laptop in Docker: 2 server replicas behind nginx, Postgres 17, 4 worker processes. Runs of 17 Nov 2026.</span>
        </p>
        <dl className="mt-5 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {TESTED.map((t) => (
            <div key={t.label} className="rounded-xl border border-white/8 bg-black/20 p-4">
              <dt className="text-xs text-white/50">{t.label}</dt>
              <dd className="mt-1 font-display text-2xl font-semibold tracking-tight text-white">{t.value}</dd>
              <dd className="mt-1 text-xs leading-5 text-white/45">{t.note}</dd>
            </div>
          ))}
        </dl>
        <p className="mt-4 text-[11px] leading-5 text-white/35">Laptop numbers show behaviour, not production capacity. Test IDs (F1-F12, P1-P13, S1-S5, L1-L6) are from sutra/docs/testing.</p>
      </div>
    </section>
  );
}
