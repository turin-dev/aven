"use client";

import { Trash2 } from "lucide-react";
import type { AvenNode, ServiceInstance } from "@/lib/api";
import { countCpus } from "@/lib/cpuList";
import { t } from "@/lib/i18n";
import { useNodes } from "@/lib/queries";
import { IconButton, Select } from "../../ui";
import { AddButton, Hint } from "./primitives";

/**
 * Replica limits, modeled on Railway's dashboard: one bordered card with a CPU and a Memory slider, then an "add GPU" button that turns into the GPU card, (`border border-gray-200 rounded-md`,
 * rows `p-4 space-y-2`, header `h-5` with value and plan limit). Aven's "plan limit" is the node capacity; the slider at
 * its maximum means no limit (the container may use the whole node).
 */
function Slider({
  label,
  value,
  min,
  max,
  step,
  onChange,
  valueText,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  step: number;
  onChange: (v: number) => void;
  valueText: string;
}) {
  const pct = max > min ? Math.min(1, Math.max(0, (value - min) / (max - min))) : 1;
  const left = `calc(${pct * 100}% - ${pct * 8}px)`;
  return (
    <div role="group" aria-label={label} className="relative flex w-full items-center">
      <div className="relative flex h-5 grow cursor-pointer touch-none items-center">
        <div className="h-2 w-full rounded-full bg-black/15 dark:bg-gray-200">
          <div className="h-full rounded-full bg-pink-500 dark:bg-pink-300" style={{ width: left }} />
        </div>
        {/* The native range input sits on top (invisible) for pointer and keyboard; the thumb shows its focus. */}
        <input
          type="range"
          min={min}
          max={max}
          step={step}
          value={value}
          aria-label={label}
          aria-valuetext={valueText}
          onChange={(e) => onChange(Number(e.target.value))}
          className="peer absolute inset-0 z-10 h-full w-full cursor-pointer opacity-0 disabled:cursor-not-allowed"
        />
        <div className="pointer-events-none absolute top-1/2 -translate-y-1/2 rounded peer-focus-visible:ring-2 peer-focus-visible:ring-pink-700 peer-focus-visible:ring-offset-2 peer-focus-visible:ring-offset-background" style={{ left }}>
          <div className="block size-4 -translate-x-1/2 rounded border-2 border-pink-500 bg-background dark:border-white dark:bg-pink-300" />
        </div>
      </div>
    </div>
  );
}

const fmtMem = (mb: number) => (mb >= 1024 ? `${Math.round((mb / 1024) * 10) / 10} GB` : `${mb} MB`);
const fmtCpu = (c: number) => `${Math.round(c * 100) / 100} vCPU`;

export function ReplicaLimits({
  draft,
  setMemory,
  setCpu,
  setGpu,
}: {
  draft: ServiceInstance;
  setMemory: (v: number | null) => void;
  setCpu: (v: number | null) => void;
  setGpu: (key: "gpu_count" | "gpu_memory_mb" | "gpu_percent", v: number | null) => void;
}) {
  const nodes = useNodes();
  const ids = draft.placement?.length ? draft.placement.map((p) => p.node_id) : [draft.node_id];
  const used = (nodes.data ?? []).filter((n) => ids.includes(n.id));
  // Pinned to a CPU socket, or to the node's service CPUs, a replica can use at most those.
  const nodeCores = (n: AvenNode) => n.cpu_sockets?.find((s) => s.id === draft.cpu_socket)?.threads ?? (n.cpu_plan?.services ? countCpus(n.cpu_plan.services) : null) ?? n.cpu_cores;
  const cores = used.length ? Math.min(...used.map(nodeCores)) : 8;
  const memMb = used.length ? Math.floor(Math.min(...used.map((n) => n.memory_bytes)) / 1024 / 1024) : 8192;
  const cpuMax = Math.max(1, cores);
  const memMax = Math.max(256, Math.floor(memMb / 128) * 128);
  const cpu = draft.cpu_limit ?? cpuMax;
  const mem = draft.memory_limit_mb ?? memMax;
  const memLow = draft.memory_limit_mb != null && draft.memory_limit_mb < 6;
  // GPUs: every node of the placement needs them, so the smallest node decides. The saved value stays selectable.
  // Kubernetes nodes do not report GPUs, and support neither "all GPUs" nor the MPS limits.
  const cluster = used.some((n) => n.runtime === "kubernetes");
  const dockerNodes = used.filter((n) => n.runtime !== "kubernetes");
  const gpus = dockerNodes.length ? Math.min(...dockerNodes.map((n) => n.gpus?.length ?? 0)) : 0;
  const gpu = draft.gpu_count ?? null;
  const gpuMax = cluster && !dockerNodes.length ? 16 : Math.min(16, Math.max(1, gpus, gpu ?? 0));
  const gpuName = used.find((n) => n.gpus?.length)?.gpus?.[0]?.name;
  const gpuShort = !!nodes.data && (dockerNodes.length > 0 || !cluster) && gpu !== null && gpus < Math.max(1, gpu);
  // VRAM of the smallest GPU involved; 0 when a node does not report it.
  const vrams = used.flatMap((n) => (n.gpus ?? []).map((g) => g.memory_mb));
  const vramNode = vrams.length && vrams.every((m) => m > 0) ? Math.min(...vrams) : 0;
  const vramMax = Math.max(1024, Math.ceil((vramNode || Math.max(24576, draft.gpu_memory_mb ?? 0)) / 256) * 256);
  const vram = draft.gpu_memory_mb ?? null;
  const pct = draft.gpu_percent ?? null;
  const setGpuCount = (v: number | null) => {
    // A VRAM limit needs a fixed number of GPUs, and no limit makes sense without a GPU.
    if (v === null || v === -1) if (vram !== null) setGpu("gpu_memory_mb", null);
    if (v === null && pct !== null) setGpu("gpu_percent", null);
    setGpu("gpu_count", v);
  };
  return (
    <div className="flex flex-col space-y-4">
      <div className="rounded-md border border-gray-200">
        <div className="flex flex-col space-y-2 rounded-t-md p-4">
          <div className="flex h-5 items-center justify-between">
            <p className="text-sm text-gray-600">
              CPU: <span className="font-semibold text-foreground">{draft.cpu_limit == null ? `${fmtCpu(cpuMax)}` : fmtCpu(cpu)}</span>
            </p>
            <p className="text-sm text-gray-600">{t("노드 한도: {limit}", { limit: fmtCpu(cpuMax) })}</p>
          </div>
          <Slider
            label={t("CPU 제한")}
            min={0.25}
            max={cpuMax}
            step={0.25}
            value={Math.min(cpu, cpuMax)}
            valueText={draft.cpu_limit == null ? t("제한 없음") : fmtCpu(cpu)}
            onChange={(v) => setCpu(v >= cpuMax ? null : v)}
          />
        </div>
        <hr className="my-0 w-full border-t border-gray-100" />
        <div className="flex flex-col space-y-2 rounded-b-md p-4">
          <div className="flex h-5 items-center justify-between">
            <p className="text-sm text-gray-600">
              {t("메모리")}: <span className="font-semibold text-foreground">{fmtMem(Math.min(mem, memMax))}</span>
            </p>
            <p className="text-sm text-gray-600">{t("노드 한도: {limit}", { limit: fmtMem(memMax) })}</p>
          </div>
          <Slider
            label={t("메모리 제한")}
            min={128}
            max={memMax}
            step={128}
            value={Math.min(mem, memMax)}
            valueText={draft.memory_limit_mb == null ? t("제한 없음") : fmtMem(mem)}
            onChange={(v) => setMemory(v >= memMax ? null : v)}
          />
        </div>
      </div>
      {gpu === null ? (
        <AddButton onClick={() => setGpuCount(1)}>{t("GPU 추가")}</AddButton>
      ) : (
        <div className="rounded-md border border-gray-200">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 p-4">
          <div className="min-w-0 text-sm text-gray-600">
            <p>GPU</p>
            <p className="truncate text-xs text-gray-500">{gpus > 0 ? t("노드에 {count}개: {name}", { count: gpus, name: gpuName ?? "NVIDIA GPU" }) : cluster ? t("클러스터에 GPU device plugin이 있어야 합니다") : t("노드에서 찾은 GPU가 없습니다")}</p>
          </div>
          <div className="flex items-center gap-2">
            <Select size="sm" className="w-36" aria-label={t("GPU 수")} value={String(gpu)} onChange={(e) => setGpuCount(Number(e.target.value))}>
              {Array.from({ length: gpuMax }, (_, i) => i + 1).map((n) => (
                <option key={n} value={String(n)}>
                  {t("{count}개", { count: n })}
                </option>
              ))}
              {(!cluster || gpu === -1) && <option value="-1">{t("모든 GPU")}</option>}
            </Select>
            <IconButton label={t("GPU 제거")} onClick={() => setGpuCount(null)}>
              <Trash2 className="size-4" />
            </IconButton>
          </div>
        </div>
          {gpu !== -1 && (!cluster || vram !== null) && (
            <div className="flex flex-col space-y-2 border-t border-gray-100 p-4">
              <div className="flex h-5 items-center justify-between">
                <p className="text-sm text-gray-600">
                  VRAM: <span className="font-semibold text-foreground">{vram === null ? t("제한 없음") : fmtMem(vram)}</span>
                </p>
                {vramNode > 0 && <p className="text-sm text-gray-600">{t("노드 한도: {limit}", { limit: fmtMem(vramNode) })}</p>}
              </div>
              <Slider
                label={t("VRAM 제한")}
                min={256}
                max={vramMax}
                step={256}
                value={Math.min(vram ?? vramMax, vramMax)}
                valueText={vram === null ? t("제한 없음") : fmtMem(vram)}
                onChange={(v) => setGpu("gpu_memory_mb", v >= vramMax ? null : v)}
              />
            </div>
          )}
          {(!cluster || pct !== null) && <div className="flex flex-col space-y-2 border-t border-gray-100 p-4">
            <div className="flex h-5 items-center justify-between">
              <p className="text-sm text-gray-600">
                {t("GPU 사용률")}: <span className="font-semibold text-foreground">{pct ?? 100}%</span>
              </p>
            </div>
            <Slider
              label={t("GPU 사용률 제한")}
              min={5}
              max={100}
              step={5}
              value={pct ?? 100}
              valueText={pct === null ? t("제한 없음") : `${pct}%`}
              onChange={(v) => setGpu("gpu_percent", v >= 100 ? null : v)}
            />
          </div>}
        </div>
      )}
      {gpuShort && <Hint tone="danger" className="!mt-0">{t("노드의 GPU가 부족해 배포가 실패할 수 있습니다.")}</Hint>}
      {memLow && <Hint tone="danger" className="!mt-0">{t("메모리는 6MiB 이상이어야 컨테이너가 시작됩니다.")}</Hint>}
    </div>
  );
}
