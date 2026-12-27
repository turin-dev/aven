"use client";

/* 설정 › 통합: 프로젝트의 GitLab·Gitea·Forgejo 연결. 웹훅 비밀은 만들거나 교체한 직후 한 번만 보여 준다. */

import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch, Plus, RotateCcw, Trash2 } from "lucide-react";
import { api, type GitConnection, type GitProvider, type ID } from "@/lib/api";
import { fmtRelative } from "@/lib/format";
import { t, tr } from "@/lib/i18n";
import { qk } from "@/lib/queries";
import { lock } from "@/components/Perm";
import { BrandIcon } from "@/components/ServiceIcon";
import { Button, Card, CopyField, Dialog, EmptyState, ErrorBox, Field, Hint, IconButton, Input, LABEL_CLS, RowList, Select, Spinner, useConfirm } from "@/components/ui";

export const GIT_PROVIDER: Record<GitProvider, string> = { gitlab: "GitLab", gitea: "Gitea", forgejo: "Forgejo" };

const DELIVERY: Record<string, { text: string; tone: string }> = {
  deployed: { text: t("배포했습니다"), tone: "text-success" },
  skipped: { text: t("배포를 건너뛰었습니다"), tone: "text-gray-600" },
  no_match: { text: t("저장소와 브랜치가 맞는 자동 배포 서비스가 없습니다"), tone: "text-warn" },
  blocked: { text: t("정책, 정지 또는 노드 상태 때문에 배포하지 못했습니다"), tone: "text-warn" },
  duplicate: { text: t("이미 처리한 요청입니다"), tone: "text-gray-600" },
  ignored: { text: t("배포할 이벤트가 아닙니다"), tone: "text-gray-600" },
  test: { text: t("시험 요청을 받았습니다"), tone: "text-success" },
  ci: { text: t("CI 결과를 받았습니다"), tone: "text-success" },
  maintenance: { text: t("점검 모드라 배포하지 않았습니다. 점검이 끝나면 다시 보내세요"), tone: "text-warn" },
  invalid_signature: { text: t("비밀이 맞지 않습니다"), tone: "text-danger" },
  invalid_payload: { text: t("읽을 수 없는 요청입니다"), tone: "text-danger" },
};

/** 제공자 화면에서 웹훅을 만드는 순서. */
function SetupSteps({ provider }: { provider: GitProvider }) {
  const b = (s: string) => <b className="text-foreground">{s}</b>;
  return (
    <ol className="list-decimal space-y-1.5 pl-5 text-sm text-gray-600 marker:text-gray-400">
      {provider === "gitlab" ? (
        <>
          <li>{tr("GitLab 프로젝트(또는 그룹)의 {menu}을 엽니다.", { menu: b("Settings › Webhooks › Add new webhook") })}</li>
          <li>{tr("{url}에 웹훅 URL을, {secret}에 비밀을 붙여넣습니다.", { url: b("URL"), secret: b("Secret token") })}</li>
          <li>{tr("{push}를 고릅니다. CI 대기를 쓰면 {ci}도 고르세요.", { push: b("Push events"), ci: b("Pipeline events") })}</li>
        </>
      ) : (
        <>
          <li>{tr("{name} 저장소의 {menu}를 엽니다.", { name: GIT_PROVIDER[provider], menu: b(`Settings › Webhooks › Add webhook › ${GIT_PROVIDER[provider]}`) })}</li>
          <li>{tr("{url}에 웹훅 URL을, {secret}에 비밀을 붙여넣고 형식은 {type}으로 둡니다.", { url: b("Target URL"), secret: b("Secret"), type: b("application/json") })}</li>
          <li>
            {provider === "gitea"
              ? tr("{push}를 고릅니다. CI 대기를 쓰면 {ci}도 고르세요.", { push: b("Push events"), ci: b("Workflow Run") })
              : tr("{push}를 고릅니다. Forgejo 연결은 CI 대기를 지원하지 않습니다.", { push: b("Push events") })}
          </li>
        </>
      )}
      <li>{t("서비스의 저장소 주소와 브랜치를 맞추고 자동 배포를 켭니다. 비공개 저장소는 SSH 주소와 deploy key를 쓰세요.")}</li>
    </ol>
  );
}

function CreateDialog({ pid, onClose, onCreated }: { pid: ID; onClose: () => void; onCreated: (c: GitConnection) => void }) {
  const [provider, setProvider] = useState<GitProvider>("gitlab");
  const [base, setBase] = useState("https://gitlab.com");
  const [ssh, setSsh] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const bad = !!base.trim() && !/^https?:\/\/[^/\s]+/.test(base.trim());
  const submit = async () => {
    if (busy || bad || !base.trim()) return;
    setBusy(true);
    setError(null);
    try {
      onCreated(await api.createGitConnection(pid, { provider, base_url: base.trim(), ssh_host: ssh.trim() }));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open
      onClose={onClose}
      title={t("Git 서버 연결")}
      footer={
        <>
          <Button variant="outline" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} loading={busy} disabled={bad || !base.trim()}>
            {t("만들기")}
          </Button>
        </>
      }
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <Field label={t("제공자|git")}>
          <Select
            value={provider}
            aria-label={t("제공자|git")}
            onChange={(e) => {
              const next = e.target.value as GitProvider;
              setProvider(next);
              if (next === "gitlab" && !base) setBase("https://gitlab.com");
              if (next !== "gitlab" && base === "https://gitlab.com") setBase("");
            }}
          >
            {(Object.keys(GIT_PROVIDER) as GitProvider[]).map((p) => (
              <option key={p} value={p}>
                {GIT_PROVIDER[p]}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={t("인스턴스 주소")}
          hint={t("저장소 주소에서 소유자 앞까지입니다. 포트와 하위 경로가 있으면 함께 적으세요.")}
          error={bad ? t("https:// 또는 http:// 로 시작하는 주소를 입력하세요.") : undefined}
        >
          <Input mono value={base} onChange={(e) => setBase(e.target.value)} placeholder="https://git.example.com:8443/gitea" spellCheck={false} autoComplete="off" />
        </Field>
        <Field label={t("SSH 호스트 (선택)")} hint={t("SSH 저장소 주소의 호스트가 위 주소와 다를 때만 적으세요.")}>
          <Input mono value={ssh} onChange={(e) => setSsh(e.target.value)} placeholder="ssh.example.com:2222" spellCheck={false} autoComplete="off" />
        </Field>
        <button type="submit" hidden />
        {error ? <ErrorBox error={error} /> : null}
      </form>
    </Dialog>
  );
}

function SecretDialog({ c, onClose }: { c: GitConnection; onClose: () => void }) {
  return (
    <Dialog
      open
      wide
      onClose={onClose}
      title={t("{name} 웹훅 등록", { name: GIT_PROVIDER[c.provider] })}
      description={t("비밀은 지금 한 번만 볼 수 있습니다. 잃어버리면 교체하세요.")}
      footer={
        <Button variant="primary" onClick={onClose}>
          {t("완료")}
        </Button>
      }
    >
      <div className="space-y-4">
        <div>
          <div className={LABEL_CLS}>{t("웹훅 URL")}</div>
          <CopyField value={c.webhook_url} label={t("웹훅 URL")} />
        </div>
        <div>
          <div className={LABEL_CLS}>{t("비밀|webhook")}</div>
          <CopyField value={c.secret ?? ""} secret label={t("비밀|webhook")} />
        </div>
        <SetupSteps provider={c.provider} />
      </div>
    </Dialog>
  );
}

export function GitConnections({ pid, canAdmin }: { pid: ID; canAdmin: boolean }) {
  const qc = useQueryClient();
  const list = useQuery({ queryKey: qk.gitConnections(pid), queryFn: () => api.gitConnections(pid) });
  const [creating, setCreating] = useState(false);
  const [revealed, setRevealed] = useState<GitConnection | null>(null);
  const [error, setError] = useState<unknown>(null);
  const { confirm, node } = useConfirm();
  const refresh = () => qc.invalidateQueries({ queryKey: qk.gitConnections(pid) });
  const run = async (fn: () => Promise<unknown>) => {
    setError(null);
    try {
      await fn();
      await refresh();
    } catch (e) {
      setError(e);
    }
  };
  return (
    <>
      <Card
        title={
          <span className="flex items-center gap-2.5">
            <GitBranch className="size-5" /> GitLab · Gitea · Forgejo
          </span>
        }
        description={t("직접 운영하는 서버를 포함해, 브랜치에 푸시하면 이 프로젝트의 서비스를 그 커밋으로 배포합니다.")}
        action={
          <Button size="sm" variant="outline" onClick={() => setCreating(true)} {...lock(canAdmin)}>
            <Plus className="size-3.5" /> {t("연결 추가")}
          </Button>
        }
      >
        {list.error ? (
          <ErrorBox error={list.error} />
        ) : !list.data ? (
          <Spinner />
        ) : !list.data.length ? (
          <EmptyState icon={<GitBranch />} title={t("연결한 Git 서버가 없습니다")}>
            {t("연결을 추가하면 웹훅 URL과 비밀을 드립니다. Git 서버의 저장소 설정에 등록하세요.")}
          </EmptyState>
        ) : (
          <RowList>
            {list.data.map((c) => {
              const last = DELIVERY[c.last_delivery];
              return (
                <li key={c.id} className="space-y-3 px-4 py-3">
                  <div className="flex flex-wrap items-center gap-3">
                    <BrandIcon name={c.provider} className="size-5" />
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-sm font-semibold" title={c.base_url}>
                        {GIT_PROVIDER[c.provider]} <span className="font-mono font-normal text-gray-600">{c.base_url}</span>
                      </div>
                      <div className="text-xs text-gray-500">
                        {c.last_delivery_at ? (
                          <>
                            {fmtRelative(c.last_delivery_at)} · <span className={last?.tone}>{last?.text ?? c.last_delivery}</span>
                          </>
                        ) : (
                          t("아직 받은 요청이 없습니다")
                        )}
                        {c.ssh_host && <span className="font-mono"> · ssh {c.ssh_host}</span>}
                      </div>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() =>
                        confirm({
                          title: t("웹훅 비밀 교체"),
                          message: t("이전 비밀은 바로 쓸 수 없습니다. Git 서버의 웹훅에 새 비밀을 넣기 전까지 푸시해도 배포되지 않습니다."),
                          confirmLabel: t("교체"),
                          danger: true,
                          run: () => run(async () => setRevealed(await api.rotateGitConnection(pid, c.id))),
                        })
                      }
                      {...lock(canAdmin)}
                    >
                      <RotateCcw className="size-3.5" /> {t("비밀 교체")}
                    </Button>
                    <IconButton
                      label={t("{name} 연결 삭제", { name: GIT_PROVIDER[c.provider] })}
                      onClick={() =>
                        confirm({
                          title: t("Git 서버 연결 삭제"),
                          message: t("이 연결의 웹훅은 더 이상 배포하지 않습니다. 서비스와 배포 기록은 그대로입니다."),
                          confirmLabel: t("삭제"),
                          danger: true,
                          run: () => run(() => api.deleteGitConnection(pid, c.id)),
                        })
                      }
                      {...lock(canAdmin)}
                    >
                      <Trash2 className="size-4" />
                    </IconButton>
                  </div>
                  <CopyField value={c.webhook_url} label={t("웹훅 URL")} />
                </li>
              );
            })}
          </RowList>
        )}
        {error ? <ErrorBox className="mt-3" error={error} /> : null}
        <Hint>{t("연결의 비밀로는 이 프로젝트의 서비스만 배포할 수 있습니다.")}</Hint>
      </Card>
      {creating && (
        <CreateDialog
          pid={pid}
          onClose={() => setCreating(false)}
          onCreated={(c) => {
            setCreating(false);
            setRevealed(c);
            void refresh();
          }}
        />
      )}
      {revealed && <SecretDialog c={revealed} onClose={() => setRevealed(null)} />}
      {node}
    </>
  );
}
