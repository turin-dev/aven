"use client";

import type { CSSProperties, ReactNode } from "react";
import { ArrowDown, ArrowUp } from "lucide-react";
import type { StreamState } from "@/lib/useLogStream";
import { t } from "@/lib/i18n";
import { cx } from "./ui";
import { useTailWindow } from "./useTailWindow";

type Props = {
  kind: "http" | "dns" | "network";
  columns: Record<string, string>;
  count: number;
  state: StreamState | undefined;
  summary?: ReactNode;
  empty: ReactNode;
  children: (first: number, end: number) => ReactNode;
};

/** A shared viewport keeps the time and status columns aligned and the scroll
 * controls out of the data. Compact rows expose their column names to readers
 * without taking up another line of visible headings. */
export function StreamTable({ kind, columns, count, state, summary, empty, children }: Props) {
  const win = useTailWindow(count, 28, 60);
  const title = kind === "http" ? "HTTP" : kind === "dns" ? "DNS" : "Network Flow";
  const jump = "flex size-8 items-center justify-center rounded-md text-gray-600 hover:bg-gray-100 hover:text-foreground";
  return (
    <div className="stream-table flex min-h-0 min-w-0 flex-1 flex-col" data-kind={kind} data-compact={win.compact}
      style={{ "--stream-row": win.rowH + "px" } as CSSProperties}>
      <div className="flex min-h-9 shrink-0 items-center gap-2 border-b border-gray-200 px-3 text-xs text-gray-600">
        {state && <span aria-hidden className={cx("size-1.5 rounded-full", state === "open" ? "bg-green-600" : state === "error" ? "bg-red-600" : "bg-gray-400")} />}
        <span className="font-medium">{title}</span>
        <span className="tabular-nums">{t("{count}건", { count })}</span>
        {summary}
        {win.canScroll && (
          <div className="ml-auto flex items-center">
            <button type="button" aria-label={t("맨 위로")} onClick={win.toTop} className={jump}>
              <ArrowUp className="size-4" />
            </button>
            <button type="button" aria-label={t("맨 아래로")} onClick={win.follow} className={cx(jump, !win.stick && "text-pink-600")}>
              <ArrowDown className="size-4" />
            </button>
          </div>
        )}
      </div>
      <div role="table" aria-label={title} aria-rowcount={Math.max(1, count) + 1} className="flex min-h-0 flex-1 flex-col">
        <div role="row" className={win.compact ? "sr-only" : "stream-grid stream-head"}>
          {Object.entries(columns).map(([field, text]) => (
            <span role="columnheader" key={field} data-col={field}>{text}</span>
          ))}
        </div>
        <div ref={win.ref} role="rowgroup" tabIndex={0} data-noscroll onScroll={win.onScroll}
          className="min-h-0 flex-1 overflow-y-auto [overflow-anchor:none] focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-pink-600">
          {count ? (
            <div role="presentation" style={{ paddingTop: win.padTop, paddingBottom: win.padBottom }}>
              {children(win.first, win.end)}
            </div>
          ) : (
            <div role="row" className="h-full"><div role="cell" aria-colspan={Object.keys(columns).length} className="h-full">{empty}</div></div>
          )}
        </div>
      </div>
    </div>
  );
}
