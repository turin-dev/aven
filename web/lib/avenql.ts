// avenQL API client (docs/avenql.md): run and check queries against one environment.

import { ApiError, request, type ID } from "./api";

export type AvenqlDiagnostic = {
  code: string;
  severity: "error" | "warning";
  message: string;
  /** Character offsets into the query. */
  start: number;
  end: number;
  fix?: { label: string; query: string };
};

export type AvenqlHist = { count: number; sum: number; min: number | null; max: number | null; mean: number | null; p50: number | null; p90: number | null; p99: number | null };

export type AvenqlSeries = { labels: Record<string, string>; values: (number | null | AvenqlHist)[] };

export type AvenqlResult = {
  resultType: "series" | "rows" | "scalar";
  canonical: string;
  from: string;
  until: string;
  warnings: AvenqlDiagnostic[];
  kind?: "Counter" | "UpDownCounter" | "Gauge" | "Histogram";
  unit?: string;
  labels?: string[];
  step?: number;
  window?: number;
  timestamps?: string[];
  series?: AvenqlSeries[];
  source?: string;
  columns?: string[];
  rows?: Record<string, unknown>[];
  olderCursor?: string;
  newerCursor?: string;
  value?: number;
};

export type AvenqlRequest = { query: string; since?: string; until?: string; step?: string; limit?: number; before?: string; after?: string; columns?: string[] };

export type AvenqlSchema = {
  sources: { name: string; description: string; event_unit: string; fields: { name: string; label: boolean; number: boolean; unit?: string; values?: string[] }[]; custom_fields: boolean; message_search: boolean; filter_on?: string }[];
  metrics: { name: string; kind: string; unit: string; labels: string[]; description: string }[];
  services: string[];
};

const enc = encodeURIComponent;

export const avenqlApi = {
  query: (eid: ID, body: AvenqlRequest) => request<AvenqlResult>("POST", `/environments/${enc(eid)}/avenql/query`, body),
  schema: (eid: ID) => request<AvenqlSchema>("GET", `/environments/${enc(eid)}/avenql/schema`),
};

/** The diagnostics of a refused query, or null for other errors. */
export function queryDiagnostics(err: unknown): AvenqlDiagnostic[] | null {
  if (!(err instanceof ApiError)) return null;
  const data = err.data as { diagnostics?: AvenqlDiagnostic[] } | undefined;
  return data?.diagnostics?.length ? data.diagnostics : null;
}

const BYTES: Record<string, number> = { By: 1, kB: 1e3, MB: 1e6, GB: 1e9, TB: 1e12, KiB: 1024, MiB: 1024 ** 2, GiB: 1024 ** 3, TiB: 1024 ** 4 };

function compact(v: number) {
  const a = Math.abs(v);
  if (a >= 1e9) return `${+(v / 1e9).toPrecision(3)}G`;
  if (a >= 1e6) return `${+(v / 1e6).toPrecision(3)}M`;
  if (a >= 1e4) return `${+(v / 1e3).toPrecision(3)}k`;
  if (a >= 100 || v === Math.trunc(v)) return String(Math.round(v * 100) / 100);
  return String(+v.toPrecision(3));
}

function binaryBytes(b: number) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (Math.abs(b) >= 1024 && i < units.length - 1) {
    b /= 1024;
    i++;
  }
  return `${+b.toPrecision(3)} ${units[i]}`;
}

/** Formats a value in the result's unit (bytes are scaled, counts keep their {unit}). */
export function formatValue(v: number, unit = ""): string {
  const [num = "", per] = unit.split("/");
  const factor = BYTES[num];
  if (typeof factor === "number") return binaryBytes(v * factor) + (per ? `/${per}` : "");
  if (unit === "%") return `${+v.toPrecision(3)}%`;
  if (!unit) return compact(v);
  return `${compact(v)} ${unit.replace(/[{}]/g, "")}`;
}

/** Name of a series in charts and legends: its label values, or the whole query when it has none. */
export function seriesName(labels: Record<string, string>, names: string[]): string {
  if (!names.length) return "";
  return names.map((n) => (names.length === 1 ? labels[n] || "—" : `${n}=${labels[n] || "—"}`)).join(" · ");
}
