"use client";

import Link from "next/link";
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { api } from "@/lib/api";
import { qk, useMe } from "@/lib/queries";
import { t } from "@/lib/i18n";

const dismissedKey = "aven.variableEncryptionNotice";

function readDismissed() {
  try {
    return localStorage.getItem(dismissedKey);
  } catch {
    return null;
  }
}

/** 업그레이드가 변수를 암호화한 뒤 서버 owner에게 master.key 보관을 알린다. 암호화 전 사본을 지우거나 알림을 닫으면 사라진다. */
export function VariableEncryptionBanner() {
  const me = useMe().data;
  const owner = me?.instance_owner === true && !me.view_as;
  const q = useQuery({ queryKey: qk.avenBackups, queryFn: api.avenBackups, enabled: owner, retry: false, staleTime: 5 * 60_000 });
  const [closed, setClosed] = useState<string | null>(null);
  const copy = q.data?.find((b) => b.plaintext_variables)?.name;
  if (!owner || !copy || closed === copy || readDismissed() === copy) return null;
  return (
    <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-gray-200 bg-warn-surface px-4 py-2 text-sm text-warn">
      <KeyRound aria-hidden className="size-4 shrink-0" />
      <span className="min-w-0 flex-1 basis-64">{t("저장된 변수를 master.key로 암호화했습니다. 이 키를 잃으면 변수를 복구할 수 없으니 서버 밖에 사본을 보관하세요. 암호화 전 DB 사본에는 변수가 평문으로 남아 있습니다.")}</span>
      <Link href="/admin/?section=owner-backups" className="shrink-0 underline">{t("DB 사본 보기")}</Link>
      <button
        type="button"
        className="shrink-0 font-medium underline"
        onClick={() => {
          try {
            localStorage.setItem(dismissedKey, copy);
          } catch {
            // 저장할 수 없으면 이 화면에서만 닫는다.
          }
          setClosed(copy);
        }}
      >
        {t("키를 보관했습니다")}
      </button>
    </div>
  );
}
