"use client";

/* Aven-only domain option: "Require Aven login". Puts the normal Aven sign-in in front of the app and lets in only
   people who can view the project. Settings are saved as one object (PATCH .../domains/{host} { login }). */

import { useState } from "react";
import type { Domain, DomainInput } from "@/lib/api";
import { t, tr } from "@/lib/i18n";
import { Button, InlineToggle, cx, useConfirm } from "../../ui";
import { publicPathProblem } from "./validate";

export function DomainLoginSettings({ d, busy, save }: { d: Domain; busy: string | null; save: (key: string, input: DomainInput) => Promise<boolean> }) {
  const { confirm, node } = useConfirm();
  const login = d.login ?? null;
  const saved = (login?.public_paths ?? []).join("\n");
  const [draft, setDraft] = useState<string | null>(null);
  const text = draft ?? saved;
  const paths = text.split("\n").map((p) => p.trim()).filter(Boolean);
  const bad = paths.find((p) => publicPathProblem(p));
  const tooMany = paths.length > 20;
  const dirty = paths.join("\n") !== saved;
  const saving = busy === "login";
  const blocked = d.redirect
    ? t("리다이렉트 도메인에는 Aven 로그인을 켤 수 없습니다.")
    : d.tls === "off" && !d.trust_forwarded_proto
      ? t("HTTPS가 필요합니다. TLS 모드를 바꾸거나, 앞단이 TLS를 끝낸다면 X-Forwarded-Proto 신뢰를 켜세요.")
      : null;
  const host = <span className="font-mono text-foreground">{d.host}</span>;

  const toggle = (on: boolean) => {
    if (on) return void save("login", { login: { enabled: true, public_paths: paths.length && !bad ? paths : [], identity_headers: false } });
    confirm({
      title: t("Aven 로그인 끄기"),
      message: tr("{host}에 누구나 로그인 없이 접속할 수 있게 됩니다.", { host }),
      confirmLabel: t("끄기"),
      danger: true,
      run: async () => {
        if (await save("login", { login: null })) setDraft(null);
      },
    });
  };

  return (
    <div className="space-y-3">
      <InlineToggle label={t("Aven 로그인 필요")} checked={!!login} disabled={saving || (!login && !!blocked)} onChange={toggle} />
      {!login && blocked && <p className="text-xs leading-[18px] text-gray-600">{blocked}</p>}
      {login && (
        <>
          <InlineToggle
            label={t("앱에 사용자 정보 전달")}
            checked={!!login.identity_headers}
            disabled={saving}
            onChange={(v) => void save("login", { login: { ...login, identity_headers: v } })}
          >
            {tr("앱에 로그인한 사용자 정보를 {header} 헤더로 전달", { header: <span className="font-mono">X-Aven-User-*</span> })}
          </InlineToggle>
          <form
            className="space-y-1"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!dirty || bad || tooMany) return;
              if (await save("login", { login: { ...login, public_paths: paths } })) setDraft(null);
            }}
          >
            <label className="block text-xs leading-[18px] text-gray-600" htmlFor={`login-paths-${d.host}`}>
              {t("로그인 없이 여는 경로(한 줄에 하나, 예: /webhooks/*). 이 경로는 누구나 부를 수 있으니 앱이 서명을 직접 확인해야 합니다.")}
            </label>
            <textarea
              id={`login-paths-${d.host}`}
              rows={3}
              spellCheck={false}
              value={text}
              onChange={(e) => setDraft(e.target.value)}
              placeholder="/webhooks/*"
              aria-invalid={!!bad || tooMany}
              className={cx("w-full max-w-[420px] rounded-md border bg-transparent px-2.5 py-1.5 font-mono text-xs text-foreground", bad || tooMany ? "border-red-500" : "border-gray-200")}
            />
            {bad && (
              <p className="text-xs leading-[18px] text-red-600">
                {publicPathProblem(bad) === "all" ? t("/*는 도메인 전체를 엽니다. 대신 Aven 로그인을 끄세요.") : t("경로를 확인하세요: {path} (영문, 숫자, - . _ ~와 /만, 끝의 /*는 그 아래 전체)", { path: bad })}
              </p>
            )}
            {tooMany && <p className="text-xs leading-[18px] text-red-600">{t("공개 경로는 20개까지 둘 수 있습니다")}</p>}
            {dirty && (
              <div className="flex gap-2 pt-1">
                <Button type="submit" variant="primary" loading={saving} disabled={!!bad || tooMany}>
                  {t("공개 경로 저장")}
                </Button>
                <Button type="button" variant="outline" onClick={() => setDraft(null)}>
                  {t("되돌리기")}
                </Button>
              </div>
            )}
          </form>
        </>
      )}
      {node}
    </div>
  );
}
