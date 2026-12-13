import { useEffect, useRef } from "react";
import { Link } from "react-router-dom";
import { LazyMotion, MotionConfig, domAnimation, m } from "motion/react";
import { ArrowRight, Play } from "lucide-react";
import "../feature/landing/interactive.css";
import { Architecture } from "../feature/landing/Architecture";
import { Backdrop } from "../feature/landing/Backdrop";
import { CodeSample } from "../feature/landing/CodeSample";
import { Comparison } from "../feature/landing/Comparison";
import { CrashDemo } from "../feature/landing/CrashDemo";
import { Features } from "../feature/landing/Features";
import { Footer } from "../feature/landing/Footer";
import { HeroFlow } from "../feature/landing/HeroFlow";
import { Guarantees } from "../feature/landing/Guarantees";
import { MOTION_OK, ScrollTrigger, gsap, useGSAP } from "../feature/landing/gsap";
import { HowItWorks } from "../feature/landing/HowItWorks";
import { LandingNav } from "../feature/landing/LandingNav";
import { Meaning } from "../feature/landing/Meaning";
import { useDocumentTitle } from "../hooks/useDocumentTitle";
import { useHashScroll } from "../hooks/useHashScroll";

const ease = [0.22, 1, 0.36, 1] as const;

const BG = "oklch(0.13 0.03 280)";

/**
 * The public landing page. Always dark on purpose. Lives in its own lazy chunk
 * with GSAP (hero diagram, scroll reveals) and Motion (micro-interactions).
 */
export default function LandingPage() {
  useDocumentTitle("Durable workflows");
  useHashScroll();
  const page = useRef<HTMLDivElement>(null);

  // Match the page behind the landing (overscroll) to its dark look.
  useEffect(() => {
    const { style } = document.body;
    const prev = style.backgroundColor;
    style.backgroundColor = BG;
    return () => {
      style.backgroundColor = prev;
    };
  }, []);

  // Fast, subtle fade-up for each block as it scrolls into view.
  useGSAP(
    () => {
      gsap.matchMedia().add(MOTION_OK, () => {
        gsap.set("[data-reveal]", { autoAlpha: 0, y: 18 });
        ScrollTrigger.batch("[data-reveal]", {
          start: "top 96%",
          once: true,
          onEnter: (els) => gsap.to(els, { autoAlpha: 1, y: 0, duration: 0.5, stagger: 0.05, ease: "power2.out", clearProps: "transform" }),
        });
      });
    },
    { scope: page },
  );

  return (
    <LazyMotion features={domAnimation} strict>
    <MotionConfig reducedMotion="user">
      <div ref={page} className="dark min-h-screen overflow-x-clip bg-[oklch(0.13_0.03_280)] font-sans text-white antialiased" style={{ colorScheme: "dark" }}>
        <a href="#landing-main" className="focus-ring sr-only rounded-lg bg-thread px-4 py-2 text-black focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-[60]">Skip to main content</a>
        <LandingNav />
        <main id="landing-main">

        <section className="relative isolate overflow-hidden pb-16 pt-28 sm:pt-32 lg:pb-24">
          <Backdrop />
          <div className="relative mx-auto grid max-w-6xl items-center gap-12 px-5 sm:px-8 lg:grid-cols-[0.9fr_1.2fr] lg:gap-10">
            <m.div initial={{ opacity: 0, y: 14 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.6, ease }} className="text-center lg:text-left">
              <a
                href="#name"
                className="inline-flex items-center gap-2 rounded-full border border-white/12 bg-white/[0.04] px-3 py-1 text-xs text-white/70 transition-colors hover:border-thread/40"
              >
                <span lang="sa" className="font-deva text-[13px] text-thread">सूत्र</span>
                <span className="h-3 w-px bg-white/20" />
                Sanskrit for "thread"
              </a>
              <h1 className="mt-6 font-display text-[2.6rem] font-medium leading-[1.04] tracking-[-0.045em] sm:text-6xl">
                Every long job,
                <br />
                <span className="text-thread-gradient">held by one thread.</span>
              </h1>
              <p className="mx-auto mt-6 max-w-xl text-base leading-7 text-white/65 sm:text-lg lg:mx-0">
                Sutra runs workflows that survive crashes, deploys and restarts. Every finished step is saved in Postgres, so when a worker dies the work picks up from the last saved step on another one.
              </p>
              <div className="mt-8 flex flex-col justify-center gap-3 sm:flex-row lg:justify-start">
                <m.div whileHover={{ y: -1 }} whileTap={{ scale: 0.97 }}>
                  <Link
                    to="/console"
                    className="group inline-flex h-12 w-full items-center justify-center gap-2 rounded-xl bg-thread px-6 text-[15px] font-semibold text-[oklch(0.22_0.05_60)] shadow-[0_10px_30px_-10px_oklch(0.8_0.15_72/70%)] transition-[filter] hover:brightness-110 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white sm:w-auto"
                  >
                    Open console <ArrowRight className="h-4 w-4 transition-transform group-hover:translate-x-0.5" />
                  </Link>
                </m.div>
                <m.div whileHover={{ y: -1 }} whileTap={{ scale: 0.97 }}>
                  <a
                    href="#demo"
                    className="inline-flex h-12 w-full items-center justify-center gap-2 rounded-xl border border-white/15 bg-white/[0.04] px-6 text-[15px] font-medium text-white transition-colors hover:bg-white/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-thread sm:w-auto"
                  >
                    <Play className="h-4 w-4" /> Try the workflow lab
                  </a>
                </m.div>
              </div>
              <Link to="/guide" className="mt-5 inline-block text-sm text-thread hover:underline">Quickstart and documentation ?</Link>
              <p className="mt-5 text-xs text-white/40">A self-hosted workflow engine · one Go binary + Postgres · GCS for big payloads</p>
            </m.div>

            <m.div initial={{ opacity: 0, y: 24 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.8, delay: 0.1, ease }} className="mx-auto w-full max-w-xl lg:max-w-none">
              <HeroFlow />
            </m.div>
          </div>
        </section>

        <HowItWorks />
        <section id="demo" className="landing-section scroll-mt-20">
          <div className="section-intro">
            <div><p className="section-kicker">Break a worker. Keep the work.</p><h2>Crash the worker.<br />Keep the workflow.</h2></div>
            <p>Take the controls. Crash a worker, recover its saved history, send an approval and move time forward. See exactly what survives.</p>
          </div>
          <div data-reveal><CrashDemo /></div>
        </section>
        <Guarantees />
        <Architecture />
        <Features />
        <Comparison />
        <CodeSample />
        <Meaning />

        <section className="relative mx-auto max-w-4xl px-5 pb-24 pt-8 text-center sm:px-8">
          <h2 className="font-display text-3xl font-semibold tracking-[-0.03em] sm:text-4xl">Pick up the thread.</h2>
          <p className="mt-3 text-white/60">Run workflows, read their timelines, send signals and set limits in the console.</p>
          <Link
            to="/console"
            className="mt-7 inline-flex h-12 items-center gap-2 rounded-xl bg-thread px-6 text-[15px] font-semibold text-[oklch(0.22_0.05_60)] transition-all hover:brightness-110"
          >
            Open console <ArrowRight className="h-4 w-4" />
          </Link>
        </section>
        </main>
        <Footer />
      </div>
    </MotionConfig>
    </LazyMotion>
  );
}
