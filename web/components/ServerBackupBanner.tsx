"use client";

import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle } from "lucide-react";
import { api, type ServerBackups } from "@/lib/api";
import { qk, useMe } from "@/lib/queries";
import { fmtTime } from "@/lib/format";
import { t } from "@/lib/i18n";

// 모든 화면에 실리는 배너라 설정 화면(ServerBackups.tsx)과 나눠 둔다.

export function useServerBackups(enabled = true, idle = 60_000) {
  return useQuery({
    queryKey: qk.serverBackups,
    queryFn: api.serverBackups,
    enabled,
    retry: false,
    refetchInterval: (q) => (q.state.data?.status.running ? 2000 : idle),
  });
}

export function serverBackupStaleText(s: ServerBackups["status"]) {
  if (s.stale_reason === "restored") return t("백업에서 복원한 서버라 정기 서버 백업을 멈춰 두었습니다. 설정을 확인하고 저장하면 다시 시작합니다.");
  return s.last_success_at
    ? t("서버 백업이 예정대로 만들어지지 않고 있습니다. 마지막 성공은 {time}입니다.", { time: fmtTime(s.last_success_at) })
    : t("서버 백업이 예정대로 만들어지지 않고 있습니다. 성공한 백업이 아직 없습니다.");
}

/** 서버 owner에게만 모든 화면 위에 보이는 경고. 정기 서버 백업이 밀렸거나 복원 뒤 멈춰 있을 때다. */
export function ServerBackupBanner() {
  const me = useMe().data;
  const owner = me?.instance_owner === true && !me.view_as;
  const q = useServerBackups(owner, 5 * 60_000);
  if (!owner || !q.data?.status.stale) return null;
  return (
    <div role="status" className="flex items-center gap-2 border-b border-gray-200 bg-warn-surface px-4 py-2 text-sm text-warn">
      <AlertTriangle className="size-4 shrink-0" />
      <span className="min-w-0 flex-1">{serverBackupStaleText(q.data.status)}</span>
      <Link href="/admin/?section=owner-backups" className="shrink-0 underline">{t("서버 백업 보기")}</Link>
    </div>
  );
}
