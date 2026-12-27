"use client";

import type { AvenNode } from "@/lib/api";

/** GPUs of a node, equal models grouped: "GPU 2 × NVIDIA GeForce RTX 4090 · 24 GB". */
export function NodeGpus({ n }: { n: AvenNode }) {
  if (!n.gpus?.length) return null;
  const groups = new Map<string, number>();
  for (const g of n.gpus) {
    const label = g.memory_mb > 0 ? `${g.name} · ${Math.round(g.memory_mb / 1024)} GB` : g.name;
    groups.set(label, (groups.get(label) ?? 0) + 1);
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs">
      {[...groups].map(([label, count]) => (
        <span key={label} className="rounded-md bg-gray-100 px-1.5 py-0.5 text-gray-600">
          GPU {count > 1 ? `${count} × ` : ""}
          {label}
        </span>
      ))}
    </div>
  );
}
