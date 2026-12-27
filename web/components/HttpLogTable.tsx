"use client";

import { memo, useMemo } from "react";
import { IntentLink } from "./IntentLink";
import { Waypoints } from "lucide-react";
import type { HttpLogLine } from "@/lib/api";
import type { StreamState } from "@/lib/useLogStream";
import { LogEmpty, makeFilter } from "./LogTable";
import { fmtBytes } from "@/lib/format";
import { useCtxHref } from "@/lib/nav";
import { cx } from "./ui";
import { StreamTable } from "./StreamTable";
import { t } from "@/lib/i18n";

const p2 = (n: number) => String(n).padStart(2, "0");
function fmt(time: string) {
  const d = new Date(time);
  return `${d.getFullYear()}-${p2(d.getMonth() + 1)}-${p2(d.getDate())} ${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}`;
}

export function statusClass(s: number) {
  if (s >= 500) return "bg-red-100 text-red-700";
  if (s >= 400) return "bg-yellow-100 text-yellow-700";
  if (s >= 300) return "bg-blue-100 text-blue-700";
  return "bg-green-100 text-green-700";
}


function fmtMs(ms: number) {
  if (ms >= 1000) return `${(ms / 1000).toFixed(ms >= 10000 ? 0 : 1)}s`;
  return ms >= 10 ? `${Math.round(ms)}ms` : `${ms.toFixed(1)}ms`;
}

const Row = memo(function Row({ l, index }: { l: HttpLogLine; index: number }) {
  const href = useCtxHref();
  const time = fmt(l.t);
  return (
    <div role="row" aria-rowindex={index + 2} className="stream-grid stream-record" title={`${l.client_ip} · ${l.user_agent}`}>
      <time role="cell" data-col="time" dateTime={l.t} title={time}>
        <span className="stream-date">{time.slice(0, 11)}</span>{time.slice(11)}
      </time>
      <span role="cell" data-col="method" className="font-semibold uppercase text-foreground">{l.method}</span>
      <span role="cell" data-col="code">
        <span className={cx("inline-flex h-[18px] w-[38px] items-center justify-center rounded text-xs font-medium", statusClass(l.status))}>
          {l.status}
        </span>
      </span>
      <span role="cell" data-col="path" className="text-foreground" title={l.host + l.path}>
        <span className="stream-host text-gray-500">{l.host}</span>{l.path}
      </span>
      <span role="cell" data-col="duration" className={l.duration_ms >= 500 ? "text-yellow-700" : "text-gray-600"}>{fmtMs(l.duration_ms)}</span>
      <span role="cell" data-col="bytes">{fmtBytes(l.bytes)}</span>
      <span role="cell" data-col="client">{l.client_ip}</span>
      <span role="cell" data-col="trace">
        {l.trace_id && (
          <IntentLink href={href("/traces/", { trace: l.trace_id })} aria-label={t("trace 보기")} title={t("trace 보기")}
            className="inline-flex size-6 items-center justify-center rounded text-gray-600 hover:text-pink-600 focus-visible:-outline-offset-2">
            <Waypoints className="size-3.5" />
          </IntentLink>
        )}
      </span>
    </div>
  );
});

export type NetworkLogKind = "http" | "dns" | "network";

export function NetworkLogKinds({ value, onChange }: { value: NetworkLogKind; onChange: (v: NetworkLogKind) => void }) {
  const kinds: [NetworkLogKind, string][] = [
    ["http", "HTTP"],
    ["dns", "DNS"],
    ["network", "Network Flow"],
  ];
  return (
    <div role="radiogroup" aria-label={t("네트워크 로그 종류")} dir="ltr" className="flex max-w-max rounded-md text-gray-600">
      {kinds.map(([id, label], i) => (
        <button
          key={id}
          type="button"
          role="radio"
          aria-checked={value === id}
          data-state={value === id ? "on" : "off"}
          onClick={() => onChange(id)}
          tabIndex={id === value ? 0 : -1}
          onKeyDown={event => {
            const delta = event.key === "ArrowRight" || event.key === "ArrowDown" ? 1
              : event.key === "ArrowLeft" || event.key === "ArrowUp" ? -1 : 0;
            if (!delta) return;
            event.preventDefault();
            const next = (i + delta + kinds.length) % kinds.length;
            const target = kinds[next];
            if (!target) return;
            onChange(target[0]);
            event.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus();
          }}
          className={cx(
            "relative flex h-[34px] shrink-0 cursor-pointer items-center justify-center whitespace-nowrap border border-gray-300 bg-secondaryBg px-3 py-2 text-sm focus:outline-none focus-visible:z-[100] focus-visible:ring-2 focus-visible:ring-pink-500",
            i === 0 ? "rounded-l-md" : "-ml-px",
            i === kinds.length - 1 && "rounded-r-md",
            value === id ? "z-50 bg-pink-50 font-medium text-pink-600" : "text-gray-500 hover:text-foreground",
          )}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

export function HttpLogTable({
  lines,
  state,
  filter,
  emptyText,
  className,
}: {
  lines: HttpLogLine[];
  state?: StreamState | undefined;
  filter: string;
  emptyText: string;
  className?: string;
}) {
  const pred = useMemo(() => makeFilter(filter), [filter]);
  const shown = useMemo(
    () => (filter.trim() ? lines.filter((l) => pred(`${l.method} ${l.status} ${l.host}${l.path} ${l.client_ip} ${l.user_agent}`)) : lines),
    [lines, pred, filter],
  );
  const errors = useMemo(() => shown.filter(l => l.status >= 500).length, [shown]);
  return (
    <div className={cx("relative flex min-h-0 min-w-0 flex-col bg-background", className)}>
      <StreamTable
        kind="http"
        columns={{ time: t("시간"), method: t("메서드"), code: t("상태"), path: t("경로"), duration: t("소요"),
          bytes: t("크기"), client: t("클라이언트"), trace: t("trace 보기") }}
        count={shown.length}
        state={state}
        summary={errors > 0 && <span className="text-red-700">5xx {errors}</span>}
        empty={<LogEmpty
          title={lines.length && filter.trim() ? t("이 필터에 맞는 요청이 없습니다") : state === "connecting" ? t("로그를 불러오는 중…") : undefined}
          sub={lines.length && filter.trim() ? undefined : state === "connecting" ? t("로그를 가져오는 동안 잠시 기다려 주세요.") : emptyText}
        />}
      >
        {(first, end) => shown.slice(first, end).map((line, i) => (
          <Row key={first + i} index={first + i} l={line} />
        ))}
      </StreamTable>
    </div>
  );
}
