"use client";

// v1.3 설정 UI: 도메인 고급 설정(경로 규칙, TLS 모드, 리다이렉트, basic auth), 자원 제한, SSH deploy key, 빌드 비밀.
// SettingsTab에서 작은 조각으로 끼워 쓴다. DB 논리 백업은 백업 탭(BackupsTab)에 있다.

import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, RotateCcw, ShieldCheck, Trash2 } from "lucide-react";
import { api, type CanvasService, type ServiceInstance } from "@/lib/api";
import { t, tr } from "@/lib/i18n";
import { Button, CopyField, ErrorBox, Input, LABEL_CLS, Spinner, cx, useConfirm } from "../ui";

/* ── 도메인 고급 설정 ─────────────────────────────────────────────────── */

// Moved to the networking folder with the rest of the domain row (P7); re-exported so existing imports keep working.
export { DomainAdvanced } from "./networking/DomainRow";

/* ── 자원 제한 ───────────────────────────────────────────────────────── */

export function ResourceLimits({
  draft,
  setMemory,
  setCpu,
}: {
  draft: ServiceInstance;
  setMemory: (v: number | null) => void;
  setCpu: (v: number | null) => void;
}) {
  const [mem, setMem] = useState(draft.memory_limit_mb ? String(draft.memory_limit_mb) : "");
  const [cpu, setCpuText] = useState(draft.cpu_limit ? String(draft.cpu_limit) : "");
  // Re-sync when the staged value changes from outside (discarded or deployed changes).
  useEffect(() => {
    setMem((prev) => ((prev ? Number(prev) : null) === (draft.memory_limit_mb ?? null) ? prev : draft.memory_limit_mb ? String(draft.memory_limit_mb) : ""));
  }, [draft.memory_limit_mb]);
  useEffect(() => {
    setCpuText((prev) => ((Number(prev) > 0 ? Number(prev) : null) === (draft.cpu_limit ?? null) ? prev : draft.cpu_limit ? String(draft.cpu_limit) : ""));
  }, [draft.cpu_limit]);
  const memLow = !!mem && Number(mem) < 6;
  return (
    <div className="grid max-w-[420px] grid-cols-2 gap-2">
      <label className="block">
        <span className={LABEL_CLS}>{t("메모리 (MiB)")}</span>
        <Input
          size="sm"
          mono
          inputMode="numeric"
          className="px-3 tabular-nums"
          invalid={memLow}
          value={mem}
          placeholder={t("제한 없음")}
          aria-label={t("메모리 제한 (MiB)")}
          onChange={(e) => {
            const v = e.target.value.replace(/[^0-9]/g, "");
            setMem(v);
            setMemory(v ? Number(v) : null);
          }}
        />
      </label>
      <label className="block">
        <span className={LABEL_CLS}>{t("CPU (코어)")}</span>
        <Input
          size="sm"
          mono
          inputMode="decimal"
          className="px-3 tabular-nums"
          value={cpu}
          placeholder={t("제한 없음")}
          aria-label={t("CPU 제한 (코어)")}
          onChange={(e) => {
            const v = e.target.value.replace(/[^0-9.]/g, "");
            setCpuText(v);
            const n = Number(v);
            setCpu(v && Number.isFinite(n) && n > 0 ? n : null);
          }}
        />
      </label>
      {memLow && <p className="col-span-2 text-xs leading-[18px] text-red-600">{t("메모리는 6MiB 이상이어야 컨테이너가 시작됩니다.")}</p>}
    </div>
  );
}

/* ── SSH deploy key ──────────────────────────────────────────────────── */

export function DeployKeyPanel({ svc }: { svc: CanvasService }) {
  const qc = useQueryClient();
  const key = useQuery({
    queryKey: ["deploy-key", svc.id],
    queryFn: async () => {
      try {
        return await api.deployKey(svc.id);
      } catch {
        return null;
      }
    },
  });
  const { confirm, node } = useConfirm();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const run = async (k: string, fn: () => Promise<unknown>) => {
    setBusy(k);
    setError(null);
    try {
      await fn();
      await qc.invalidateQueries({ queryKey: ["deploy-key", svc.id] });
    } catch (e) {
      setError(e);
    } finally {
      setBusy(null);
    }
  };
  if (key.isPending) return <Spinner />;
  return (
    <div className="space-y-2">
      {key.data ? (
        <>
          <CopyField value={key.data.public_key} label={t("공개키")} />
          <div className="text-xs leading-[18px] text-gray-600">
            {tr("지문 {fingerprint} · GitHub 저장소의 Settings → Deploy keys에 이 공개키를 추가하세요(읽기 전용). 저장소 URL은 {url} 형식을 쓰세요.", {
              fingerprint: <span className="font-mono">{key.data.fingerprint}</span>,
              url: <span className="font-mono">{t("git@github.com:소유자/저장소.git")}</span>,
            })}
          </div>
          <div className="flex gap-2">
            <Button
              variant="outline"
              onClick={() =>
                confirm({
                  title: t("Deploy key 교체"),
                  message: t("새 키를 만들고 이전 키는 폐기합니다. GitHub에 새 공개키를 등록하기 전까지 clone이 실패합니다."),
                  confirmLabel: t("교체"),
                  danger: true,
                  run: () => run("rotate", () => api.createDeployKey(svc.id, true)),
                })
              }
              loading={busy === "rotate"}
            >
              <RotateCcw /> {t("교체")}
            </Button>
            <Button
              variant="outline"
              onClick={() =>
                confirm({
                  title: t("Deploy key 삭제"),
                  message: t("키를 지웁니다. SSH(git@…) 저장소는 새 키를 만들어 GitHub에 등록하기 전까지 clone이 실패합니다."),
                  confirmLabel: t("삭제"),
                  danger: true,
                  run: () => run("del", () => api.deleteDeployKey(svc.id)),
                })
              }
              loading={busy === "del"}
            >
              <Trash2 /> {t("삭제")}
            </Button>
          </div>
        </>
      ) : (
        <Button variant="outline" onClick={() => run("create", () => api.createDeployKey(svc.id))} loading={busy === "create"}>
          <KeyRound /> {t("Deploy key 생성")}
        </Button>
      )}
      {error ? <ErrorBox error={error} /> : null}
      {node}
    </div>
  );
}

/* ── 빌드 비밀 ───────────────────────────────────────────────────────── */

export function BuildSecretsEditor({ value, variableNames, onChange }: { value: string[]; variableNames: string[]; onChange: (v: string[]) => void }) {
  const toggle = (n: string) => onChange(value.includes(n) ? value.filter((x) => x !== n) : [...value, n].sort());
  const names = Array.from(new Set([...variableNames, ...value])).sort();
  if (!names.length) return <div className="text-sm text-gray-600">{t("선택할 변수가 없습니다. 변수 탭에서 먼저 추가하세요.")}</div>;
  return (
    <div className="flex flex-wrap gap-1.5">
      {names.map((n) => (
        <button
          key={n}
          type="button"
          onClick={() => toggle(n)}
          aria-pressed={value.includes(n)}
          className={cx(
            "inline-flex cursor-pointer items-center gap-1 rounded border px-2 py-1 font-mono text-xs",
            value.includes(n) ? "border-pink-500 bg-pink-500/15 text-foreground" : "border-gray-200 text-gray-600 hover:text-foreground",
          )}
        >
          {value.includes(n) && <ShieldCheck className="size-3" />}
          {n}
        </button>
      ))}
    </div>
  );
}
