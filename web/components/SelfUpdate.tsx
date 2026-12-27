"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ExternalLink, RefreshCw } from "lucide-react";
import { api, ApiError, isTerminal, type Deployment, type SelfServiceStatus, type SelfUpdateRelease } from "@/lib/api";
import { fmtRelative, fmtTime } from "@/lib/format";
import { t } from "@/lib/i18n";
import { selfServiceHref } from "@/lib/nav";
import { checkSelfRelease, qk, useDeployments } from "@/lib/queries";
import { channelLabel, releasePageUrl, reviewSelfUpdate, selfUpdateLabel, type ReviewedRelease } from "@/lib/selfUpdate";
import { toast } from "@/lib/uiState";
import { StatusBadge } from "./StatusBadge";
import { Button, Dialog, ErrorBox, cx, errorMessage } from "./ui";

function ReleaseInfo({ release, from }: { release: SelfUpdateRelease; from?: string | undefined }) {
  const href = releasePageUrl(release.url);
  const name = release.name && release.name !== release.tag ? release.name + " (" + release.tag + ")" : release.tag;
  return (
    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      {from && <span className="break-all text-gray-600">{from} <span aria-hidden>→</span><span className="sr-only">{t("설치할 태그")}</span></span>}
      {href ? (
        <a href={href} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 break-all font-medium text-pink-600 hover:underline">
          {name}<ExternalLink aria-hidden className="size-3 shrink-0" />
        </a>
      ) : <span className="break-all font-medium">{name}</span>}
      {release.published_at && <time dateTime={release.published_at} className="text-xs text-gray-500">{t("{date} 게시", { date: fmtTime(release.published_at) })}</time>}
    </div>
  );
}

function ReleaseNotes({ notes }: { notes: string }) {
  return <div className="mt-2 max-h-56 overflow-y-auto whitespace-pre-wrap rounded-md bg-gray-100 p-3 text-sm leading-relaxed text-foreground [overflow-wrap:anywhere]">{notes.trim() || t("게시된 릴리스 노트가 없습니다.")}</div>;
}

function ReleaseReview({ review }: { review: ReviewedRelease }) {
  return (
    <div className="space-y-4">
      <ReleaseInfo release={review.release} />
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-sm">
        <dt>{t("릴리스 채널")}</dt><dd>{channelLabel(review.target.channel)}</dd>
        <dt>{t("GitHub 저장소")}</dt><dd className="break-all font-mono text-xs">{review.repo}</dd>
        <dt>{t("실행 중인 버전")}</dt><dd className="break-all">{review.version || t("개발 빌드")}</dd>
        <dt>{t("배포된 커밋")}</dt><dd className="break-all font-mono text-xs">{review.currentSha || t("기록된 배포 커밋이 없습니다")}</dd>
        <dt>{t("설치할 태그")}</dt><dd className="break-all font-mono text-foreground">{review.target.tag}</dd>
        <dt>{t("설치할 커밋")}</dt><dd className="break-all font-mono text-xs text-foreground">{review.target.sha}</dd>
      </dl>
      <div><h3 className="font-medium text-foreground">{t("릴리스 노트")}</h3><ReleaseNotes notes={review.release.notes} /></div>
      <p>{t("바꾸는 몇 초 동안 대시보드와 API가 끊깁니다. 새 서버가 4분 안에 정상이 되지 않으면 이전 버전으로 자동으로 되돌립니다. 실행 중인 다른 서비스는 영향을 받지 않습니다.")}</p>
      <Link href="/admin/?section=owner-backups" target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-xs underline">{t("Owner · DB 백업")}<ExternalLink aria-hidden className="size-3" /></Link>
    </div>
  );
}

function DeploymentOutcome({ self, deployment: d }: { self: SelfServiceStatus; deployment: Deployment }) {
  const failed = d.status === "failed" || d.status === "crashed";
  const rolledBack = failed && d.error?.startsWith("rolled back:");
  const tag = d.trigger === "self-update" ? d.branch : null;
  const when = fmtRelative(d.finished_at ?? d.started_at ?? d.created_at);
  let label = t("배포 기록");
  if (!isTerminal(d.status)) label = t("배포 진행 중");
  else if (rolledBack) label = t("이전 버전으로 되돌렸습니다");
  else if (failed) label = t("배포 실패");
  else if (d.status === "live") label = d.trigger === "rollback" ? t("롤백을 적용했습니다") : t("배포를 적용했습니다");
  return (
    <div className={cx("space-y-1.5 rounded-md px-3 py-2 text-xs", failed ? "bg-danger-surface text-danger" : "bg-gray-100 text-gray-600")}>
      <div role="status" className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{label}</span><StatusBadge status={d.status} />
        {tag && <span className="break-all font-mono">{tag}</span>}
        {d.commit_sha && <span title={d.commit_sha} className="font-mono">{d.commit_sha.slice(0, 7)}</span>}
        <span>{when}</span>
      </div>
      {failed && d.error && <p className="break-words">{d.error}</p>}
      <div className="flex gap-4">
        <Link href={selfServiceHref(self, d)} scroll={false} className="underline">{t("배포 상세 보기")}</Link>
        <Link href={selfServiceHref(self, d, "build")} scroll={false} className="underline">{t("빌드 로그")}</Link>
      </div>
    </div>
  );
}

function checkInterval(interval?: string) {
  if (!interval) return null;
  if (interval === "off") return t("자동 확인 꺼짐");
  const hours = Number(/(\d+)h/.exec(interval)?.[1] ?? 0);
  const minutes = Number(/(\d+)m/.exec(interval)?.[1] ?? 0);
  return hours && !minutes ? t("{n}시간마다 자동 확인", { n: hours }) : t("{n}분마다 자동 확인", { n: hours * 60 + minutes });
}

/** Owner overview and the default self-service instance use the same check, review and follow actions. */
export function SelfUpdateFlow({ self, panelInstanceId }: { self: SelfServiceStatus; panelInstanceId?: string }) {
  const qc = useQueryClient();
  const router = useRouter();
  const svcId = self.service_id ?? "";
  const envId = self.environment_id ?? "";
  const deps = useDeployments(svcId, envId);
  const active = deps.data?.find((d) => d.status !== "waiting" && !isTerminal(d.status));
  const deployment = active ?? deps.data?.[0];
  const [busy, setBusy] = useState<"check" | "install" | null>(null);
  const [review, setReview] = useState<ReviewedRelease | null>(null);
  const [error, setError] = useState("");
  const [needsCheck, setNeedsCheck] = useState(false);
  const u = self.update;
  const candidate = reviewSelfUpdate(u, self.server.version, panelInstanceId);
  const checked = u?.checked_at && !u.checked_at.startsWith("0001") ? t("{when} 확인", { when: fmtRelative(u.checked_at) }) : null;
  const terminalId = deployment && isTerminal(deployment.status) ? deployment.id : null;
  const terminalStatus = terminalId ? deployment?.status : null;
  useEffect(() => {
    if (terminalId) {
      void qc.invalidateQueries({ queryKey: qk.selfService });
      void qc.invalidateQueries({ queryKey: qk.canvas(envId) });
    }
  }, [qc, envId, terminalId, terminalStatus]);

  async function check(conflict = "") {
    setBusy("check");
    setError(conflict);
    setNeedsCheck(true);
    try {
      await checkSelfRelease(qc);
      setNeedsCheck(false);
    } catch (e) {
      setError([conflict, errorMessage(e)].filter(Boolean).join(" "));
      await qc.invalidateQueries({ queryKey: qk.selfService });
    } finally {
      await qc.invalidateQueries({ queryKey: qk.deployments(svcId, envId) });
      setBusy(null);
    }
  }

  async function install() {
    if (!review || busy || active || needsCheck) return;
    setBusy("install");
    setError("");
    try {
      const queued = await api.installSelfUpdate(review.target);
      const listKey = qk.deployments(queued.service_id, queued.environment_id);
      await qc.cancelQueries({ queryKey: listKey });
      qc.setQueryData(qk.deployment(queued.id), queued);
      qc.setQueryData<Deployment[]>(listKey, (old) => [queued, ...(old ?? []).filter((d) => d.id !== queued.id)]);
      setReview(null);
      router.push(selfServiceHref(self, queued), { scroll: false });
      void qc.invalidateQueries({ queryKey: listKey });
    } catch (e) {
      setReview(null);
      if (e instanceof ApiError && e.status === 409) {
        const conflict = t("설치 요청이 충돌했습니다. 확인 결과를 다시 검토하세요. {reason}", { reason: e.message });
        toast(conflict, "error");
        await check(conflict);
      } else {
        setError(errorMessage(e));
      }
    } finally {
      setBusy(null);
    }
  }

  const canInstall = !busy && !active && !needsCheck && !!deps.data && !deps.isError;
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div aria-live="polite" className="min-w-0">
          <p className={cx("font-medium", u?.status === "error" ? "text-danger" : "text-foreground")}>{selfUpdateLabel(u)}</p>
          <p className="mt-0.5 text-xs text-gray-500">{[u?.channel && channelLabel(u.channel), checked, checkInterval(u?.interval)].filter(Boolean).join(" · ")}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" loading={busy === "check"} disabled={!!busy} onClick={() => void check()}>
            {busy !== "check" && <RefreshCw aria-hidden />}{t("업데이트 확인")}
          </Button>
          {candidate && <Button size="sm" variant="primary" disabled={!canInstall} onClick={() => { setError(""); setReview(candidate); }}>{t("릴리스 검토")}</Button>}
        </div>
      </div>
      {u?.release && u.status !== "empty" && u.status !== "unchecked" && (
        <div>
          <ReleaseInfo release={u.release} from={u.status === "available" ? u.current_tag || self.server.version : undefined} />
          {!candidate && <details className="mt-1 text-xs"><summary className="cursor-pointer">{t("릴리스 노트")}</summary><ReleaseNotes notes={u.release.notes} /></details>}
        </div>
      )}
      <ErrorBox error={error || deps.error} />
      {deployment && <DeploymentOutcome self={self} deployment={deployment} />}
      <Dialog open={!!review} title={t("릴리스 검토")} onClose={() => !busy && setReview(null)} footer={<>
        <Button variant="outline" disabled={!!busy} onClick={() => setReview(null)}>{t("취소")}</Button>
        <Button variant="primary" disabled={!canInstall} loading={busy === "install"} onClick={() => void install()}>{t("릴리스 설치")}</Button>
      </>}>
        {review && <ReleaseReview review={review} />}
        {active && <p role="status" className="mt-3">{t("배포가 진행 중입니다")}</p>}
      </Dialog>
    </div>
  );
}
