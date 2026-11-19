import { Reveal } from "./Reveal";

/** The name: सूत्र, "thread". */
export function Meaning() {
  return (
    <section id="name" className="relative mx-auto max-w-5xl scroll-mt-20 px-5 py-24 sm:px-8">
      <Reveal>
        <div className="relative overflow-hidden rounded-3xl border border-white/10 bg-gradient-to-br from-white/[0.05] to-white/[0.01] p-8 sm:p-12">
          <span lang="sa" className="pointer-events-none absolute -right-6 -top-10 select-none font-deva text-[11rem] font-semibold leading-none text-thread/[0.07] sm:text-[15rem]" aria-hidden>
            सूत्र
          </span>
          <p className="eyebrow text-thread">The name</p>
          <h2 className="mt-3 font-display text-3xl font-semibold tracking-[-0.03em] text-white sm:text-4xl">
            Sutra <span lang="sa" className="font-deva text-thread">सूत्र</span> means thread.
          </h2>
          <div className="mt-5 grid gap-6 text-[15px] leading-7 text-white/65 md:grid-cols-2">
            <p>
              The word is Sanskrit, from the root <em className="text-white/85">siv</em>, "to sew" - the same root as the English word <em className="text-white/85">sew</em>. In Indian texts a
              sutra is also a short rule that holds a whole teaching together, like the Yoga Sutras.
            </p>
            <p>
              That is the job: Sutra is the thread that runs through every step of a long job and holds it together across crashes, deploys and restarts. Like a thread through beads - if
              one bead breaks, the thread keeps its place.
            </p>
          </div>
        </div>
      </Reveal>
    </section>
  );
}
