"use client";

import { Suspense, useEffect, useMemo, useState, type KeyboardEvent } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, Braces, Play } from "lucide-react";
import { useWorkspace } from "@/lib/workspace";
import { useCtxHref } from "@/lib/nav";
import { avenqlApi, formatValue, queryDiagnostics, seriesName, type AvenqlDiagnostic, type AvenqlHist, type AvenqlResult } from "@/lib/avenql";
import { Legend, LineChart, seriesColor, type Series } from "@/components/charts/LineChart";
import { Button, Dialog, EmptyState, ErrorBox, Menu, MenuItem, Segmented, Spinner, cx } from "@/components/ui";
import { t } from "@/lib/i18n";

const RANGES = [
  { value: "15m", label: t("15분") },
  { value: "1h", label: t("1시간") },
  { value: "6h", label: t("6시간") },
  { value: "24h", label: t("24시간") },
  { value: "7d", label: t("7일") },
] as const;
type Range = (typeof RANGES)[number]["value"];

const EXAMPLES = [
  { label: t("오류 로그"), query: "logs{level=error}" },
  { label: t("상태 코드별 초당 요청"), query: "http rollup count by http_status_class | rate" },
  { label: t("서비스별 p99 응답 시간"), query: "http rollup histogram(total_duration) by service | p99" },
  { label: t("서비스별 CPU 코어"), query: "metric aven.cpu.time | rate" },
  { label: t("메모리 한도 대비 사용률"), query: "((metric aven.memory.usage) / (metric aven.memory.limit)) | to %" },
  { label: t("실패한 DNS 조회"), query: "dns{status=failed} rollup count by qname" },
  { label: t("오류가 난 trace"), query: "traces{status=error}" },
];

type HistStat = "p50" | "p99" | "mean";

function QueryInner() {
  const ws = useWorkspace();
  const eid = ws.env?.id;
  const params = useSearchParams();
  const router = useRouter();
  const href = useCtxHref();
  const range = (RANGES.find((r) => r.value === params.get("range"))?.value ?? "1h") as Range;
  const whole = params.get("step") === "0";
  const submitted = params.get("q") ?? "";
  const [text, setText] = useState(submitted);
  const [schemaOpen, setSchemaOpen] = useState(false);

  useEffect(() => setText(submitted), [submitted]);

  const go = (patch: { q?: string; range?: Range; whole?: boolean }) => {
    const next = { q: patch.q ?? submitted, range: patch.range ?? range, whole: patch.whole ?? whole };
    router.replace(href("/query/", { q: next.q || null, range: next.range === "1h" ? null : next.range, step: next.whole ? "0" : null }), { scroll: false });
  };
  const run = (query = text) => {
    const next = query.trim();
    if (!eid || !next || result.isFetching) return;
    // Bumping a counter before the URL changed also executed the previous query.
    if (next === submitted) void result.refetch();
    else go({ q: next });
  };
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (!e.nativeEvent.isComposing && e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      run();
    }
  };

  const result = useQuery({
    queryKey: ["avenql", eid, submitted, range, whole],
    queryFn: () => avenqlApi.query(eid!, { query: submitted, since: range, ...(whole && { step: "0" }) }),
    enabled: !!eid && !!submitted.trim(),
    retry: false,
  });
  const diagnostics = queryDiagnostics(result.error);
  const applyFix = (q: string) => {
    setText(q);
    run(q);
  };

  return (
    <div className="min-h-full bg-background">
      <div className="console-content">
        <div className="console-heading">
          <h1 className="text-[23px] font-bold tracking-tight">{t("쿼리")}</h1>
          <span className="text-sm text-gray-500">{t("{env} 환경", { env: ws.env?.name ?? "" })}</span>
          <div className="ml-auto flex flex-wrap items-center gap-2">
            <Segmented label={t("기간")} value={range} options={RANGES.map((r) => ({ value: r.value, label: r.label }))} onChange={(v) => go({ range: v })} />
            <Segmented
              label={t("점 간격")}
              value={whole ? "whole" : "auto"}
              options={[
                { value: "auto", label: t("시간별") },
                { value: "whole", label: t("기간 전체") },
              ]}
              onChange={(v) => go({ whole: v === "whole" })}
            />
          </div>
        </div>

        <div className="query-editor mt-6 overflow-hidden rounded-md border border-gray-300 bg-background focus-within:border-pink-500">
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={onKeyDown}
            spellCheck={false}
            rows={Math.min(8, Math.max(3, text.split("\n").length))}
            aria-label={t("avenQL 쿼리")}
            placeholder="http{service=api http_status>=500} rollup count by path | rate"
            className="block w-full resize-y rounded-t-lg bg-transparent px-4 py-3 font-mono text-sm outline-none placeholder:text-gray-400"
          />
          <div className="flex flex-wrap items-center gap-2 border-t border-gray-200 bg-gray-50 px-3 py-2">
            <Button variant="primary" size="sm" onClick={() => run()} disabled={!eid || !text.trim()} loading={result.isFetching}>
              <Play />
              {t("실행")}
            </Button>
            <span className="text-xs text-gray-500">Ctrl/⌘ + Enter</span>
            <div className="ml-auto flex items-center gap-2">
              <Menu
                label={t("예시 쿼리")}
                trigger={(p) => (
                  <Button variant="outline" size="sm" {...p}>
                    <Braces />
                    {t("예시")}
                  </Button>
                )}
              >
                {(close) =>
                  EXAMPLES.map((ex) => (
                    <MenuItem
                      key={ex.query}
                      onSelect={() => {
                        applyFix(ex.query);
                        close();
                      }}
                    >
                      <span className="flex flex-col">
                        <span>{ex.label}</span>
                        <span className="font-mono text-xs text-gray-500">{ex.query}</span>
                      </span>
                    </MenuItem>
                  ))
                }
              </Menu>
              <Button variant="outline" size="sm" onClick={() => setSchemaOpen(true)} disabled={!eid}>
                <BookOpen />
                {t("스키마")}
              </Button>
            </div>
          </div>
        </div>

        <div className="mt-4">
          {ws.error ? (
            <ErrorBox error={ws.error} />
          ) : diagnostics ? (
            <Diagnostics query={submitted} items={diagnostics} onFix={applyFix} />
          ) : result.error ? (
            <ErrorBox error={result.error} />
          ) : !submitted.trim() ? (
            <EmptyState icon={<Braces className="size-6" />} title={t("쿼리를 실행하세요")}>
              {t("메트릭, 로그, HTTP 요청, DNS 조회, 연결, span, trace를 avenQL로 읽습니다. 예시에서 시작해 보세요.")}
            </EmptyState>
          ) : result.isPending ? (
            <div className="flex justify-center py-16">
              <Spinner />
            </div>
          ) : result.data && eid ? (
            <ResultView result={result.data} eid={eid} />
          ) : null}
        </div>
      </div>
      {eid && <SchemaDialog open={schemaOpen} onClose={() => setSchemaOpen(false)} eid={eid} />}
    </div>
  );
}

/** Problems with a caret under the part of the query they are about, and a button that applies the fix. */
function Diagnostics({ query, items, onFix }: { query: string; items: AvenqlDiagnostic[]; onFix?: (q: string) => void }) {
  const chars = Array.from(query);
  return (
    <ul className="space-y-2">
      {items.map((d, i) => {
        const start = Math.min(d.start, chars.length);
        let lineStart = start;
        while (lineStart > 0 && chars[lineStart - 1] !== "\n") lineStart--;
        let lineEnd = start;
        while (lineEnd < chars.length && chars[lineEnd] !== "\n") lineEnd++;
        const line = chars.slice(lineStart, lineEnd).join("");
        const width = Math.max(1, Math.min(d.end, lineEnd) - start);
        const error = d.severity === "error";
        return (
          <li key={i} role={error ? "alert" : undefined} className={cx("rounded-md p-3 text-sm", error ? "bg-danger-surface text-danger" : "bg-warn-surface text-warn")}>
            <div>
              <span className="font-mono text-xs font-semibold">{d.code}</span> {d.message}
            </div>
            {line && (
              <pre className="mt-2 overflow-x-auto font-mono text-xs text-foreground">
                {line}
                {"\n"}
                <span className={error ? "text-danger" : "text-warn"}>{" ".repeat(start - lineStart) + "^".repeat(width)}</span>
              </pre>
            )}
            {d.fix && onFix && (
              <Button variant="outline" size="sm" className="mt-2" onClick={() => onFix(d.fix!.query)}>
                {d.fix.label}
                <span className="font-mono text-xs text-gray-500">{d.fix.query}</span>
              </Button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function ResultView({ result, eid }: { result: AvenqlResult; eid: string }) {
  return (
    <div className="space-y-3">
      {result.warnings.length > 0 && <Diagnostics query={result.canonical} items={result.warnings} />}
      {result.resultType === "scalar" ? (
        <div className="rounded-lg border border-gray-200 px-6 py-8 text-center">
          <div className="text-4xl font-semibold tabular-nums">{result.value === undefined ? "—" : formatValue(result.value, result.unit)}</div>
        </div>
      ) : result.resultType === "rows" ? (
        <RowsView first={result} eid={eid} />
      ) : (
        <SeriesView result={result} />
      )}
    </div>
  );
}

function SeriesView({ result }: { result: AvenqlResult }) {
  const [stat, setStat] = useState<HistStat>("p99");
  const hist = result.kind === "Histogram";
  const series: Series[] = useMemo(() => {
    const times = (result.timestamps ?? []).map((ts) => Date.parse(ts));
    const numberOf = (v: number | null | AvenqlHist) => (v !== null && typeof v === "object" ? v[stat] : v);
    return (result.series ?? []).map((s, i) => ({
      name: seriesName(s.labels, result.labels ?? []) || result.canonical,
      color: seriesColor(i),
      points: s.values.flatMap((v, j) => {
        const n = numberOf(v);
        const time = times[j];
        return n === null || time === undefined || !Number.isFinite(time) ? [] : [{ t: time, v: n }];
      }),
    }));
  }, [result, stat]);
  // Count units ({request}/s) are long for the y-axis; the line above the chart names them.
  const format = (v: number) => formatValue(v, result.unit?.startsWith("{") ? "" : result.unit);
  const summary = [result.kind, result.unit || null, result.step ? t("{step} 간격", { step: fmtStep(result.step) }) : null].filter(Boolean).join(" · ");

  if (!result.series?.length)
    return (
      <EmptyState icon={<Braces className="size-6" />} title={t("결과가 없습니다")}>
        {t("이 기간에 맞는 데이터가 없습니다. 기간을 넓히거나 필터를 바꿔 보세요.")}
      </EmptyState>
    );

  const header = (
    <div className="mb-3 flex items-center gap-3 text-xs text-gray-500">
      <span>{summary}</span>
      {hist && (
        <Segmented
          size="sm"
          label={t("분포 값")}
          value={stat}
          onChange={setStat}
          options={[
            { value: "p50", label: "p50" },
            { value: "p99", label: "p99" },
            { value: "mean", label: t("평균") },
          ]}
        />
      )}
    </div>
  );

  if ((result.timestamps ?? []).length === 1) {
    const ranked = series.map((s) => ({ name: s.name, v: s.points[0]?.v ?? null }));
    const top = Math.max(...ranked.map((r) => r.v ?? 0), 0) || 1;
    return (
      <section className="border-y border-gray-200 py-5">
        {header}
        <ul className="space-y-1.5">
          {ranked.map((r) => (
            <li key={r.name} className="grid grid-cols-[minmax(0,1fr)_minmax(0,2fr)_auto] items-center gap-3 text-sm">
              <span className="truncate font-mono text-xs" title={r.name}>
                {r.name}
              </span>
              <span className="h-2 rounded-full bg-gray-100">
                <span className="block h-2 rounded-full bg-(--chart-1)" style={{ width: `${r.v === null ? 0 : Math.max(1, (r.v / top) * 100)}%` }} />
              </span>
              <span className="text-right tabular-nums">{r.v === null ? "—" : format(r.v)}</span>
            </li>
          ))}
        </ul>
      </section>
    );
  }

  return (
    <section className="border-y border-gray-200 py-5">
      {header}
      <LineChart series={series} format={format} height={280} area={false} />
      <div className="mt-3">
        <Legend series={series} className="px-0" />
      </div>
    </section>
  );
}

/** 30s, 5m, 1h, 1h30m, 2d. */
function fmtStep(seconds: number) {
  const parts: [number, string][] = [
    [86400, "d"],
    [3600, "h"],
    [60, "m"],
    [1, "s"],
  ];
  let rest = Math.round(seconds);
  let out = "";
  for (const [size, unit] of parts) {
    if (rest >= size) {
      out += String(Math.floor(rest / size)) + unit;
      rest %= size;
    }
  }
  return out || "0s";
}

const pad = (n: number, w = 2) => String(n).padStart(w, "0");
function fmtTimestamp(iso: string) {
  const d = new Date(iso);
  return `${d.getMonth() + 1}/${d.getDate()} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

function cell(column: string, v: unknown) {
  if (v === null || v === undefined || v === "") return "—";
  if (column === "timestamp" && typeof v === "string") return fmtTimestamp(v);
  if (typeof v === "number") return formatValue(v);
  if (typeof v === "string") return v;
  return JSON.stringify(v);
}

/** Event rows, newest first. The button at the bottom loads the page before the last one. */
function RowsView({ first, eid }: { first: AvenqlResult; eid: string }) {
  const [pages, setPages] = useState<AvenqlResult[]>([first]);
  const [open, setOpen] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    setPages([first]);
    setOpen(null);
    setError(null);
  }, [first]);
  const rows = pages.flatMap((p) => p.rows ?? []);
  const columns = first.columns ?? [];
  const older = pages.at(-1)?.olderCursor;
  const loadOlder = async () => {
    if (!older || loading) return;
    setLoading(true);
    setError(null);
    try {
      const page = await avenqlApi.query(eid, { query: first.canonical, since: first.from, until: first.until, before: older });
      setPages((ps) => [...ps, page]);
    } catch (e) {
      setError(e);
    } finally {
      setLoading(false);
    }
  };
  if (rows.length === 0)
    return (
      <EmptyState icon={<Braces className="size-6" />} title={t("이벤트가 없습니다")}>
        {t("이 기간에 맞는 {source} 이벤트가 없습니다. 기간을 넓히거나 필터를 바꿔 보세요.", { source: first.source ?? "" })}
      </EmptyState>
    );
  return (
    <section className="overflow-hidden rounded-lg border border-gray-200">
      <div className="overflow-x-auto">
        <table className="w-full font-mono text-xs">
          <thead className="bg-secondaryBg text-left text-neutral-secondary">
            <tr>
              {columns.map((c) => (
                <th key={c} scope="col" className="whitespace-nowrap px-3 py-1.5 font-medium">
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <RowItem key={i} row={r} columns={columns} open={open === i} onToggle={() => setOpen(open === i ? null : i)} />
            ))}
          </tbody>
        </table>
      </div>
      <div className="flex items-center gap-3 border-t border-gray-200 bg-gray-50 px-3 py-2 text-xs text-gray-500">
        <span>{t("이벤트 {count}개, 최신 것부터", { count: rows.length })}</span>
        {older && (
          <Button variant="outline" size="sm" className="ml-auto" onClick={loadOlder} loading={loading}>
            {t("이전 이벤트 더 보기")}
          </Button>
        )}
      </div>
      {error ? <ErrorBox error={error} className="m-3" /> : null}
    </section>
  );
}

function RowItem({ row, columns, open, onToggle }: { row: Record<string, unknown>; columns: string[]; open: boolean; onToggle: () => void }) {
  return (
    <>
      <tr onClick={onToggle} aria-expanded={open} className={cx("cursor-pointer border-t border-gray-100 hover:bg-gray-50", open && "bg-gray-50")}>
        {columns.map((c) => {
          const v = cell(c, row[c]);
          return (
            <td key={c} title={v} className={cx("max-w-[480px] truncate whitespace-nowrap px-3 py-1", c === "level" && row[c] === "error" && "text-danger")}>
              {v}
            </td>
          );
        })}
      </tr>
      {open && (
        <tr className="bg-gray-50">
          <td colSpan={columns.length} className="px-3 pb-3">
            <pre className="whitespace-pre-wrap break-all text-xs">{JSON.stringify(row, null, 2)}</pre>
          </td>
        </tr>
      )}
    </>
  );
}

function SchemaDialog({ open, onClose, eid }: { open: boolean; onClose: () => void; eid: string }) {
  const schema = useQuery({ queryKey: ["avenql-schema", eid], queryFn: () => avenqlApi.schema(eid), enabled: open });
  return (
    <Dialog open={open} onClose={onClose} title={t("avenQL 스키마")} description={t("이 환경에서 읽을 수 있는 메트릭과 이벤트 소스입니다.")}
      wide
      footer={<Button onClick={onClose}>{t("닫기")}</Button>}
    >
      {schema.error ? (
        <ErrorBox error={schema.error} />
      ) : !schema.data ? (
        <Spinner />
      ) : (
        <div className="max-h-[60vh] space-y-5 overflow-y-auto text-sm">
          <section>
            <h3 className="mb-2 font-semibold">{t("이벤트 소스")}</h3>
            <ul className="space-y-2">
              {schema.data.sources.map((s) => (
                <li key={s.name}>
                  <span className="font-mono font-semibold">{s.name}</span> <span className="text-gray-500">{s.description}</span>
                  <div className="mt-0.5 font-mono text-xs text-gray-600">
                    {s.fields.map((f) => (f.number && f.unit ? `${f.name} (${f.unit})` : f.name)).join(", ")}
                    {s.custom_fields && ", @…"}
                  </div>
                </li>
              ))}
            </ul>
          </section>
          <section>
            <h3 className="mb-2 font-semibold">{t("메트릭")}</h3>
            <ul className="space-y-1">
              {schema.data.metrics.map((m) => (
                <li key={m.name}>
                  <span className="font-mono">metric {m.name}</span>{" "}
                  <span className="text-xs text-gray-500">
                    {m.kind} · {m.unit} · {m.description}
                  </span>
                </li>
              ))}
            </ul>
          </section>
          <section>
            <h3 className="mb-2 font-semibold">{t("서비스")}</h3>
            <p className="font-mono text-xs">{schema.data.services.join(", ") || "—"}</p>
          </section>
        </div>
      )}
    </Dialog>
  );
}

export default function QueryPage() {
  return (
    <Suspense fallback={<div className="h-full bg-background" />}>
      <QueryInner />
    </Suspense>
  );
}
