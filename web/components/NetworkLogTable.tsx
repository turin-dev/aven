"use client";

import { memo, useMemo, type ReactNode } from "react";
import { Info } from "lucide-react";
import type { DNSLogLine, NetworkCaptureStatus, NetworkFlowLogLine } from "@/lib/api";
import type { StreamState } from "@/lib/useLogStream";
import { fmtBytes } from "@/lib/format";
import { t, tr } from "@/lib/i18n";
import { LogEmpty, type LogLine } from "./LogTable";
import { cx } from "./ui";
import { StreamTable } from "./StreamTable";

export type NetworkLogRecord = DNSLogLine | NetworkFlowLogLine;

const p2 = (n: number) => String(n).padStart(2, "0");
function fmtTime(t: string) {
  const d = new Date(t);
  return `${d.getFullYear()}-${p2(d.getMonth() + 1)}-${p2(d.getDate())} ${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}`;
}

function fmtMs(ms: number) {
  if (ms >= 1000) return `${(ms / 1000).toFixed(ms >= 10000 ? 0 : 1)}s`;
  return ms >= 10 ? `${Math.round(ms)}ms` : `${ms.toFixed(1)}ms`;
}

const hostPort = (a: string, p: number) => (a.includes(":") ? `[${a}]:${p}` : `${a}:${p}`);

export const PEER_KIND_LABEL: Record<string, string> = {
  service: t("서비스"),
  internet: t("인터넷"),
  edge_proxy: t("엣지 프록시"),
  host: t("호스트"),
  private: t("사설망"),
  unknown: t("알 수 없음"),
};

const FLOW_STATUS_LABEL: Record<string, string> = { ok: t("정상"), refused: t("거부됨"), timeout: t("시간 초과"), reset: t("끊김") };

function failed(r: NetworkLogRecord) {
  return r.kind === "dns" ? r.status === "failed" : r.status === "refused" || r.status === "timeout";
}

/** Plain-text form of a record for the histogram and log download. */
export function networkLogLine(r: NetworkLogRecord, serviceName?: string): LogLine {
  const service = serviceName ?? r.service;
  const stream = failed(r) ? "stderr" : "stdout";
  if (r.kind === "dns") {
    const answers = r.answers.length ? r.answers.join(", ") : "-";
    return { text: `${r.zone} ${r.qtype} ${r.rcode} ${r.qname} ${answers}`, at: Date.parse(r.t), service, ...(r.replica !== undefined && { replica: r.replica }), stream };
  }
  return {
    text: `${r.direction} ${r.protocol} ${hostPort(r.src_addr, r.src_port)} -> ${hostPort(r.dst_addr, r.dst_port)} peer=${r.peer} sent=${r.bytes_sent} received=${r.bytes_received}${r.latency_ms ? ` latency=${r.latency_ms}ms` : ""} ${r.status}${r.flow_state === "active" ? " (active)" : ""}`,
    at: Date.parse(r.t),
    service,
    ...(r.replica !== undefined && { replica: r.replica }),
    stream,
  };
}

function Pill({ bad, children }: { bad: boolean; children: ReactNode }) {
  return (
    <span className={cx("inline-flex h-[18px] shrink-0 items-center justify-center rounded px-1.5 text-xs font-medium", bad ? "bg-red-100 text-red-700" : "bg-green-100 text-green-700")}>
      {children}
    </span>
  );
}
function Time({ value }: { value: string }) {
  const text = fmtTime(value);
  return (
    <time role="cell" data-col="time" dateTime={value} title={text}>
      <span className="stream-date">{text.slice(0, 11)}</span>{text.slice(11)}
    </time>
  );
}

type RowProps = { service: string; showService: boolean; index: number };
const DNSRow = memo(function DNSRow({ r, service, showService, index }: RowProps & { r: DNSLogLine }) {
  const answers = [...(r.cname_chain ?? []), r.answers.length ? r.answers.join(", ") : "—"].join(" → ");
  return (
    <div role="row" aria-rowindex={index + 2} className="stream-grid stream-record"
      title={`${t("리졸버 {resolver}", { resolver: r.resolver })} · ${fmtMs(r.duration_ms)}${r.replica ? ` · ${r.replica}` : ""}`}>
      <Time value={r.t} />
      {showService && <span role="cell" data-col="service" title={service}>{service}</span>}
      <span role="cell" data-col="zone" className={r.zone === "internal" ? "text-blue-700" : undefined}>{r.zone === "internal" ? t("내부") : t("외부")}</span>
      <span role="cell" data-col="query" className="font-semibold text-foreground">{r.qtype}</span>
      <span role="cell" data-col="result"><Pill bad={r.status === "failed"}>{r.rcode}</Pill></span>
      <span role="cell" data-col="name" className="text-foreground" title={r.qname}>{r.qname}</span>
      <span role="cell" data-col="answers" title={answers}>{answers}</span>
    </div>
  );
});
const FlowRow = memo(function FlowRow({ r, service, showService, index }: RowProps & { r: NetworkFlowLogLine }) {
  const src = hostPort(r.src_addr, r.src_port);
  const dst = hostPort(r.dst_addr, r.dst_port);
  const peer = r.peer_kind === "service" ? r.peer : (PEER_KIND_LABEL[r.peer_kind] ?? r.peer);
  const traffic = `↑${fmtBytes(r.bytes_sent)} ↓${fmtBytes(r.bytes_received)}`;
  return (
    <div role="row" aria-rowindex={index + 2} className="stream-grid stream-record"
      title={`${PEER_KIND_LABEL[r.peer_kind] ?? r.peer_kind} · ${t("패킷 {count}", { count: r.packets })} · ${t("지속 {duration}", { duration: fmtMs(r.duration_ms) })}${r.flow_state === "active" ? t(" · 아직 열린 연결") : ""}${r.replica ? ` · ${r.replica}` : ""}`}>
      <Time value={r.t} />
      {showService && <span role="cell" data-col="service" title={service}>{service}</span>}
      <span role="cell" data-col="direction" className={r.direction === "egress" ? "text-blue-700" : "text-yellow-700"}>{r.direction === "egress" ? t("송신") : t("수신")}</span>
      <span role="cell" data-col="protocol" className="uppercase">{r.protocol}</span>
      <span role="cell" data-col="src" title={src}>{src}</span>
      <span role="cell" data-col="dst" title={dst}>{dst}</span>
      <span role="cell" data-col="peer" className="text-foreground" title={peer}>
        {peer}<span className="text-gray-500">:{r.direction === "egress" ? r.dst_port : r.src_port}</span>
      </span>
      <span role="cell" data-col="traffic" title={traffic}>{traffic}</span>
      <span role="cell" data-col="latency">{r.latency_ms ? fmtMs(r.latency_ms) : "—"}</span>
      <span role="cell" data-col="result"><Pill bad={r.status !== "ok"}>{FLOW_STATUS_LABEL[r.status] ?? r.status}</Pill></span>
    </div>
  );
});

export function NetworkLogTable({
  kind,
  records,
  serviceNames,
  state,
  capture,
  emptyText,
  showService = true,
  className,
}: {
  kind: "dns" | "network";
  records: NetworkLogRecord[];
  serviceNames?: Map<string, string>;
  state?: StreamState;
  capture?: NetworkCaptureStatus | null;
  emptyText: string;
  showService?: boolean;
  className?: string;
}) {
  const shown = useMemo(() => records.filter((r) => r.kind === kind), [records, kind]);
  const failures = useMemo(() => shown.filter(failed).length, [shown]);
  const columns: Record<string, string> = { time: t("시간") };
  if (showService) columns["service"] = t("서비스");
  Object.assign(columns, kind === "dns" ? {
    zone: t("영역"), query: t("타입"), result: t("응답 코드"), name: t("이름"), answers: t("응답"),
  } : {
    direction: t("방향"), protocol: "L4", src: t("출발"), dst: t("도착"), peer: t("상대"),
    traffic: t("트래픽"), latency: t("지연"), result: t("상태"),
  });
  const offline = capture && capture.inactive_nodes > 0;

  return (
    <div className={cx("relative flex min-h-0 flex-col bg-background", className)}>
      {offline ? (
        <div role="status" className="mx-6 mb-2 flex items-start gap-2 rounded-md border border-yellow-200 bg-yellow-50 px-3 py-2 text-xs text-yellow-600">
          <Info className="mt-px size-3.5 shrink-0" />
          <span>
            {tr("노드 {count}곳에서 네트워크 로그를 수집하지 못하고 있습니다{reason}. aven-server와 aven-agent는 패킷 캡처를 위해 root 또는 CAP_NET_RAW 권한이 필요합니다.", {
              count: capture.inactive_nodes,
              reason: capture.reason ? <span className="font-mono"> ({capture.reason})</span> : null,
            })}
          </span>
        </div>
      ) : null}
      <StreamTable
        kind={kind}
        columns={columns}
        count={shown.length}
        state={state}
        summary={failures > 0 && <span className="text-red-700">{t("실패 {count}", { count: failures })}</span>}
        empty={<LogEmpty
          title={state === "connecting" ? t("로그를 불러오는 중…") : undefined}
          sub={state === "connecting" ? t("로그를 가져오는 동안 잠시 기다려 주세요.") : emptyText}
        />}
      >
        {(first, end) => shown.slice(first, end).map((r, i) => {
          const service = serviceNames?.get(r.service_id) ?? r.service ?? r.service_id;
          return r.kind === "dns" ? (
            <DNSRow key={r.id} r={r} index={first + i} service={service} showService={showService} />
          ) : (
            <FlowRow key={r.id} r={r} index={first + i} service={service} showService={showService} />
          );
        })}
      </StreamTable>
    </div>
  );
}

/** Filter syntax hint shown under the search box for DNS / network logs. */
export const NETWORK_FILTER_PLACEHOLDER: Record<"dns" | "network", string> = {
  dns: t("DNS 검색 예: @rcode:NXDOMAIN @zone:internal @domain:example.com"),
  network: t("Flow 검색 예: @peer:postgres @port:5432 @direction:egress @status:refused"),
};
