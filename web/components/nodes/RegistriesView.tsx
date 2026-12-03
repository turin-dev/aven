"use client";

import { toast } from "@/lib/uiState";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plus, Trash2 } from "lucide-react";
import { api, type RegistryInput } from "@/lib/api";
import { qk, useRegistries } from "@/lib/queries";
import { Button, Card, ErrorBox, IconButton, Input, Spinner } from "../ui";
import { t } from "@/lib/i18n";

type Row = RegistryInput & { key: string; storedHost: string | null };
let nextKey = 1;

/** Project registries: host, username, write-only password. PUT replaces the list; null keeps a stored password. */
export function RegistriesView({ pid }: { pid: string }) {
  const qc = useQueryClient();
  const regs = useRegistries(pid);
  const [rows, setRows] = useState<Row[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const base: Row[] = (regs.data ?? []).map((r) => ({ key: `stored:${r.host}`, host: r.host, username: r.username, password: null, for_build: r.for_build, build_repository: r.build_repository ?? "", storedHost: r.has_password ? r.host : null }));
  const cur = rows ?? base;
  const dirty = rows !== null;
  const set = (next: Row[]) => {
    setRows(next);
    setError(null);
  };
  const upd = (key: string, patch: Partial<Row>) => set(cur.map((r) => (r.key === key ? { ...r, ...patch } : r)));

  if (regs.isPending) return <Spinner />;
  if (regs.error) return <ErrorBox error={regs.error} />;

  return (
    <div className="max-w-3xl">
      <div className="mb-5">
        <h2 className="text-xl font-semibold">{t("레지스트리")}</h2>
        <p className="mt-1 text-sm text-gray-600">
          {t("비공개 이미지를 받을 때 쓰는 인증 정보입니다. 이미지 이름이 이 호스트로 시작하면 자동으로 사용합니다. Kubernetes 소스 빌드용 저장소를 하나 선택할 수도 있습니다. 비밀번호는 저장한 뒤에는 다시 볼 수 없습니다.")}
        </p>
      </div>
      <Card
        flush
        title={t("등록된 레지스트리")}
        action={
          <Button size="sm" variant="primary" disabled={busy} onClick={() => set([...cur, { key: `new:${nextKey++}`, host: "", username: "", password: "", for_build: false, build_repository: "", storedHost: null }])}>
            <Plus className="size-3.5" /> {t("레지스트리 추가")}
          </Button>
        }
        footerNote={
          <span className="flex items-start gap-2">
            <KeyRound className="mt-0.5 size-3.5 shrink-0" />
            {t("빌드 저장소에는 이미지 push 권한이 필요합니다. GitHub Container Registry는 write:packages 권한을 포함한 토큰을 사용하세요.")}
          </span>
        }
        footer={
          <>
            {dirty && (
              <Button variant="ghost" disabled={busy} onClick={() => { setRows(null); setError(null); }}>
                {t("되돌리기")}
              </Button>
            )}
        <Button
          variant="primary"
          disabled={!dirty}
          loading={busy}
          onClick={async () => {
            const bad = cur.find((r) => !r.host || !r.username.trim() || (r.storedHost !== r.host && !r.password));
            if (bad) return setError(t("{host}: 호스트, 사용자 이름, 비밀번호를 모두 입력하세요. 호스트를 변경하면 새 비밀번호가 필요합니다.", { host: bad.host || t("새 레지스트리") }));
            if (new Set(cur.map((r) => r.host)).size !== cur.length) return setError(t("같은 호스트는 한 번만 등록할 수 있습니다."));
            if (cur.filter((r) => r.for_build).length > 1) return setError(t("Aven 빌드 이미지 저장소는 하나만 선택할 수 있습니다."));
            const badBuildRepository = cur.find((r) => (r.for_build && !r.build_repository) || (r.build_repository && (r.build_repository.length > 180 || !/^[a-z0-9]+([._-][a-z0-9]+)*(\/[a-z0-9]+([._-][a-z0-9]+)*)*$/.test(r.build_repository))));
            if (badBuildRepository) return setError(t("빌드 이미지 저장소 경로를 owner/aven 형식으로 입력하세요."));
            const badHost = cur.find((r) => {
              const m = /^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(?::([0-9]{1,5}))?$/.exec(r.host);
              return !m || (m[2] !== undefined && (+m[2] < 1 || +m[2] > 65535));
            });
            if (badHost) return setError(t("{host}: 호스트는 ghcr.io 또는 registry.example.com:5000 형식으로 입력하세요. URL 경로와 https://는 넣지 마세요.", { host: badHost.host }));
            setBusy(true);
            setError(null);
            try {
              await api.setRegistries(pid, cur.map((r) => ({ host: r.host, username: r.username, password: r.password, for_build: r.for_build, build_repository: r.build_repository })));
              await qc.invalidateQueries({ queryKey: qk.registries(pid) });
              setRows(null);
              toast(t("레지스트리 설정을 저장했습니다."));
            } catch (e) {
              setError(e);
            } finally {
              setBusy(false);
            }
          }}
        >
          {t("저장")}
        </Button>
          </>
        }
      >
      <fieldset disabled={busy} className="min-w-0 border-t border-gray-200">
        <div className="hidden grid-cols-[1.1fr_.8fr_1fr_1.2fr_auto_40px] gap-3 border-b border-gray-200 px-4 py-2.5 text-xs text-gray-500 sm:grid">
          <span>{t("호스트")}</span>
          <span>{t("사용자 이름")}</span>
          <span>{t("비밀번호 또는 토큰")}</span>
          <span>{t("이미지 저장소 경로")}</span>
          <span>{t("빌드")}</span>
          <span />
        </div>
        {cur.length === 0 && <div className="px-4 py-6 text-center text-sm text-gray-500">{t("등록한 레지스트리가 없습니다.")}</div>}
        {cur.map((r) => (
          <div key={r.key} className="grid gap-2 border-b border-gray-200 px-4 py-3 last:border-0 sm:grid-cols-[1.1fr_.8fr_1fr_1.2fr_auto_40px] sm:items-center sm:gap-3">
            <Input mono value={r.host} onChange={(e) => upd(r.key, { host: e.target.value.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/.*$/, "") })} placeholder="ghcr.io" aria-label={t("레지스트리 호스트")} />
            <Input mono value={r.username} onChange={(e) => upd(r.key, { username: e.target.value })} placeholder="user" aria-label={t("사용자 이름")} />
            <Input
              mono
              type="password"
              autoComplete="new-password"
              value={r.password ?? ""}
              onChange={(e) => upd(r.key, { password: e.target.value || null })}
              placeholder={r.storedHost === r.host ? t("저장됨 · 바꾸려면 입력") : t("토큰")}
              aria-label={t("비밀번호")}
            />
            <Input
              mono
              value={r.build_repository}
              disabled={!r.for_build}
              onChange={(e) => upd(r.key, { build_repository: e.target.value.toLowerCase().replace(/[^a-z0-9._/-]/g, "") })}
              placeholder={t("예: owner/aven")}
              aria-label={t("이미지 저장소 경로")}
            />
            <label className="flex items-center gap-2 text-xs text-gray-600">
              <input type="checkbox" checked={r.for_build} onChange={(e) => upd(r.key, { for_build: e.target.checked })} />
              {t("빌드에 사용")}
            </label>
            <IconButton label={t("{host} 삭제", { host: r.host || t("레지스트리") })} onClick={() => set(cur.filter((x) => x.key !== r.key))} className="size-9">
              <Trash2 className="size-4" />
            </IconButton>
          </div>
        ))}
      </fieldset>
      </Card>
      {error ? <ErrorBox className="mt-3" error={error} /> : null}
    </div>
  );
}

/** 이미지 참조의 레지스트리 호스트. 생략하면 Docker Hub를 사용한다. */
export function imageHost(image: string): string | null {
  const value = image.trim();
  if (!value) return null;
  const first = value.split("/")[0].toLowerCase();
  return value.includes("/") && (first.includes(".") || first.includes(":") || first === "localhost") ? first : "docker.io";
}
