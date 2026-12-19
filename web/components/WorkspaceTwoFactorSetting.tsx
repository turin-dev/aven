"use client";

import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { t } from "@/lib/i18n";
import { qk, useMe } from "@/lib/queries";
import { Card, ErrorBox, Hint, useConfirm } from "@/components/ui";

export function WorkspaceTwoFactorSetting() {
  const qc = useQueryClient();
  const me = useMe().data;
  const security = useQuery({ queryKey: qk.workspaceSecurity, queryFn: api.workspaceSecurity });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const required = !!security.data?.require_2fa;
  const selfHasMfa = !!(me?.mfa_enabled ?? me?.totp_enabled);
  const blocked = !required && !selfHasMfa;
  const { confirm, node } = useConfirm();

  const set = async (v: boolean) => {
    setBusy(true);
    setError(null);
    try {
      await api.setWorkspaceSecurity(v);
      await Promise.all([qc.invalidateQueries({ queryKey: qk.workspaceSecurity }), qc.invalidateQueries({ queryKey: qk.me }), qc.invalidateQueries({ queryKey: qk.audit })]);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const err = security.error ?? error;
  return (
    <>
      {node}
      <Card
        title={t("2FA 요구")}
        description={t("모든 멤버가 인증 앱이나 패스키를 설정해야 대시보드와 CLI를 쓸 수 있습니다.")}
        toggle={{
          label: t("2FA 요구"),
          checked: required,
          disabled: busy || security.isPending || blocked,
          onChange: (v) =>
            v
              ? confirm({
                  title: t("2FA 요구"),
                  message: t("2단계 인증을 설정하지 않은 멤버는 다음 접속 때 설정을 마쳐야 대시보드와 CLI를 쓸 수 있습니다. API 토큰을 쓰는 자동화는 영향을 받지 않습니다."),
                  confirmLabel: t("켜기"),
                  run: () => set(true),
                })
              : void set(false),
        }}
      >
        {blocked || err ? (
          <>
            {blocked && <Hint className="!mt-0">{t("먼저 내 계정의 보안 설정에서 2단계 인증을 켜야 이 옵션을 켤 수 있습니다.")}</Hint>}
            <ErrorBox error={err} className={blocked ? "mt-3" : undefined} />
          </>
        ) : null}
      </Card>
    </>
  );
}
