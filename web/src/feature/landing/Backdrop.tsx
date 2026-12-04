import { useMemo } from "react";

/** Deterministic pseudo-random, so the stars don't jump between renders. */
function rng(seed: number) {
  return () => {
    seed = (seed * 16807) % 2147483647;
    return (seed - 1) / 2147483646;
  };
}

/** Hero background: indigo/purple glow, faint stars and a perspective grid. */
export function Backdrop() {
  const stars = useMemo(() => {
    const r = rng(42);
    return Array.from({ length: 70 }, () => ({ x: r() * 100, y: r() * 70, s: r() * 1.6 + 0.4, d: 3 + r() * 5, delay: r() * 6 }));
  }, []);
  return (
    <div className="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden>
      <div className="absolute inset-0 bg-[radial-gradient(60%_50%_at_50%_0%,oklch(0.42_0.2_290/55%),transparent_70%),radial-gradient(40%_40%_at_85%_30%,oklch(0.45_0.18_265/30%),transparent_70%),radial-gradient(35%_35%_at_10%_45%,oklch(0.5_0.16_320/18%),transparent_70%)]" />
      {stars.map((st, i) => (
        <span
          key={i}
          className="twinkle absolute rounded-full bg-white"
          style={{ left: `${st.x}%`, top: `${st.y}%`, width: st.s, height: st.s, ["--tw-dur" as string]: `${st.d}s`, ["--tw-delay" as string]: `${st.delay}s` }}
        />
      ))}
      <div className="absolute inset-x-[-20%] bottom-0 h-[45%] [perspective:700px]">
        <div
          className="absolute inset-0 origin-bottom [transform:rotateX(62deg)] opacity-40"
          style={{
            backgroundImage:
              "linear-gradient(oklch(0.7 0.12 285 / 35%) 1px, transparent 1px), linear-gradient(90deg, oklch(0.7 0.12 285 / 35%) 1px, transparent 1px)",
            backgroundSize: "56px 56px",
            maskImage: "linear-gradient(to top, black 10%, transparent 85%)",
            WebkitMaskImage: "linear-gradient(to top, black 10%, transparent 85%)",
          }}
        />
      </div>
    </div>
  );
}
