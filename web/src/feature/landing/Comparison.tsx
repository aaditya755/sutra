import { Reveal, SectionTitle } from "./Reveal";

const ROWS: [string, string, string][] = [
  ["What you run", "Several services (frontend, history, matching, worker) plus their database, and often Elasticsearch for search.", "One Go binary and the Postgres you already run. GCS only for big payloads."],
  ["Database", "Cassandra, MySQL or Postgres. Advanced search needs Elasticsearch/OpenSearch or a supported SQL setup.", "Postgres only. Listing and filtering use Postgres too."],
  ["Cost", "Self-hosted: you run and size the cluster. Temporal Cloud: managed hosting with usage-based pricing.", "Your own servers. A heartbeat or signal is a small Postgres write."],
  ["SDKs & ecosystem", "Mature, many languages (Go, Java, TypeScript, Python, .NET and more), large community.", "Go SDK and an HTTP API. Young, built and supported by our team."],
  ["Scale", "Proven at very large scale.", "Load-tested for example's workloads - not built for internet scale."],
  ["Best for", "Big, multi-language platforms that need its full feature set.", "Our services: simple to run, one place to look, built for our use cases."],
];

export function Comparison() {
  return (
    <section id="compare" className="relative mx-auto max-w-5xl scroll-mt-20 px-5 py-24 sm:px-8">
      <SectionTitle
        eyebrow="Honest comparison"
        title="Why not just Temporal?"
        sub="Temporal is excellent and Sutra borrows its ideas. We built a smaller engine for our Go services, with fewer moving parts and a narrower feature set."
      />
      <Reveal className="mt-12 overflow-hidden rounded-2xl border border-white/10">
        <div className="hidden grid-cols-[10rem_1fr_1fr] bg-white/[0.04] text-xs font-semibold uppercase tracking-wider text-white/50 sm:grid">
          <div className="px-5 py-3" />
          <div className="px-5 py-3">Temporal</div>
          <div className="px-5 py-3 text-thread">Sutra</div>
        </div>
        {ROWS.map(([label, t, s]) => (
          <div key={label} className="grid border-t border-white/[0.07] sm:grid-cols-[10rem_1fr_1fr]">
            <div className="px-5 pb-1 pt-4 text-sm font-semibold text-white sm:py-4">{label}</div>
            <div className="px-5 py-2 text-sm leading-6 text-white/55 sm:py-4">
              <span className="mr-2 text-[11px] font-semibold uppercase tracking-wider text-white/40 sm:hidden">Temporal</span>
              {t}
            </div>
            <div className="px-5 pb-4 pt-2 text-sm leading-6 text-white/85 sm:bg-thread/[0.04] sm:py-4">
              <span className="mr-2 text-[11px] font-semibold uppercase tracking-wider text-thread sm:hidden">Sutra</span>
              {s}
            </div>
          </div>
        ))}
      </Reveal>
    </section>
  );
}
