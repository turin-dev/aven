"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, type ReleaseChannel, type SelfServerInfo } from "@/lib/api";
import { selfServiceHref } from "@/lib/nav";
import { checkSelfRelease, qk, useMe, useSelfService } from "@/lib/queries";
import { useWorkspace } from "@/lib/workspace";
import { channelLabel, selfUpdateLabel } from "@/lib/selfUpdate";
import { toast } from "@/lib/uiState";
import { t, tr } from "@/lib/i18n";
import { AvenMark, Button, Card, ErrorBox, Select, errorMessage, useConfirm } from "./ui";
import { SelfUpdateFlow } from "./SelfUpdate";

// Aven on Aven: aven-server 자신을 캔버스의 서비스로 다룬다(GET/POST/DELETE /api/owner/self-service, docs/aven-on-aven.md).

export const SELFHOST_GUIDE_URL = "https://github.com/turin-dev/aven/blob/main/docs/aven-on-aven.md";

const Mono = ({ children }: { children: string }) => <span className="font-mono text-xs">{children}</span>;

function modeLine(s: SelfServerInfo) {
  switch (s.mode) {
    case "container":
      return tr("aven-server 컨테이너로 돕니다({image}). 배포하면 새 이미지로 바꿉니다.", { image: <Mono>{s.image || "?"}</Mono> });
    case "systemd":
      return tr("지금은 systemd 유닛 {unit}으로 돕니다. 처음 배포하면 aven-server 컨테이너로 옮기고, 유닛은 비활성화해 비상용으로 남깁니다.", { unit: <Mono>{s.unit || "aven-server"}</Mono> });
    default:
      return t("systemd나 컨테이너 밖에서 돌고 있어 배포로 바꿀 수 없습니다. 이미지는 빌드됩니다.");
  }
}

/** 캔버스 카드의 이름 옆 표시(이름이 잘리지 않게 아이콘만). 새 버전이 있으면 분홍 점을 붙인다. */
export function SelfServiceBadge({ self }: { self: SelfServerInfo }) {
  const label = t("이 대시보드를 돌리는 aven-server입니다");
  const update = self.update_available ? t("배포할 릴리스가 있습니다") : null;
  return (
    <span title={[label, self.version, update].filter(Boolean).join(" · ")} aria-label={update ? `${label} · ${update}` : label} className="relative flex items-center">
      <AvenMark className="size-4" />
      {update && <span className="absolute -right-1 -top-1 size-2 rounded-full bg-pink-500 ring-2 ring-background" aria-hidden />}
    </span>
  );
}

/** 서비스 패널 위쪽 안내: 배포하면 서버가 바뀐다는 것, 지금 도는 방식, 업데이트 확인 결과. */
export function SelfServiceNotice({ self, svcId, envId, instanceId }: { self: SelfServerInfo; svcId: string; envId: string; instanceId: string }) {
  const owner = useMe().data?.instance_owner === true;
  const query = useSelfService(owner);
  const data = query.data;
  if (!owner) return null;
  if (!data) return <ErrorBox error={query.error} />;
  if (!data.enabled || data.service_id !== svcId) return null;
  if (data.environment_id !== envId) {
    return <Link href={selfServiceHref(data)} className="mb-4 inline-block text-sm text-pink-600 hover:underline">{t("기본 환경에서 Aven 업데이트 열기")}</Link>;
  }
  return (
    <div role="note" className="mb-6 rounded-lg border border-purple-200 bg-purple-50 text-sm text-gray-600 dark:border-purple-800 dark:bg-purple-950/30">
      <div className="flex gap-3 p-4">
        <AvenMark className="mt-0.5 size-5 shrink-0" />
        <div className="min-w-0 space-y-1.5">
          <p className="font-medium text-foreground">{t("이 서비스는 지금 이 대시보드를 돌리는 aven-server입니다")}</p>
          <p>
            {t("릴리스를 설치하면 검토한 태그의 커밋으로 aven-server를 빌드해 이 서버를 교체합니다.")}
          </p>
          <p>{modeLine(self)}</p>
          <p className="text-xs text-gray-500">
            {t("지금 버전 {version}", { version: self.version })} ·{" "}
            <a href={SELFHOST_GUIDE_URL} target="_blank" rel="noreferrer" className="underline">{t("Aven on Aven 안내")}</a>
          </p>
        </div>
      </div>
      <div className="border-t border-purple-200 px-4 py-3 dark:border-purple-800">
        <ErrorBox error={query.error} />
        <SelfUpdateFlow self={data} panelInstanceId={instanceId} />
      </div>
    </div>
  );
}

export function ReleaseChannelSettings({ canEdit }: { canEdit: boolean }) {
  const qc = useQueryClient();
  const svcId = useSearchParams().get("svc");
  const { env, isDefaultEnv } = useWorkspace();
  const owner = useMe().data?.instance_owner === true;
  const query = useSelfService(owner && isDefaultEnv);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const data = query.data;
  if (!owner || !isDefaultEnv) return null;
  if (!data) return <ErrorBox error={query.error} />;
  if (!data.enabled || data.service_id !== svcId || data.environment_id !== env?.id) return null;
  const channel = data.update?.channel;
  async function change(next: ReleaseChannel) {
    if (!canEdit || busy || next === channel) return;
    setBusy(true);
    setError("");
    let saved = false;
    try {
      const result = await api.setSelfUpdateChannel(next);
      await qc.cancelQueries({ queryKey: qk.selfService });
      qc.setQueryData(qk.selfService, result);
      saved = true;
      await checkSelfRelease(qc);
    } catch (e) {
      setError(saved ? t("채널을 저장했지만 릴리스를 확인하지 못했습니다. {reason}", { reason: errorMessage(e) }) : errorMessage(e));
      await qc.invalidateQueries({ queryKey: qk.selfService });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card title={t("릴리스 채널")} description={t("채널을 변경하면 바로 저장하고 해당 채널에 게시된 릴리스를 확인합니다.")}>
      <div className="flex flex-wrap items-center gap-3">
        <Select aria-label={t("릴리스 채널")} value={channel ?? ""} disabled={!canEdit || busy || !channel} onChange={(e) => void change(e.target.value === "prerelease" ? "prerelease" : "stable")}>
          <option value="stable">{channelLabel("stable")}</option>
          <option value="prerelease">{channelLabel("prerelease")}</option>
        </Select>
        <span role="status" className="text-xs text-gray-500">{busy ? t("릴리스 채널 적용 중…") : selfUpdateLabel(data.update)}</span>
        <Link href={selfServiceHref(data)} className="text-sm text-pink-600 hover:underline">{t("Aven 업데이트")}</Link>
      </div>
      <ErrorBox error={error || query.error} className="mt-2" />
    </Card>
  );
}

/** 어드민 › 초기 설정의 "Aven을 캔버스에서 관리" 항목 버튼. */
export function SelfServiceSetupAction() {
  const qc = useQueryClient();
  const query = useSelfService();
  const [busy, setBusy] = useState(false);
  const { confirm, node } = useConfirm();
  const s = query.data;
  if (!s) return null;
  const refresh = () => Promise.all([
    qc.invalidateQueries({ queryKey: qk.selfService }),
    qc.invalidateQueries({ queryKey: qk.setupStatus }),
    qc.invalidateQueries({ queryKey: qk.projects }),
  ]);
  const create = async () => {
    setBusy(true);
    try {
      await api.createSelfService();
      await refresh();
      toast(t("Aven 프로젝트를 만들었습니다. 캔버스에서 aven-server를 배포하면 이 서버가 바뀝니다."));
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setBusy(false);
    }
  };
  if (!s.enabled) {
    return <Button size="sm" variant="primary" loading={busy} onClick={() => void create()}>{t("캔버스에 Aven 추가")}</Button>;
  }
  const href = selfServiceHref(s);
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Link href={href}><Button size="sm">{t("캔버스에서 열기")}</Button></Link>
      {!s.from_env && (
        <Button
          size="sm"
          variant="outline"
          onClick={() => confirm({
            title: t("Aven 관리 해제"),
            message: t("aven-server 서비스가 평범한 서비스로 남고, 배포해도 이 서버를 바꾸지 않습니다. 프로젝트와 서비스는 지우지 않습니다."),
            confirmLabel: t("해제"),
            run: async () => {
              try {
                await api.unlinkSelfService();
                await refresh();
              } catch (e) {
                toast(e instanceof Error ? e.message : String(e), "error");
              }
            },
          })}
        >
          {t("해제")}
        </Button>
      )}
      {s.repo_url && <span className="font-mono text-xs text-gray-500">{s.repo_url}</span>}
      {node}
    </div>
  );
}
