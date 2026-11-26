import { useEffect, useRef, useState } from "react";
import { formatNumber } from "@/lib/format";
import type { UsageDay } from "@/types/sutra.types";
import { ACTION_GROUPS, compactNumber, groupValues, niceScale } from "../usage";

const M = { top: 12, right: 8, bottom: 26, left: 40 };
const GAP = 2; // surface gap between stacked segments and between bars

function useWidth<T extends HTMLElement>() {
  const ref = useRef<T | null>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([entry]) => setWidth(Math.floor(entry.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}

/** A rect with only its top corners rounded (the data end of a column). */
function topRounded(x: number, y: number, w: number, h: number, r: number): string {
  const rr = Math.min(r, w / 2, h);
  return `M${x},${y + h} V${y + rr} Q${x},${y} ${x + rr},${y} H${x + w - rr} Q${x + w},${y} ${x + w},${y + rr} V${y + h} Z`;
}

const dayLabel = (day: string, withMonth: boolean) =>
  new Date(`${day}T00:00:00Z`).toLocaleDateString(undefined, { timeZone: "UTC", day: "numeric", ...(withMonth ? { month: "short" } : {}) });

/**
 * Daily actions as stacked columns, one series per action group (fixed
 * colour order). Hover or focus a day for its breakdown.
 */
export function ActionsChart({ days }: { days: UsageDay[] }) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const [hover, setHover] = useState<number | null>(null);

  const values = days.map((d) => groupValues(d.metrics));
  const totals = values.map((v) => v.reduce((a, b) => a + b, 0));
  const { max, step } = niceScale(Math.max(0, ...totals));
  const plotW = Math.max(0, width - M.left - M.right);
  // Taller on wide screens so the bars keep a readable aspect.
  const HEIGHT = width >= 1100 ? 360 : width >= 800 ? 300 : 240;
  const plotH = HEIGHT - M.top - M.bottom;
  const band = days.length ? plotW / days.length : 0;
  const barW = Math.max(2, Math.min(48, band * 0.72));
  const y = (v: number) => M.top + plotH - (v / max) * plotH;
  const ticks: number[] = [];
  for (let t = 0; t <= max + 1e-9; t += step) ticks.push(t);
  const labelEvery = Math.max(1, Math.ceil(days.length / Math.max(1, Math.floor(plotW / 44))));

  const hovered = hover === null ? null : { day: days[hover], vals: values[hover], total: totals[hover] };
  const tipLeft = hover === null ? 0 : M.left + band * hover + band / 2;

  return (
    <div className="space-y-3">
      <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-label="Legend">
        {ACTION_GROUPS.map((g) => (
          <li key={g.key} className="flex items-center gap-1.5">
            <span className="inline-block h-2.5 w-2.5 rounded-[3px]" style={{ background: g.color }} aria-hidden />
            {g.label}
          </li>
        ))}
      </ul>
      <div ref={ref} className="relative w-full" onMouseLeave={() => setHover(null)}>
        {width > 0 && (
          <svg width={width} height={HEIGHT} role="img" aria-label="Daily actions, stacked by kind" className="block">
            {ticks.map((t) => (
              <g key={t}>
                <line x1={M.left} x2={width - M.right} y1={y(t)} y2={y(t)} stroke={t === 0 ? "var(--chart-axis)" : "var(--chart-grid)"} />
                <text x={M.left - 6} y={y(t)} dy="0.32em" textAnchor="end" className="fill-muted-foreground text-[10px] tabular-nums">
                  {compactNumber(t)}
                </text>
              </g>
            ))}
            {days.map((d, i) => {
              const x = M.left + band * i + (band - barW) / 2;
              let acc = 0;
              const segs = values[i]
                .map((v, s) => ({ v, s }))
                .filter((seg) => seg.v > 0);
              return (
                <g key={d.day} opacity={hover === null || hover === i ? 1 : 0.45}>
                  {segs.map((seg, k) => {
                    const y0 = y(acc);
                    acc += seg.v;
                    const y1 = y(acc);
                    const top = k === segs.length - 1;
                    // Leave a surface gap above each segment that has another on top of it.
                    const h = Math.max(1, y0 - y1 - (top ? 0 : GAP));
                    const yTop = top ? y1 : y1 + GAP;
                    return top ? (
                      <path key={seg.s} d={topRounded(x, yTop, barW, h, 4)} fill={ACTION_GROUPS[seg.s].color} />
                    ) : (
                      <rect key={seg.s} x={x} y={yTop} width={barW} height={h} fill={ACTION_GROUPS[seg.s].color} />
                    );
                  })}
                  {i % labelEvery === 0 && (
                    <text x={x + barW / 2} y={HEIGHT - 8} textAnchor="middle" className="fill-muted-foreground text-[10px] tabular-nums">
                      {dayLabel(d.day, i === 0 || d.day.endsWith("-01"))}
                    </text>
                  )}
                  {/* Hit target: the whole day column, larger than the bar. */}
                  <rect
                    x={M.left + band * i}
                    y={M.top}
                    width={band}
                    height={plotH}
                    fill="transparent"
                    tabIndex={0}
                    aria-label={`${d.day}: ${formatNumber(totals[i])} actions`}
                    onMouseEnter={() => setHover(i)}
                    onFocus={() => setHover(i)}
                    onBlur={() => setHover(null)}
                    className="outline-none"
                  />
                </g>
              );
            })}
          </svg>
        )}
        {hovered && (
          <div
            role="tooltip"
            className="pointer-events-none absolute top-0 z-10 w-52 rounded-lg border bg-popover p-3 text-xs text-popover-foreground shadow-lift"
            style={{ left: Math.min(Math.max(0, tipLeft - 104), Math.max(0, width - 208)) }}
          >
            <p className="mb-1.5 font-medium">
              {new Date(`${hovered.day.day}T00:00:00Z`).toLocaleDateString(undefined, { timeZone: "UTC", weekday: "short", month: "short", day: "numeric" })}
              <span className="ml-1 text-muted-foreground">UTC</span>
            </p>
            <dl className="space-y-0.5">
              {ACTION_GROUPS.map((g, s) => (
                <div key={g.key} className="flex items-center justify-between gap-2">
                  <dt className="flex items-center gap-1.5 text-muted-foreground">
                    <span className="inline-block h-2 w-2 rounded-[2px]" style={{ background: g.color }} aria-hidden />
                    {g.label}
                  </dt>
                  <dd className="tabular-nums">{formatNumber(hovered.vals[s])}</dd>
                </div>
              ))}
              <div className="flex justify-between gap-2 border-t pt-1 font-medium">
                <dt>Total actions</dt>
                <dd className="tabular-nums">{formatNumber(hovered.total)}</dd>
              </div>
            </dl>
          </div>
        )}
      </div>
    </div>
  );
}
