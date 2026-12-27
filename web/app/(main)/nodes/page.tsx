"use client";

import { Suspense, useMemo } from "react";
import { useCanvasList } from "@/lib/listQueries";
import { useCtxHref } from "@/lib/nav";
import { useWorkspace } from "@/lib/workspace";
import { NodesView } from "@/components/nodes/NodesView";
import { Button, ErrorBox, PageBody, PageShell } from "@/components/ui";
import { t } from "@/lib/i18n";

function NodesInner() {
  const ws = useWorkspace();
  const href = useCtxHref();
  const envIds = useMemo(() => ws.envs.map(e => e.id), [ws.envs]);
  const canvases = useCanvasList(envIds, false);
  const failed = canvases.filter(c => c.isError && !c.restricted);
  // Unknown placements must not look like a successful count of zero.
  const placed = useMemo(() => {
    if (ws.isPending || ws.error || canvases.some(c => c.isPending || c.isError)) return null;
    const counts: Record<string, number> = {};
    for (const canvas of canvases) {
      for (const service of canvas.data?.services ?? []) {
        const id = service.instance.node_id;
        if (id) counts[id] = (counts[id] ?? 0) + 1;
      }
    }
    return counts;
  }, [canvases, ws.error, ws.isPending]);
  return (
    <PageShell
      title={t("노드")}
      close={{ href: href("/"), label: t("노드 닫기") }}
    >
      <PageBody>
        <ErrorBox error={ws.error} />
        {failed.length > 0 && (
          <div role="alert" className="mb-4 flex flex-wrap items-center justify-between gap-2 text-sm">
            {t("배치 정보를 불러오지 못했습니다.")}
            <Button onClick={() => failed.forEach(c => void c.refetch())}>{t("다시 시도")}</Button>
          </div>
        )}
        <div className="min-w-0">
          <NodesView placedCount={placed} titled={false} />
        </div>
      </PageBody>
    </PageShell>
  );
}

export default function NodesPage() {
  return (
    <Suspense fallback={<div className="dot-grid min-h-full" />}>
      <NodesInner />
    </Suspense>
  );
}
