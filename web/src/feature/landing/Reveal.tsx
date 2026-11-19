import type { ReactNode } from "react";

/**
 * Marks a block to fade in as it scrolls into view. The page runs one GSAP
 * ScrollTrigger batch over every `[data-reveal]` (skipped with reduced motion),
 * so the block is fully visible if JavaScript or animation is off.
 */
export function Reveal({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div data-reveal className={className}>
      {children}
    </div>
  );
}

export function SectionTitle({ eyebrow, title, sub }: { eyebrow: string; title: ReactNode; sub?: ReactNode }) {
  return (
    <Reveal className="mx-auto max-w-2xl text-center">
      <p className="eyebrow text-thread">{eyebrow}</p>
      <h2 className="mt-3 font-display text-3xl font-semibold leading-tight tracking-[-0.03em] text-white sm:text-[2.6rem]">{title}</h2>
      {sub && <p className="mt-4 text-[15px] leading-7 text-white/60">{sub}</p>}
    </Reveal>
  );
}
