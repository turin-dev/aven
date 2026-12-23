"use client";

import { Select, cx } from "@/components/ui";
import type { AvenNode, ServiceInstance } from "@/lib/api";
import { t } from "@/lib/i18n";
import { FIELD } from "./primitives";

function usedNodes(draft: ServiceInstance, nodes: AvenNode[]) {
  const ids = draft.placement?.length ? draft.placement.map((p) => p.node_id) : [draft.node_id];
  return nodes.filter((n) => ids.includes(n.id));
}

/** The setting only matters on a node with several CPUs; keep it visible while one is set so it can be cleared. */
export const showCpuSocket = (draft: ServiceInstance, nodes: AvenNode[]) =>
  draft.cpu_socket != null || usedNodes(draft, nodes).some((n) => (n.cpu_sockets?.length ?? 0) > 1);

export function CpuSocketField({ draft, nodes, onChange }: { draft: ServiceInstance; nodes: AvenNode[]; onChange: (v: number | null) => void }) {
  const used = usedNodes(draft, nodes);
  // Every node the replicas run on must have the socket.
  const sockets = (used[0]?.cpu_sockets ?? []).filter((s) => used.every((n) => n.cpu_sockets?.some((x) => x.id === s.id)));
  const missing = draft.cpu_socket != null && !sockets.some((s) => s.id === draft.cpu_socket);
  return (
    <Select
      size="sm"
      aria-label={t("CPU 소켓")}
      value={draft.cpu_socket == null ? "" : String(draft.cpu_socket)}
      onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
      className={cx(FIELD, "max-w-[360px]")}
    >
      <option value="">{t("모든 CPU")}</option>
      {sockets.map((s) => (
        <option key={s.id} value={String(s.id)}>
          {used.length === 1 ? t("CPU {id} · {cores}코어 {threads}스레드", { id: s.id, cores: s.cores, threads: s.threads }) : t("CPU {id}", { id: s.id })}
        </option>
      ))}
      {missing && <option value={String(draft.cpu_socket)}>{t("CPU {id} (노드에 없음)", { id: draft.cpu_socket! })}</option>}
    </Select>
  );
}
