"use client";

import { useLayoutEffect, useRef, useState } from "react";

const OVERSCAN = 30;

/**
 * Windowing for log lists with fixed row height: only rows near the viewport are rendered, the list follows the tail
 * until the user scrolls up, and follows again once they scroll back to the bottom.
 */
export function useTailWindow(count: number, desktopHeight: number, compactHeight: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [stick, setStick] = useState(true);
  const [vp, setVp] = useState({ top: 0, h: 600, w: 0 });
  // A deployment pane and a dashboard widget can both be narrow on a large
  // monitor. Windowing and row layout must use the same container breakpoint.
  const compact = vp.w < 740;
  const rowH = compact ? compactHeight : desktopHeight;
  const previousHeight = useRef(rowH);
  const last = useRef({ top: 0, height: 0 });

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setVp(v => v.h === el.clientHeight && v.w === el.clientWidth
      ? v : { top: el.scrollTop, h: el.clientHeight, w: el.clientWidth });
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (stick) el.scrollTop = el.scrollHeight;
    else if (previousHeight.current !== rowH) {
      // Preserve the first visible event when a rotation changes row height.
      el.scrollTop = vp.top * rowH / previousHeight.current;
    }
    previousHeight.current = rowH;
  }, [count, rowH, stick, vp.h, vp.top]);

  const onScroll = () => {
    const el = ref.current;
    if (!el) return;
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight;
    const prev = last.current;
    const up = el.scrollTop < prev.top - 2 && el.scrollHeight >= prev.height;
    last.current = { top: el.scrollTop, height: el.scrollHeight };
    if (dist < 32) setStick(true);
    else if (up) setStick(false);
    setVp((v) => (v.top === el.scrollTop ? v : { ...v, top: el.scrollTop }));
  };

  const total = count * rowH;
  const maxTop = Math.max(0, total - vp.h);
  const top = stick ? maxTop : Math.min(maxTop, vp.top * rowH / previousHeight.current);
  const first = Math.max(0, Math.floor(top / rowH) - OVERSCAN);
  const end = Math.min(count, Math.ceil((top + vp.h) / rowH) + OVERSCAN);
  return {
    ref,
    onScroll,
    stick, compact, rowH, canScroll: total > vp.h,
    first,
    end,
    padTop: first * rowH,
    padBottom: Math.max(0, (count - end) * rowH),
    follow: () => setStick(true),
    toTop: () => {
      setStick(false);
      ref.current?.scrollTo({ top: 0 });
    },
  };
}
