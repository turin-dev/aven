import type { DeployLogLine } from "./api";
import { TS_RE, fromUtcHms, levelOf, stripAnsi, type Level } from "./logs";

export type LogLine = {
  text: string;
  service?: string;
  at?: number;
  replica?: string;
  stream?: "stdout" | "stderr";
};
export type LogRow = {
  ts: number | null;
  carried: boolean;
  relative: boolean;
  body: string;
  plain: string;
  level: Level;
  service: string | undefined;
  replica: string | undefined;
  stream: string | undefined;
};

// useParsedLines preserves the identity of retained SSE records. A weak key
// lets the rolling buffer evict a record and its derived data together.
const converted = new WeakMap<DeployLogLine, LogLine>();
export function streamLogLine(record: DeployLogLine, service?: string): LogLine {
  const cached = converted.get(record);
  if (cached && cached.service === service) return cached;
  const line: LogLine = {
    text: record.msg,
    at: Date.parse(record.t),
    replica: record.replica,
    stream: record.stream,
    ...(service !== undefined && { service }),
  };
  converted.set(record, line);
  return line;
}

export function createRowReader() {
  const cache = new WeakMap<LogLine, LogRow>();
  return (lines: readonly LogLine[], base: Date): LogRow[] => {
    // An HH:MM:SS prefix is relative to the deployment date. Reuse absolute
    // timestamps across updates, but never carry a trimmed timestamp forward.

    let last: number | null = null;
    return lines.map(line => {
      const existing = cache.get(line);
      // fromUtcHms maps a normal clock time to the UTC day of base or
      // its successor; compare the computed time only for prefixed lines.
      if (existing && !existing.relative && (!existing.carried || existing.ts === last)) {
        last = existing.ts;
        return existing;
      }
      const match = TS_RE.exec(line.text);
      const carried = !match && !line.at;
      if (match?.[1]) last = fromUtcHms(base, match[1]).getTime();
      else if (line.at) last = line.at;
      if (existing?.relative && existing.ts === last) return existing;
      const body = match?.[2] ?? line.text;
      const plain = stripAnsi(body);
      const level = levelOf(plain);
      const row: LogRow = {
        ts: last, carried, relative: !!match, body, plain,
        level: level === "info" && line.stream === "stderr" && /\bwarn/i.test(plain) ? "warn" : level,
        service: line.service, replica: line.replica, stream: line.stream,
      };
      cache.set(line, row);
      return row;
    });
  };
}

const errors = new WeakMap<LogLine, boolean>();
export function logHistogram(lines: readonly LogLine[], buckets: number) {
  let t0 = Infinity;
  let t1 = -Infinity;
  for (const { at } of lines) {
    if (!at || !Number.isFinite(at)) continue;
    t0 = Math.min(t0, at);
    t1 = Math.max(t1, at);
  }
  if (!Number.isFinite(t0) || !Number.isInteger(buckets) || buckets < 1) return null;
  t1 = Math.max(t1, t0 + 1);
  const span = (t1 - t0) / buckets;
  const bins = Array.from({ length: buckets }, () => ({ n: 0, err: 0 }));
  let max = 1;
  for (const line of lines) {
    if (!line.at || !Number.isFinite(line.at)) continue;
    const bin = bins[Math.min(buckets - 1, Math.floor((line.at - t0) / span))];
    if (!bin) continue;
    max = Math.max(max, ++bin.n);
    let error = errors.get(line);
    if (error === undefined) {
      error = line.stream === "stderr" || levelOf(line.text) === "error";
      errors.set(line, error);
    }
    if (error) bin.err++;
  }
  return { t0, t1, bins, max };
}
