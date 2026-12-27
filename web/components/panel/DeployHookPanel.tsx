"use client";

/* 서비스 설정: 배포 웹훅(비밀 URL)과, GitHub이 아닌 저장소의 push 배포 안내. */

import { useState } from "react";
import Link from "next/link";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { RotateCcw, Trash2, Webhook } from "lucide-react";
import { api, type CanvasService, type Environment } from "@/lib/api";
import { fmtRelative } from "@/lib/format";
import { t, tr } from "@/lib/i18n";
import { withCtx } from "@/lib/nav";
import { qk } from "@/lib/queries";
import { Button, CopyField, ErrorBox, Hint, Spinner, useConfirm } from "../ui";

export function DeployHookPanel({ svc, env }: { svc: CanvasService; env: Environment }) {
  const qc = useQueryClient();
  const key = qk.deployHook(svc.id, env.id);
  const hook = useQuery({ queryKey: key, queryFn: () => api.deployHook(svc.id, env.id) });
  // URL은 만들거나 교체한 응답에만 있다. 이 화면을 떠나면 다시 볼 수 없으므로 캐시에 넣지 않는다.
  const [url, setUrl] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const { confirm, node } = useConfirm();
  const run = async (name: string, fn: () => Promise<string | null>) => {
    setBusy(name);
    setError(null);
    try {
      setUrl(await fn());
      await qc.invalidateQueries({ queryKey: key });
    } catch (e) {
      setError(e);
    } finally {
      setBusy(null);
    }
  };
  if (hook.isPending) return <Spinner />;
  if (hook.error) return <ErrorBox error={hook.error} />;
  return (
    <div className="space-y-3">
      {url && (
        <>
          <CopyField value={url} label={t("배포 웹훅 URL")} />
          <Hint tone="warn" className="!mt-0">
            {t("이 URL은 지금 한 번만 볼 수 있습니다. 아는 사람은 누구나 배포할 수 있으니 비밀번호처럼 보관하세요.")}
          </Hint>
          <CopyField value={`curl -fsS -X POST '${url}'`} label={t("호출 예시")} />
        </>
      )}
      {hook.data.enabled ? (
        <>
          <p className="text-xs leading-[18px] text-gray-600">
            {tr("{by} · {created} 발급 · 마지막 사용 {used}", {
              by: hook.data.created_by || "Aven",
              created: fmtRelative(hook.data.rotated_at),
              used: hook.data.last_used_at ? fmtRelative(hook.data.last_used_at) : t("없음"),
            })}
          </p>
          <div className="flex gap-2">
            <Button
              variant="outline"
              loading={busy === "rotate"}
              onClick={() =>
                confirm({
                  title: t("배포 웹훅 URL 교체"),
                  message: t("새 URL을 만들고 이전 URL은 바로 폐기합니다. 이전 URL을 쓰는 CI를 모두 바꿔야 합니다."),
                  confirmLabel: t("교체"),
                  danger: true,
                  run: () => run("rotate", async () => (await api.rotateDeployHook(svc.id, env.id)).url ?? null),
                })
              }
            >
              <RotateCcw /> {t("교체")}
            </Button>
            <Button
              variant="outline"
              loading={busy === "revoke"}
              onClick={() =>
                confirm({
                  title: t("배포 웹훅 폐기"),
                  message: t("이 URL로는 더 이상 배포할 수 없습니다."),
                  confirmLabel: t("폐기"),
                  danger: true,
                  run: () =>
                    run("revoke", async () => {
                      await api.deleteDeployHook(svc.id, env.id);
                      return null;
                    }),
                })
              }
            >
              <Trash2 /> {t("폐기")}
            </Button>
          </div>
        </>
      ) : (
        <Button variant="outline" loading={busy === "create"} onClick={() => void run("create", async () => (await api.createDeployHook(svc.id, env.id)).url ?? null)}>
          <Webhook /> {t("배포 웹훅 만들기")}
        </Button>
      )}
      {error ? <ErrorBox error={error} /> : null}
      {node}
    </div>
  );
}

/** GitHub이 아닌 저장소: push 배포에는 프로젝트의 Git 서버 연결이 필요하다. */
export function GitServerHint({ repo, pid }: { repo: string; pid: string }) {
  if (!repo || /^(https?:\/\/|ssh:\/\/)?([^@/]+@)?(www\.)?github\.com[/:]/i.test(repo)) return null;
  return (
    <Hint>
      {tr("GitLab, Gitea, Forgejo 저장소를 푸시로 배포하려면 {link}에서 Git 서버를 연결하세요.", {
        link: (
          <Link href={withCtx("/settings/", { project: pid }, { section: "integrations" })} className="text-pink-600 hover:underline">
            {t("프로젝트 설정 › 통합")}
          </Link>
        ),
      })}
    </Hint>
  );
}
