"use client";

import { useEffect, useId, useMemo, useRef, useState } from "react";
import { cx } from "../ui";
import { chartScale, indexChart, nearestSlot } from "@/lib/chartIndex";
import { t } from "@/lib/i18n";

export type Series = { name: string; color: string; points: { t: number; v: number }[] };

// Per-theme chart palette from globals.css (--chart-*): distinct hues that keep 3:1 against both themes' surfaces.
export const SERIES_COLORS = ["var(--chart-1)", "var(--chart-2)", "var(--chart-3)", "var(--chart-4)", "var(--chart-5)", "var(--chart-6)"] as const;
export const seriesColor = (index: number) => SERIES_COLORS[index % SERIES_COLORS.length] ?? SERIES_COLORS[0];
export const OTHER_SERIES = "var(--chart-other)";
export const ACCENT_LINE = "var(--chart-1)";

const T_STEPS = [1, 2, 5, 10, 15, 30, 60, 120, 180, 360, 720, 1440, 2880, 10080].map((m) => m * 60_000);
function timeTicks(t0: number, t1: number, width: number) {
  const span = t1 - t0;
  const count = Math.max(1, Math.min(5, Math.floor(width / 52)));
  const week = 7 * 24 * 3600_000;
  const step = T_STEPS.find((s) => span / s <= count) ?? Math.ceil(span / (count * week)) * week;
  // Align to local wall-clock multiples (14:00, 14:05, …; midnight for day steps).
  const off = new Date(t0).getTimezoneOffset() * 60_000;
  const out: number[] = [];
  for (let ms = Math.ceil((t0 - off) / step) * step + off; ms <= t1; ms += step) out.push(ms);
  return out.length ? out : [t0];
}

const p2 = (n: number) => String(n).padStart(2, "0");
function timeLabel(ms: number, span: number) {
  const d = new Date(ms);
  if (span > 2 * 24 * 3600_000) return `${d.getMonth() + 1}/${d.getDate()}`;
  return `${p2(d.getHours())}:${p2(d.getMinutes())}`;
}
function tipTime(ms: number) {
  const d = new Date(ms);
  return t("{month}월 {day}일 {time}",{ month: d.getMonth() + 1, day: d.getDate(), time: `${p2(d.getHours())}:${p2(d.getMinutes())}` });
}

const PAD = { r: 6, t: 10, b: 26 };

export function LineChart({
  series,
  format,
  height = 200,
  minMax,
  area,
  bars,
  step,
  grid = true,
  emptyText = t("데이터가 없습니다"),
  className,
}: {
  series: Series[];
  format: (v: number) => string;
  height?: number;
  /** Smallest y-axis maximum, so near-zero series don't fill the plot. */
  minMax?: number;
  area?: boolean;
  /** Draw grouped bars per time slot instead of lines (v1.5 usage page). */
  bars?: boolean;
  step?: boolean;
  grid?: boolean;
  emptyText?: string;
  className?: string;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(0);
  // The selected timestamp. An index would point at another sample once a live
  // update shifts the window.
  const [hover, setHover] = useState<number | null>(null);
  const gid = useId().replace(/:/g, "");

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setW(el.clientWidth));
    ro.observe(el);
    setW(el.clientWidth);
    return () => ro.disconnect();
  }, []);

  const { times, values, min, max } = useMemo(() => indexChart(series), [series]);
  // Clear an expired selection so it cannot reappear with later data.
  if (hover !== null && !values.some(points => points.has(hover))) setHover(null);
  const geo = useMemo(() => {
    const t0 = times[0];
    const t1 = times[times.length - 1];
    if (t0 === undefined || t1 === undefined) return null;
    const ih = height - PAD.t - PAD.b;
    const { lower, upper, ticks, gridTicks } = chartScale(min, max, ih, minMax);
    const labels = ticks.map(v => ({ v, label: format(v) }));
    const left = Math.min(w * 0.4, Math.max(46, ...labels.map(tick => tick.label.length * 6.5 + 10)));
    const iw = Math.max(1, w - left - PAD.r);
    // Bars: every time slot gets an equal share of the width and points sit in the middle of their slot.
    const slot = bars ? iw / times.length : 0;
    const span = iw - slot;
    const x = (ms: number) => left + slot / 2 + (t1 === t0 ? span / 2 : ((ms - t0) / (t1 - t0)) * span);
    const y = (v: number) => PAD.t + ((upper - v) / (upper - lower)) * ih;
    const xt = (t1 > t0 ? timeTicks(t0, t1, span) : [t0]).map(ms => ({
      ms, label: timeLabel(ms, t1 - t0), position: Math.max(20, Math.min(w - 20, x(ms))),
    }));
    return { t0, t1, labels, gridTicks, left, xt, iw, ih, x, y, slot };
  }, [times, min, max, w, height, minMax, bars, format]);

  // Only the cursor changes on hover. Rebuilding thousands of SVG coordinates
  // on each pointer event would stall the chart and the surrounding page.
  const paths = useMemo(() => {
    if (bars || !geo) return null;
    const { x, y } = geo;
    return series.map((s, i) => {
      const first = s.points[0];
      const last = s.points[s.points.length - 1];
      if (!first || !last) return null;
      if (s.points.length === 1) return <circle key={s.name} cx={x(first.t)} cy={y(first.v)} r={3} fill={s.color} />;
      const line = s.points
        .map((p, j) => {
          const px = x(p.t).toFixed(1);
          const py = y(p.v).toFixed(1);
          return j === 0 ? `M${px} ${py}` : step ? `H${px}V${py}` : `L${px} ${py}`;
        })
        .join("");
      const fill = `${line}L${x(last.t).toFixed(1)} ${y(0)}L${x(first.t).toFixed(1)} ${y(0)}Z`;
      return (
        <g key={s.name}>
          {area && <path d={fill} fill={`url(#${gid}-g${i})`} />}
          <path d={line} fill="none" stroke={s.color} strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" />
        </g>
      );
    });
  }, [area, bars, geo, gid, series, step]);

  if (!geo || w === 0)
    return (
      <div ref={box} className={cx("relative", className)} style={{ height }}>
        {w > 0 && <div className="flex h-full items-center justify-center text-sm text-gray-500">{emptyText}</div>}
      </div>
    );

  const { x, y, labels, gridTicks, t0, t1, left, xt, ih } = geo;
  const ht = hover;

  const onMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const px = e.clientX - r.left;
    if (px < left - 4 || px > w - PAD.r + 4) return setHover(null);
    if (t1 === t0) return setHover(t0);
    const fraction = (px - left - geo.slot / 2) / Math.max(1, geo.iw - geo.slot);
    const slot = nearestSlot(times, t0 + fraction * (t1 - t0));
    setHover(slot === null ? null : times[slot] ?? null);
  };

  // Keyboard: focus the chart, then arrows / Home / End step through the time slots; Esc clears.
  const onKey = (e: React.KeyboardEvent<SVGSVGElement>) => {
    const last = times.length - 1;
    const index = hover === null ? -1 : times.indexOf(hover);
    let next: number | null | undefined;
    if (e.key === "ArrowRight") next = Math.min(last, index + 1);
    else if (e.key === "ArrowLeft") next = hover === null ? last : Math.max(0, index - 1);
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = last;
    else if (e.key === "Escape" && hover !== null) next = null;
    if (next === undefined) return;
    e.preventDefault();
    e.stopPropagation();
    setHover(next === null ? null : times[next] ?? null);
  };

  const tipLeft = ht !== null ? x(ht) : 0;
  const tipWidth = Math.min(Math.max(0, w - 8), series.length > 1 ? 204 : 168);
  // When neither side fits, keep the vertical scale visible on phones.
  const tipX = tipLeft + tipWidth + 16 <= w ? tipLeft + 12
    : Math.max(4, Math.min(w - tipWidth - 4, Math.max(left, tipLeft - tipWidth - 12)));

  return (
    <div ref={box} className={cx("relative select-none", className)} style={{ height }}>
      <svg
        width={w}
        height={height - 1}
        onPointerDown={event => {
          // Touch produces a pointerleave immediately after a tap. Keep the
          // selected sample visible until blur, a new tap or a scroll gesture.
          if (event.pointerType !== "touch") return;
          event.currentTarget.focus({ preventScroll: true });
          onMove(event);
        }}
        onPointerMove={onMove}
        onPointerLeave={event => { if (event.pointerType !== "touch") setHover(null); }}
        onPointerCancel={() => setHover(null)}
        onKeyDown={onKey}
        onBlur={() => setHover(null)}
        tabIndex={0}
        role="img"
        aria-label={t("{names} 그래프", { names: series.map((s) => s.name).join(", ") })}
        className="block cursor-crosshair touch-pan-y rounded-sm focus:outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-pink-500"
      >
        <defs>
          {series.map((s, i) => (
            <linearGradient key={i} id={`${gid}-g${i}`} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0%" stopColor={s.color} stopOpacity={0.32} />
              <stop offset="100%" stopColor={s.color} stopOpacity={0.02} />
            </linearGradient>
          ))}
        </defs>
        {grid &&
          gridTicks.map((v) => (
            <line key={v} x1={left} x2={w} y1={y(v)} y2={y(v)} stroke="var(--chart-grid)" strokeWidth={1} shapeRendering="crispEdges" />
          ))}
        {xt.map(({ ms, position, label }) => (
          <text key={ms} x={position} y={PAD.t + ih + 18} textAnchor="middle" fontSize={11} fill="var(--gray-500)" className="tabular-nums">
            {label}
          </text>
        ))}
        <line x1={left + 0.5} x2={w} y1={PAD.t + ih + 1} y2={PAD.t + ih + 1} stroke="var(--gray-200)" strokeWidth={1} shapeRendering="crispEdges" />
        {labels.map(({ v, label }) => (
          <text key={v} x={4} y={y(v)} dominantBaseline="central" textAnchor="start" fontSize={11} fill="var(--gray-500)" className="tabular-nums">
            {label}
          </text>
        ))}
        {bars &&
          series.map((s, i) => {
            const group = Math.max(2, geo.slot * 0.72);
            const bw = group / series.length;
            return (
              <g key={s.name}>
                {s.points.map((p) => (
                  <rect
                    key={p.t}
                    x={x(p.t) - group / 2 + i * bw}
                    y={Math.min(y(p.v), y(0))}
                    width={Math.max(1, bw - (series.length > 1 ? 1 : 0))}
                    height={Math.abs(y(p.v) - y(0))}
                    rx={Math.min(2, bw / 4)}
                    fill={s.color}
                    opacity={ht !== null && ht !== p.t ? 0.55 : 1}
                  />
                ))}
              </g>
            );
          })}
        {paths}
        {ht !== null && (
          <g pointerEvents="none">
            <line x1={x(ht)} x2={x(ht)} y1={PAD.t} y2={PAD.t + ih} stroke="var(--gray-400)" strokeWidth={1} strokeDasharray="3 3" />
            {!bars && series.map((s, i) => {
              const p = values[i]?.get(ht);
              return p ? <circle key={s.name} cx={x(p.t)} cy={y(p.v)} r={4} fill={s.color} strokeWidth={2} className="stroke-background dark:stroke-secondaryBg" /> : null;
            })}
          </g>
        )}
      </svg>
      {ht !== null && (
        <div
          aria-live="polite"
          className="pointer-events-none absolute top-1 z-10 rounded-md border border-gray-200 bg-gray-50/95 px-3 py-2 text-xs shadow-popover backdrop-blur-sm"
          style={{ width: tipWidth, left: tipX }}
        >
          <div className="mb-1 text-gray-500">{tipTime(ht)}</div>
          {series.map((s, i) => {
            const p = values[i]?.get(ht);
            if (!p) return null;
            return (
              <div key={s.name} className="flex items-center gap-2">
                <span className="size-2 shrink-0 rounded-full" style={{ background: s.color }} />
                <span className="min-w-0 flex-1 truncate text-gray-600">{s.name}</span>
                <span className="ml-auto font-medium tabular-nums text-foreground">{format(p.v)}</span>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

export function Legend({ series, className = "px-4" }: { series: Pick<Series, "name" | "color">[]; className?: string }) {
  return (
    <div className={cx("flex flex-wrap justify-start gap-x-3 gap-y-1.5", series.length > 7 && "[&_span]:text-[10px]", className)}>
      {series.map((s) => (
        <span key={s.name} className="flex min-w-0 max-w-full select-none items-center space-x-1" style={{ color: s.color }}>
          <span className="h-2 w-2 shrink-0 rounded-full border border-current bg-current" />
          <span className="truncate text-xs text-neutral" title={s.name}>{s.name}</span>
        </span>
      ))}
    </div>
  );
}
