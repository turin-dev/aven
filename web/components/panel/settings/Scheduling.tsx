"use client";

import { useEffect, useState } from "react";
import type { Scheduling, Toleration } from "@/lib/api";
import { t } from "@/lib/i18n";
import { Textarea } from "../../ui";

/* Kubernetes node selection for a service on a cluster: required node labels and tolerated taints,
   one per line, so the common cases stay a few keystrokes. */

const formatSelector = (s?: Scheduling | null) =>
  Object.entries(s?.node_selector ?? {})
    .map(([k, v]) => k + "=" + v)
    .join("\n");

// key=value:Effect | key:Effect (any value) | key=value | key
const formatTolerations = (s?: Scheduling | null) =>
  (s?.tolerations ?? [])
    .map((tol) => (tol.key ?? "") + (tol.operator === "Exists" ? "" : "=" + (tol.value ?? "")) + (tol.effect ? ":" + tol.effect : ""))
    .join("\n");

function parseSelector(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const at = trimmed.indexOf("=");
    if (at < 0) out[trimmed] = "";
    else out[trimmed.slice(0, at).trim()] = trimmed.slice(at + 1).trim();
  }
  return out;
}

function parseTolerations(text: string): Toleration[] {
  return text
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => {
      const colon = line.lastIndexOf(":");
      const effect = colon > 0 && /^(NoSchedule|PreferNoSchedule|NoExecute)$/.test(line.slice(colon + 1)) ? line.slice(colon + 1) : "";
      const rest = effect ? line.slice(0, colon) : line;
      const at = rest.indexOf("=");
      const tol: Toleration = at < 0 ? { key: rest, operator: "Exists" } : { key: rest.slice(0, at), value: rest.slice(at + 1) };
      return effect ? { ...tol, effect } : tol;
    });
}

export function SchedulingFields({ value, onChange }: { value?: Scheduling | null | undefined; onChange: (v: Scheduling | null) => void }) {
  const [selector, setSelector] = useState(() => formatSelector(value));
  const [tolerations, setTolerations] = useState(() => formatTolerations(value));
  useEffect(() => {
    setSelector(formatSelector(value));
    setTolerations(formatTolerations(value));
  }, [JSON.stringify(value ?? null)]); // eslint-disable-line react-hooks/exhaustive-deps

  const update = (nextSelector: string, nextTolerations: string) => {
    const node_selector = parseSelector(nextSelector);
    const tols = parseTolerations(nextTolerations);
    const empty = Object.keys(node_selector).length === 0 && tols.length === 0;
    onChange(empty ? null : { node_selector, tolerations: tols });
  };

  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-1 text-sm text-gray-600">
        {t("노드 레이블")}
        <Textarea
          mono
          rows={3}
          value={selector}
          placeholder={"gpu=true\ntopology.kubernetes.io/zone=eu-central-1a"}
          aria-label={t("노드 레이블")}
          onChange={(e) => {
            setSelector(e.target.value);
            update(e.target.value, tolerations);
          }}
        />
      </label>
      <label className="grid gap-1 text-sm text-gray-600">
        {t("허용할 taint")}
        <Textarea
          mono
          rows={3}
          value={tolerations}
          placeholder={"nvidia.com/gpu:NoSchedule\ndedicated=ml:NoSchedule"}
          aria-label={t("허용할 taint")}
          onChange={(e) => {
            setTolerations(e.target.value);
            update(selector, e.target.value);
          }}
        />
      </label>
    </div>
  );
}
