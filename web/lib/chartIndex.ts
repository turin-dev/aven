type Point = { t: number; v: number };

/** A chart shares time slots between series. Index once per data change so a
 * cursor move never has to rebuild, sort, or scan the samples. */
export function indexChart(series: readonly { points: readonly Point[] }[]) {
  const times = new Set<number>();
  let min = 0, max = 0;
  const values = series.map(s => {
    const points = new Map<number, Point>();
    for (const point of s.points) {
      times.add(point.t);
      min = Math.min(min, point.v);
      max = Math.max(max, point.v);
      if (!points.has(point.t)) points.set(point.t, point);
    }
    return points;
  });
  return { times: [...times].sort((a, b) => a - b), min, max, values };
}

/** Lower bound with the earlier sample winning ties, as in the linear search. */
export function nearestSlot(times: readonly number[], target: number) {
  let low = 0;
  let high = times.length;
  while (low < high) {
    const mid = Math.floor((low + high) / 2);
    if ((times[mid] ?? Infinity) < target) low = mid + 1;
    else high = mid;
  }
  const after = times[low];
  const before = times[low - 1];
  if (before === undefined) return after === undefined ? null : low;
  return after === undefined || target - before <= after - target ? low - 1 : low;
}

/** Use the same step for the extent and labels. Rounding an independent tick
 * count can place the last label above the SVG. Always include the zero line. */
export function chartScale(min: number, max: number, height: number, minMax = 0) {
  const low = Math.min(0, min * 1.2);
  const high = Math.max(0, minMax, max * 1.2) || (low < 0 ? 0 : 1);
  const count = Math.min(5, Math.max(2, Math.floor(height / 25)));
  const raw = (high - low) / count;
  const power = Math.floor(Math.log10(raw));
  const err = raw / 10 ** power;
  const step = (err >= Math.sqrt(50) ? 10 : err >= Math.sqrt(10) ? 5 : err >= Math.SQRT2 ? 2 : 1) * 10 ** power;
  const start = Math.floor(low / step + 1e-9);
  const end = Math.ceil(high / step - 1e-9);
  const gridTicks = Array.from({ length: 2 * (end - start) + 1 },
    (_, i) => +((start + i / 2) * step).toPrecision(12));
  const ticks = gridTicks.filter((_, i) => i % 2 === 0);
  return { ticks, gridTicks, lower: start * step, upper: end * step };
}
