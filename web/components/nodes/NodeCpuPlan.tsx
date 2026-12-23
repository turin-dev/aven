"use client";

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button, Dialog, ErrorBox, Input } from "@/components/ui";
import { api, type AvenNode, type NodeCPUPlan } from "@/lib/api";
import { countCpus } from "@/lib/cpuList";
import { t } from "@/lib/i18n";
import { qk } from "@/lib/queries";

const EMPTY: NodeCPUPlan = { build: "", services: "" };

/** 노드 메뉴 › CPU 나누기: 이미지 빌드와 서비스가 쓸 CPU를 따로 정한다. */
export function NodeCpuPlanDialog({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<NodeCPUPlan>(node?.cpu_plan ?? EMPTY);
  const [prev, setPrev] = useState(node);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  if (prev !== node) {
    setPrev(node);
    setDraft(node?.cpu_plan ?? EMPTY);
    setError(null);
  }
  const sockets = node?.cpu_sockets ?? [];
  const save = async () => {
    if (!node || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.updateNode(node.id, { cpu_plan: draft });
      await qc.invalidateQueries({ queryKey: qk.nodes });
      onClose();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const field = (key: keyof NodeCPUPlan, label: string) => {
    const n = draft[key].trim() ? countCpus(draft[key]) : null;
    return (
      <div className="space-y-1.5">
        <div className="text-sm font-medium">{label}</div>
        <Input mono value={draft[key]} placeholder={t("모든 CPU")} aria-label={label} onChange={(e) => setDraft({ ...draft, [key]: e.target.value })} />
        <div className="flex min-h-7 flex-wrap items-center gap-2 text-xs text-gray-500">
          {sockets.length > 1 &&
            sockets.map((s) => (
              <Button key={s.id} size="sm" variant="outline" onClick={() => setDraft({ ...draft, [key]: s.cpus })}>
                {t("CPU {id}", { id: s.id })}
              </Button>
            ))}
          {n != null && <span>{t("{count}스레드", { count: n })}</span>}
        </div>
      </div>
    );
  };
  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("{name} CPU 나누기", { name: node?.name ?? "" })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("취소")}
          </Button>
          <Button variant="primary" loading={busy} onClick={save}>
            {t("저장")}
          </Button>
        </>
      }
    >
      <div className="space-y-4 pt-1">
        <p className="text-sm text-gray-600">{t("빌드가 서비스를 느리게 하지 않도록 쓸 CPU를 나눕니다. 비우면 모든 CPU를 씁니다. 빌드는 다음 빌드부터, 서비스는 다음 배포부터 적용됩니다.")}</p>
        {sockets.length > 0 && (
          <ul className="space-y-0.5 text-xs text-gray-500">
            {sockets.map((s) => (
              <li key={s.id}>
                {t("CPU {id} · {cores}코어 {threads}스레드", { id: s.id, cores: s.cores, threads: s.threads })} · <span className="font-mono">{s.cpus}</span>
              </li>
            ))}
          </ul>
        )}
        {field("build", t("빌드용 CPU"))}
        {field("services", t("서비스용 CPU"))}
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Dialog>
  );
}
