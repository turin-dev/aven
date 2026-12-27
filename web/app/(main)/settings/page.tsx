"use client";

import { toast } from "@/lib/uiState";
import Link from "next/link";
import { createPortal } from "react-dom";
import { Suspense, useEffect, useMemo, useState, type ReactNode } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Bell,
  Bot,
  Braces,
  Building2,
  ChartColumn,
  Check,
  ChevronRight,
  Code2,
  Eye,
  EyeOff,
  Flag,
  Folder,
  KeyRound,
  Layers,
  Pencil,
  Plug,
  Plus,
  Settings,
  ShieldCheck,
  Trash2,
  Undo2,
  Users,
  UsersRound,
  X,
} from "lucide-react";
import { api, NOTIFY_EVENTS, type Environment, type NotifyEvent, type PREnvironmentSettings } from "@/lib/api";
import { qk, useCanvas, useCaps, useGithub, useMe, useSharedVariables, useSystem } from "@/lib/queries";
import { ProjectMembers, WorkspaceMembersSettings } from "@/components/MembersSettings";
import { EnvProtectionButton, PendingDeployments } from "@/components/DeployProtection";
import { AccessGroupsSettings, EnvRestrictionToggle, ProjectAccessGroups, RestrictedBadge } from "@/components/AccessControlsSettings";
import { lock, PermFieldset } from "@/components/Perm";
import { NotificationChannels, UsageAlertSettings } from "@/components/NotificationSettings";
import { UsageLimitSettings } from "@/components/UsageLimit";
import { RepoWebhookForm } from "@/components/GitHubConnection";
import { IACSettings } from "@/components/IACSettings";
import { RegistriesView } from "@/components/nodes/RegistriesView";
import { MCPSettings } from "@/components/MCPSettings";
import { FeatureFlags } from "@/components/FeatureFlags";
import { GitConnections } from "@/components/GitConnections";
import { fmtRelative, fmtTime } from "@/lib/format";
import { parseEnvPairs } from "@/lib/dotenv";
import { withCtx } from "@/lib/nav";
import { envColor, useWorkspace, type Workspace } from "@/lib/workspace";
import { BrandIcon } from "@/components/ServiceIcon";
import { DeleteEnvironmentDialog, NewEnvironmentDialog, PRBadge, RenameEnvironmentDialog, isPreview, sortEnvs } from "@/components/Shell";
import { RawEditor, toDotenv } from "@/components/panel/VariablesTab";
import {
  Button,
  Card,
  CopyField,
  Dialog,
  Disclosure,
  ErrorBox,
  Field,
  Hint,
  IconButton,
  Input,
  LABEL_CLS,
  RowList,
  Segmented,
  Select,
  useConfirm,
  useEscape,
  Spinner,
  ToggleRow,
  cx,
} from "@/components/ui";
import { t, tr } from "@/lib/i18n";
import { UnsavedChangesProvider, useUnsavedGuard } from "@/components/SettingsGuard";
import { SettingsNav, type SearchEntry } from "@/components/SettingsNav";
import { rememberSelection } from "@/lib/workspaceSelection";

type SectionId =
  | "general"
  | "iac"
  | "environments"
  | "flags"
  | "shared"
  | "members"
  | "workspace-members"
  | "access-groups"
  | "registries"
  | "integrations"
  | "mcp"
  | "notifications"
  | "usage"
  | "danger";

const ICON: Record<SectionId, ReactNode> = {
  general: <Settings className="size-4" />,
  iac: <Code2 className="size-4" />,
  environments: <Layers className="size-4" />,
  flags: <Flag className="size-4" />,
  shared: <Braces className="size-4" />,
  members: <Users className="size-4" />,
  "workspace-members": <UsersRound className="size-4" />,
  "access-groups": <ShieldCheck className="size-4" />,
  registries: <KeyRound className="size-4" />,
  integrations: <Plug className="size-4" />,
  mcp: <Bot className="size-4" />,
  notifications: <Bell className="size-4" />,
  usage: <ChartColumn className="size-4" />,
  danger: <AlertTriangle className="size-4" />,
};

const LABEL: Record<SectionId, string> = {
  general: t("일반"),
  iac: t("코드형 인프라"),
  environments: t("환경|설정 메뉴"),
  flags: t("기능 플래그"),
  shared: t("공유 변수"),
  members: t("프로젝트 멤버"),
  "workspace-members": t("작업 공간 멤버"),
  "access-groups": t("접근 그룹"),
  registries: t("레지스트리|설정 메뉴"),
  integrations: t("GitHub 및 웹훅"),
  mcp: t("AI 도구 · MCP"),
  notifications: t("알림 채널"),
  usage: t("사용량 알림·한도"),
  danger: t("프로젝트 위험 구역"),
};

/** Left nav groups. A null label draws a divider instead of a heading (danger zone). */
const GROUPS: { label: string | null; ids: SectionId[] }[] = [
  { label: t("프로젝트"), ids: ["general", "members", "environments", "shared", "flags", "iac"] },
  { label: t("통합"), ids: ["integrations", "registries", "mcp"] },
  { label: t("알림·사용량"), ids: ["notifications", "usage"] },
  { label: t("작업 공간"), ids: ["workspace-members", "access-groups"] },
  { label: null, ids: ["danger"] },
];

/** Settings search: card titles per section (as rendered) plus English keywords so either language finds them. */
const SEARCH: SearchEntry<SectionId>[] = [
  { section: "general", title: t("프로젝트 정보"), keywords: `name description rename ${t("이름")} ${t("설명")}` },
  { section: "general", title: t("프로젝트 ID"), keywords: "project id copy" },
  { section: "general", title: t("작업 공간"), keywords: "workspace move transfer" },
  { section: "general", title: t("GitHub 계정"), keywords: "github account clone private repository token" },
  { section: "environments", title: t("PR 환경"), keywords: "pull request preview fork bot" },
  { section: "environments", title: t("배포 보호"), keywords: "deploy protection approval approve freeze window" },
  { section: "environments", title: LABEL.environments, keywords: "environment staging production restrict rename" },
  { section: "shared", title: t("공유 변수"), keywords: "shared variables env secret raw dotenv" },
  { section: "flags", title: t("기능 플래그"), keywords: "feature flag toggle rollout targeting" },
  { section: "flags", title: t("앱에서 읽기"), keywords: "sdk feature flags" },
  { section: "iac", title: t("환경 정의"), keywords: "infrastructure as code json plan apply config" },
  { section: "iac", title: t("CLI로 관리하기"), keywords: "cli config import plan apply" },
  { section: "iac", title: t("Named partial 소유권"), keywords: "partial ownership" },
  { section: "members", title: t("접근 권한"), keywords: `members invite role admin viewer people ${t("초대")} ${t("역할")}` },
  { section: "members", title: t("그룹"), keywords: "access groups" },
  { section: "workspace-members", title: t("자원 한도"), keywords: "resource limits cpu memory volume quota" },
  { section: "access-groups", title: t("접근 그룹 적용"), keywords: "access groups enforce rbac" },
  { section: "access-groups", title: t("그룹"), keywords: "new edit access groups people roles" },
  { section: "registries", title: t("레지스트리"), keywords: "docker registry credentials private image" },
  { section: "integrations", title: t("GitHub 웹훅"), keywords: "github webhook push deploy secret" },
  { section: "integrations", title: "GitLab · Gitea · Forgejo", keywords: "gitlab gitea forgejo codeberg self-hosted webhook push deploy secret" },
  { section: "mcp", title: t("MCP 주소"), keywords: "mcp ai agent claude cursor vscode token" },
  { section: "mcp", title: t("연결 방식"), keywords: "mcp cli http token" },
  { section: "notifications", title: t("알림 채널"), keywords: "notification channel webhook slack discord telegram email test" },
  { section: "usage", title: t("사용량 알림 기준"), keywords: "usage alert threshold cpu memory egress" },
  { section: "usage", title: t("사용량 한도"), keywords: "usage limit stop billing cap" },
  { section: "danger", title: t("프로젝트 삭제"), keywords: "delete project remove" },
  { section: "danger", title: t("서비스 관리"), keywords: "delete service" },
];

const ADMIN_SECTIONS: Record<string, string> = {
  workspace: "users",
  sso: "sso",
  guardrails: "security",
  audit: "audit",
  nodes: "nodes",
  system: "system",
  agent: "agent",
};

/* ── general ─────────────────────────────────────────────────────────── */

function General({ ws }: { ws: Workspace }) {
  const qc = useQueryClient();
  const p = ws.detail!;
  const [name, setName] = useState(p.name);
  const [desc, setDesc] = useState(p.description);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const dirty = name.trim() !== p.name || desc.trim() !== p.description;
  useUnsavedGuard(dirty);
  return (
    <Card title={t("프로젝트 정보")}>
      <form
        className="space-y-6"
        onSubmit={async (e) => {
          e.preventDefault();
          if (!name.trim()) return setError(t("이름을 비워 둘 수 없습니다."));
          setBusy(true);
          setError(null);
          try {
            await api.updateProject(p.id, { name: name.trim(), description: desc.trim() });
            await qc.invalidateQueries({ queryKey: qk.project(p.id) });
            await qc.invalidateQueries({ queryKey: qk.projects });
            toast(t("저장했습니다."));
          } catch (err) {
            setError(err);
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="space-y-6">
          <Field label={t("이름")}>
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label={t("설명")}>
            <Input value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={t("이 프로젝트가 하는 일")} />
          </Field>
          {error ? <ErrorBox error={error} /> : null}
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            <Button type="submit" variant="primary" disabled={!dirty} loading={busy}>
              {t("업데이트")}
            </Button>
            <span className="text-sm tabular-nums text-gray-500">
              {t("{time}에 만들었습니다 · 서비스 {services}개 · 환경 {envs}개", {
                time: fmtTime(p.created_at),
                services: ws.detail?.services.length ?? 0,
                envs: ws.envs.length,
              })}
            </span>
          </div>
        </div>
      </form>
    </Card>
  );
}

/* ── project workspace + github account (v1.6) ───────────────────────── */

const WS_BADGE: Record<string, [string, string]> = {
  default: [t("기본"), "bg-blue-100 text-blue-700"],
  personal: [t("개인"), "bg-gray-100 text-gray-600"],
  team: [t("팀"), "bg-green-100 text-success"],
};

/** 프로젝트가 속한 작업 공간을 보여 주고, 다른 작업 공간으로 옮기고, 클론에 쓸 GitHub 계정을 고른다(프로젝트 admin). */
function ProjectWorkspaceGithub({ ws }: { ws: Workspace }) {
  const qc = useQueryClient();
  const caps = useCaps(ws.pid);
  const me = useMe().data;
  const myConn = useQuery({ queryKey: qk.githubConnection, queryFn: api.githubConnection, staleTime: 30_000 });
  const p = ws.detail!;
  const target = ws.wsList.map((w) => ({ ...w, kind: w.default ? "default" : w.personal ? "personal" : "team" }));
  const cur = ws.wsList.find((w) => w.id === p.workspace_id);
  // member+ 작업 공간으로만 옮길 수 있다(viewer 제외).
  const movable = target.filter((w) => w.role === "owner" || w.role === "admin" || w.role === "member");
  const [moving, setMoving] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const gh = p.github_account ?? null;
  const myConnected = !!myConn.data?.connected;
  const usesMine = gh?.user_id === me?.id;
  // 서버 owner는 GitHub를 연결한 다른 사용자의 연결도 지정할 수 있다(감사 기록에 남는다).
  const isOwner = me?.instance_owner === true;
  const ghOwners = useQuery({ queryKey: ["owner", "github-connections"], queryFn: api.ownerGithubConnections, enabled: isOwner && caps.canAdmin });
  const others = (ghOwners.data ?? []).filter((c) => c.user_id !== me?.id);
  const { confirm, node: confirmNode } = useConfirm();

  const moveTo = async (next: string) => {
    setMoving(true);
    setError(null);
    setBusy(true);
    try {
      await api.moveProject(p.id, next);
      rememberSelection("workspace", next);
      await qc.invalidateQueries({ queryKey: qk.projects });
      await qc.invalidateQueries({ queryKey: qk.project(p.id) });
      toast(t("프로젝트를 옮겼습니다."));
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
      setMoving(false);
    }
  };

  const setGithub = (userID: string | null) =>
    runGh(async () => {
      await api.setProjectGithub(p.id, userID);
      await qc.invalidateQueries({ queryKey: qk.project(p.id) });
    });
  const runGh = async (f: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await f();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Card
        title={t("작업 공간")}
        description={t("이 프로젝트가 속한 작업 공간입니다. 멤버와 접근 권한은 작업 공간을 따릅니다.")}
        className="mt-8 border-t border-gray-200 pt-8"
      >
        <div className="space-y-4">
          <div className="flex items-center gap-2">
            <span className="text-sm font-medium">{cur?.name ?? p.workspace_id}</span>
            {cur && (() => {
              const [label, cls] = WS_BADGE[cur.default ? "default" : cur.personal ? "personal" : "team"];
              return <span className={cx("rounded px-1.5 py-0.5 text-xs font-medium", cls)}>{label}</span>;
            })()}
          </div>
          {caps.canAdmin ? (
            <div className="max-w-md space-y-2">
              <div className={LABEL_CLS}>{t("다른 작업 공간으로 옮기기")}</div>
              <Select
                aria-label={t("옮길 작업 공간")}
                value={p.workspace_id}
                disabled={busy}
                onChange={(e) => {
                  const next = e.target.value;
                  if (next === p.workspace_id) return;
                  const dest = movable.find((w) => w.id === next);
                  confirm({
                    title: t("프로젝트 옮기기"),
                    message: t("{project} 프로젝트를 {workspace} 작업 공간으로 옮깁니다. 멤버와 접근 권한은 대상 작업 공간을 따르게 되어, 지금 이 프로젝트를 보는 사람 중 일부는 접근을 잃을 수 있습니다.", {
                      project: p.name,
                      workspace: dest?.name ?? next,
                    }),
                    confirmLabel: t("옮기기"),
                    run: () => moveTo(next),
                  });
                }}
              >
                {cur && !movable.some((w) => w.id === cur.id) && (
                  <option value={cur.id} disabled>
                    {cur.name}
                  </option>
                )}
                {movable.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                    {w.default ? t(" (기본)") : w.personal ? t(" (개인)") : ""}
                  </option>
                ))}
              </Select>
              <p className="text-xs text-gray-500">{t("member 이상인 작업 공간으로만 옮길 수 있고, 대상에 같은 이름의 프로젝트가 있으면 옮길 수 없습니다.")}</p>
              {moving && <span className="text-xs text-gray-500">{t("옮기는 중…")}</span>}
            </div>
          ) : (
            <p className="text-sm text-gray-500">{t("프로젝트를 옮기려면 프로젝트 admin 권한이 필요합니다.")}</p>
          )}
        </div>
      </Card>

      <Card
        title={
          <span className="flex items-center gap-2.5">
            <BrandIcon name="github" className="size-5" /> {t("GitHub 계정")}
          </span>
        }
        description={t("비공개 저장소 클론과 커밋 상태 표시에 쓸 GitHub 연결입니다.")}
        className="mt-8 border-t border-gray-200 pt-8"
      >
        <div className="space-y-4">
          <div className="text-sm">
            {gh === null ? (
              <span className="text-gray-600">
                {tr("연결 안 됨 ({code} 사용)", { code: <span className="font-mono">AVEN_GITHUB_TOKEN</span> })}
              </span>
            ) : gh.connected ? (
              <span>
                {tr("{name}{login} 계정의 GitHub 연결을 씁니다", {
                  name: <b className="text-foreground">{gh.user_name}</b>,
                  login: gh.login ? <span className="text-gray-500"> · @{gh.login}</span> : null,
                })}
                {usesMine && <span className="text-gray-500"> ({t("내 계정")})</span>}
              </span>
            ) : (
              <span className="text-warn">
                {t("{name}님의 GitHub 연결이 끊겨 있습니다. 비공개 저장소를 클론할 수 없습니다.", { name: gh.user_name })}
              </span>
            )}
          </div>
          {caps.canAdmin ? (
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="primary"
                loading={busy}
                disabled={!myConnected || usesMine}
                title={!myConnected ? t("먼저 계정 설정에서 내 GitHub 계정을 연결하세요") : undefined}
                onClick={() => me && setGithub(me.id)}
              >
                <BrandIcon name="github" className="size-4" /> {t("내 GitHub 계정 사용")}
              </Button>
              <Button variant="outline" loading={busy} disabled={gh === null} onClick={() => setGithub(null)}>
                {t("해제")}
              </Button>
              {isOwner && others.length > 0 && (
                <Select
                  aria-label={t("다른 사용자의 GitHub 연결 지정")}
                  className="w-auto"
                  value=""
                  disabled={busy}
                  onChange={(e) => {
                    const c = others.find((o) => o.user_id === e.target.value);
                    if (c)
                      confirm({
                        title: t("다른 사용자의 GitHub 연결 지정"),
                        message: t("이 프로젝트는 앞으로 {name}(@{login})의 GitHub 연결로 클론·배포합니다. 그 사람의 비공개 저장소 권한을 쓰게 되며, 서버 owner 권한 사용으로 감사 기록에 남습니다.", {
                          name: c.user_name,
                          login: c.login,
                        }),
                        confirmLabel: t("지정"),
                        danger: true,
                        run: () => setGithub(c.user_id),
                      });
                  }}
                >
                  <option value="">{t("다른 사용자의 연결 지정 (서버 owner)…")}</option>
                  {others.map((c) => (
                    <option key={c.user_id} value={c.user_id} disabled={c.user_id === gh?.user_id}>
                      {c.user_name} · @{c.login}
                    </option>
                  ))}
                </Select>
              )}
              {!myConnected && (
                <span className="text-xs text-gray-500">
                  {tr("내 계정을 쓰려면 먼저 {link}에서 GitHub를 연결하세요.", {
                    link: <Link href="/account/?section=integrations" className="text-pink-600 hover:underline">{t("계정 설정")}</Link>,
                  })}
                </span>
              )}
            </div>
          ) : (
            <p className="text-sm text-gray-500">{t("GitHub 계정을 바꾸려면 프로젝트 admin 권한이 필요합니다.")}</p>
          )}
          {error ? <ErrorBox error={error} /> : null}
        </div>
      </Card>
      {confirmNode}
    </>
  );
}

function EnvRow({ env, ws, onRename, onDelete }: { env: Environment; ws: Workspace; onRename: () => void; onDelete: () => void }) {
  const caps = useCaps(ws.pid);
  const hidden = env.restricted && !caps.canAdmin; // 제한된 환경(Environment RBAC): 리소스는 프로젝트 admin만
  const canvas = useCanvas(env.id, !hidden);
  const def = env.id === ws.detail?.default_environment_id;
  const list = canvas.data?.services ?? [];
  const online = list.filter((s) => s.instance.status === "online" || s.instance.status === "scheduled").length;
  const href = withCtx("/", { project: ws.pid, env: env.name, ws: ws.wsid });
  return (
    <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <Link href={href} aria-current={ws.env?.id === env.id || undefined} className="min-w-0 break-all font-medium hover:underline">
            {env.name}
          </Link>
          {ws.env?.id === env.id && <Check className="size-4 shrink-0 text-pink-600" aria-hidden />}
          {def && <span className="rounded bg-green-100 px-1.5 py-0.5 text-xs font-medium text-success">{t("기본")}</span>}
          {env.restricted && <RestrictedBadge />}
          <PRBadge env={env} link />
        </div>
        <p className="mt-1 text-xs tabular-nums text-muted">
          {hidden ? t("Admin 전용") : canvas.isPending ? "…" : t("서비스 {count}개 · 실행 중 {online}개", { count: list.length, online })} · {t("{time} 생성", { time: fmtRelative(env.created_at) })}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <EnvProtectionButton env={env} canAdmin={caps.canAdmin} hidden={!!hidden} />
        <EnvRestrictionToggle env={env} canAdmin={caps.canAdmin} />
        <IconButton label={t("{name} 이름 바꾸기", { name: env.name })} onClick={onRename} {...lock(caps.canEdit && !hidden)}>
          <Pencil className="size-4" />
        </IconButton>
        <IconButton label={t("{name} 삭제", { name: env.name })} onClick={onDelete} disabled={ws.envs.length <= 1} {...lock(caps.canAdmin)}>
          <Trash2 className="size-4" />
        </IconButton>
      </div>
    </li>
  );
}

function Environments({ ws }: { ws: Workspace }) {
  const [creating, setCreating] = useState(false);
  const [renaming, setRenaming] = useState<Environment | null>(null);
  const [deleting, setDeleting] = useState<Environment | null>(null);
  const router = useRouter();
  const caps = useCaps(ws.pid);
  return (
    <>
      {ws.env && !(ws.env.restricted && !caps.canAdmin) && (
        <div className="mb-6 empty:hidden">
          <PendingDeployments env={ws.env} pid={ws.pid} />
        </div>
      )}
      <Card
        description={t("환경마다 서비스 설정, 변수, 도메인, 볼륨이 따로 있습니다.")}
        action={
          <Button variant="primary" onClick={() => setCreating(true)} {...lock(caps.canEdit)}>
            <Plus className="size-3.5" /> {t("새 환경")}
          </Button>
        }
      >
        <RowList>
          {sortEnvs(ws.envs).map((e) => (
            <EnvRow key={e.id} env={e} ws={ws} onRename={() => setRenaming(e)} onDelete={() => setDeleting(e)} />
          ))}
        </RowList>
      </Card>
      <PermFieldset readOnly={!caps.canAdmin} note={t("PR 미리보기 설정은 프로젝트 admin만 바꿀 수 있습니다.")} className="mt-8 max-w-3xl border-t border-gray-200 pt-8">
        <PREnvironments ws={ws} />
      </PermFieldset>
      <NewEnvironmentDialog ws={ws} open={creating} onClose={() => setCreating(false)} />
      <RenameEnvironmentDialog
        env={renaming}
        onClose={() => setRenaming(null)}
        onRenamed={(e) => e.id === ws.env?.id && router.replace(withCtx("/settings/", { project: ws.pid, env: e.name, ws: ws.wsid }, { section: "environments" }))}
      />
      <DeleteEnvironmentDialog
        env={deleting}
        onClose={() => setDeleting(null)}
        onDeleted={() => {
          if (deleting?.id === ws.env?.id) router.replace(withCtx("/settings/", { project: ws.pid, ws: ws.wsid }, { section: "environments" }));
        }}
      />
    </>
  );
}

const PR_DEFAULTS: PREnvironmentSettings = { enabled: false, base_environment_id: null, auto_delete: true, domain: true, focused: false, comment: false };

/** PR preview environments: one `pr-<number>` environment per GitHub pull request, forked from a base environment. */
function PREnvironments({ ws }: { ws: Workspace }) {
  const [open, setOpen] = useState(false);
  useEscape(() => setOpen(false), open);
  const p = ws.detail!;
  const enabled = !!p.pr_environments?.enabled;
  return (
    <Card
      title={t("PR 환경")}
      description={t("GitHub PR이 열리면 Aven이 자동으로 환경을 만들고, PR이 닫히면 정리합니다.")}
      action={
        <Button variant="default" onClick={() => setOpen(true)}>
          {enabled ? t("PR 환경 설정") : t("PR 환경 켜기")}
        </Button>
      }
    >
      {open &&
        createPortal(
          <div className="fixed inset-0 z-[10000] flex animate-modal-overlay-in items-center justify-center bg-black/[.45] p-4 dark:bg-black/80" onMouseDown={(e) => e.target === e.currentTarget && setOpen(false)}>
            <div role="dialog" aria-modal="true" aria-labelledby="pr-env-dialog-title" className="relative max-h-[90vh] w-full max-w-[640px] animate-modal-scale-in overflow-y-auto rounded-lg bg-background p-6 dark:bg-secondaryBg">
              <div className="mb-4 flex items-center">
                <h2 id="pr-env-dialog-title" className="text-xl font-semibold">{t("PR 환경")}</h2>
                <IconButton label={t("닫기")} size="sm" onClick={() => setOpen(false)} className="ml-auto">
                  <X />
                </IconButton>
              </div>
              <PRForm ws={ws} />
            </div>
          </div>,
          document.body,
        )}
    </Card>
  );
}

function PRForm({ ws }: { ws: Workspace }) {
  const qc = useQueryClient();
  const sys = useSystem();
  const p = ws.detail!;
  const saved0 = p.pr_environments ?? PR_DEFAULTS;
  const forks0 = p.pr_from_forks ?? false;
  const bots0 = p.pr_from_bots ?? false;
  const [cfg, setCfg] = useState<PREnvironmentSettings>(saved0);
  const [forks, setForks] = useState(forks0);
  const [bots, setBots] = useState(bots0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  // Background refetches hand us a new object with the same content; only reset the draft when the saved values change.
  const savedKey = JSON.stringify([saved0, forks0, bots0]);
  useEffect(() => {
    const [c, f, b] = JSON.parse(savedKey) as [PREnvironmentSettings, boolean, boolean];
    setCfg(c);
    setForks(f);
    setBots(b);
  }, [savedKey]);
  const dirty = JSON.stringify(cfg) !== JSON.stringify(saved0) || forks !== forks0 || bots !== bots0;
  useUnsavedGuard(dirty);
  const standard = ws.envs.filter((e) => !isPreview(e));
  const defName = standard.find((e) => e.id === p.default_environment_id)?.name ?? t("기본 환경");
  const previews = ws.envs.filter(isPreview);
  const set = (patch: Partial<PREnvironmentSettings>) => {
    setCfg((c) => ({ ...c, ...patch }));
    setSaved(false);
  };
  return (
    <form
      className="w-full"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        setError(null);
        try {
          await api.updateProject(p.id, { pr_environments: cfg, pr_from_forks: forks, pr_from_bots: bots });
          await qc.invalidateQueries({ queryKey: qk.project(p.id) });
          setSaved(true);
          toast(t("저장했습니다."));
        } catch (err) {
          setError(err);
        } finally {
          setBusy(false);
        }
      }}
    >
      <p className="px-5 text-sm text-gray-600">
        {tr("PR마다 base 환경을 복사한 {env} 환경을 만들고 PR 브랜치를 배포합니다.", { env: <span className="font-mono">pr-&lt;{t("번호")}&gt;</span> })}
      </p>
      <div className="space-y-5 px-5 py-5">
        <ToggleRow
          label={t("PR 환경 사용")}
          description={t("base 환경에서 PR 저장소와 PR base 브랜치를 쓰는 서비스가 있을 때만 만듭니다.")}
          checked={cfg.enabled}
          onChange={(v) => set({ enabled: v })}
        >
          {cfg.enabled && (
            <Hint className="!mt-0">{tr("GitHub 웹훅에 {event} 이벤트가 필요합니다.", { event: <b className="text-foreground">Pull requests</b> })}</Hint>
          )}
        </ToggleRow>
        <Field label={t("base 환경")} hint={t("설정, 변수, 공유 변수를 복사하고 볼륨은 데이터 없이 새로 만듭니다.")}>
          <Select
            value={cfg.base_environment_id ?? ""}
            onChange={(e) => set({ base_environment_id: e.target.value || null })}
            disabled={!cfg.enabled}
          >
            <option value="">{t("프로젝트 기본 환경 ({name})", { name: defName })}</option>
            {standard.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </Select>
        </Field>
        <ToggleRow
          label={t("PR이 닫히면 삭제")}
          description={t("병합되거나 닫힌 PR의 환경을 컨테이너와 볼륨까지 지웁니다.")}
          checked={cfg.auto_delete}
          onChange={(v) => set({ auto_delete: v })}
          disabled={!cfg.enabled}
        />
        <ToggleRow
          label={t("도메인 생성")}
          description={tr("도메인이 있던 서비스에 {domain} 도메인을 붙입니다.", {
            domain: <span className="font-mono">&lt;{t("서비스")}&gt;-pr-&lt;{t("번호")}&gt;</span>,
          })}
          checked={cfg.domain}
          onChange={(v) => set({ domain: v })}
          disabled={!cfg.enabled}
        >
          {cfg.domain && sys.data && !sys.data.base_domain && (
            <Hint tone="warn" className="!mt-0">
              {t("서버에 AVEN_BASE_DOMAIN이 없어 도메인을 만들 수 없습니다.")}
            </Hint>
          )}
        </ToggleRow>
        <ToggleRow
          label={t("fork PR 허용")}
          description={t("다른 저장소(fork)에서 온 PR도 배포합니다.")}
          checked={forks}
          onChange={(v) => (setForks(v), setSaved(false))}
          disabled={!cfg.enabled}
        >
          {forks && (
            <Hint tone="warn" className="!mt-0">
              {t("외부 코드가 이 서버에서 변수와 함께 실행됩니다. 신뢰할 수 있는 저장소에서만 켜 두세요.")}
            </Hint>
          )}
        </ToggleRow>
        <ToggleRow
          label={t("집중형 PR 환경")}
          description={t("바뀐 파일과 관련된 서비스만 배포합니다.")}
          checked={cfg.focused}
          onChange={(v) => set({ focused: v })}
          disabled={!cfg.enabled}
        >
          {cfg.focused && (
            <Hint className="!mt-0">
              {t("변경 파일이 watch paths 또는 루트 디렉터리에 맞는 저장소 서비스와 그 변수 참조 의존 서비스만 배포합니다. 나머지 서비스의 참조 값은 base 환경에서 가져옵니다.")}
            </Hint>
          )}
        </ToggleRow>
        <ToggleRow
          label={t("봇 PR 환경 허용")}
          description={t("Dependabot, Renovate 등 GitHub 봇이 연 PR에도 미리보기 환경을 만듭니다.")}
          checked={bots}
          onChange={(v) => (setBots(v), setSaved(false))}
          disabled={!cfg.enabled}
        />
        <ToggleRow
          label={t("PR에 댓글 남기기")}
          description={t("서비스별 배포 상태, 미리보기 주소, 로그 링크를 PR 댓글 하나에 적고 계속 고칩니다.")}
          checked={!!cfg.comment}
          onChange={(v) => set({ comment: v })}
          disabled={!cfg.enabled}
        >
          {cfg.comment && (
            <Hint className="!mt-0">
              {p.github_account?.connected && p.github_account.login
                ? t("댓글은 이 프로젝트에 연결된 GitHub 계정(@{login}) 이름으로 올라갑니다.", { login: p.github_account.login })
                : tr("댓글은 {token}의 계정 이름으로 올라갑니다.", { token: <span className="font-mono">AVEN_GITHUB_TOKEN</span> })}{" "}
              {t("공개 저장소에서는 누구나 서비스 이름, 미리보기 주소, 대시보드 주소를 볼 수 있습니다. 토큰에 Issues 또는 Pull requests 쓰기 권한이 필요합니다.")}
            </Hint>
          )}
        </ToggleRow>
        <div className="flex items-center gap-3">
          <Button type="submit" variant="primary" disabled={!dirty} loading={busy}>
            {t("저장")}
          </Button>
          {previews.length > 0 && <span className="ml-auto text-sm tabular-nums text-gray-500">{t("미리보기 환경 {count}개", { count: previews.length })}</span>}
        </div>
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </form>
  );
}

/* ── shared variables ────────────────────────────────────────────────── */

const KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

function SharedEditor({ env }: { env: Environment }) {
  const qc = useQueryClient();
  const shared = useSharedVariables(env.id);
  const [draft, setDraft] = useState<Record<string, string> | null>(null);
  const [shown, setShown] = useState<Set<string>>(new Set());
  const [newK, setNewK] = useState("");
  const [newV, setNewV] = useState("");
  const [raw, setRaw] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  const base = shared.data ?? {};
  const cur = draft ?? base;
  const keys = useMemo(() => [...new Set([...Object.keys(base), ...Object.keys(cur)])].sort(), [base, cur]);
  const changes = keys.filter((k) => base[k] !== cur[k]).length;
  useUnsavedGuard(changes > 0 || !!newK || !!newV);

  if (shared.isPending) return <Spinner />;
  if (shared.error) return <ErrorBox error={shared.error} />;

  const set = (next: Record<string, string>) => {
    setDraft(next);
    setSaved(false);
  };

  return (
    <div className="px-4 pb-4">
      <div className="flex items-center gap-2 border-b border-gray-200 pb-3">
        <span className="mr-auto text-sm tabular-nums text-gray-600">
          {t("{count}개 변수", { count: Object.keys(cur).length })}
        </span>
        <Button variant="ghost" onClick={() => setRaw(true)} className="text-foreground/90">
          <Braces className="size-4 text-pink-600" /> {t("RAW 편집")}
        </Button>
      </div>
      <ul className="mt-2">
        {keys.map((k) => {
          const deleted = !(k in cur);
          const changed = !deleted && base[k] !== cur[k];
          return (
            <li key={k} className={cx("group flex h-11 items-center gap-3 rounded px-3 hover:bg-secondaryBg dark:hover:bg-gray-100", deleted && "opacity-50")}>
              <span className={cx("flex w-[38%] min-w-0 shrink-0 items-center gap-2 font-mono text-sm", deleted && "line-through")}>
                <span className="truncate">{k}</span>
                {(changed || deleted) && <span className={cx("size-1.5 rounded-full", deleted ? "bg-red-600" : !(k in base) ? "bg-green-600" : "bg-pink-600")} />}
              </span>
              {shown.has(k) && !deleted ? (
                <Input
                  mono
                  size="sm"
                  value={cur[k]}
                  onChange={(e) => set({ ...cur, [k]: e.target.value })}
                  aria-label={t("{key} 값", { key: k })}
                  className="h-8 flex-1"
                />
              ) : (
                <span className="min-w-0 flex-1 font-mono text-sm">*******</span>
              )}
              {deleted ? (
                <IconButton label={t("{key} 삭제 취소", { key: k })} onClick={() => set({ ...cur, [k]: base[k] })}>
                  <Undo2 className="size-4" />
                </IconButton>
              ) : (
                <>
                  <IconButton
                    label={shown.has(k) ? t("{key} 숨기기", { key: k }) : t("{key} 보기/편집", { key: k })}
                    onClick={() =>
                      setShown((s) => {
                        const n = new Set(s);
                        if (n.has(k)) n.delete(k);
                        else n.add(k);
                        return n;
                      })
                    }
                  >
                    {shown.has(k) ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </IconButton>
                  <IconButton
                    label={t("{key} 삭제", { key: k })}
                    onClick={() => {
                      const n = { ...cur };
                      delete n[k];
                      set(n);
                    }}
                  >
                    <Trash2 className="size-4" />
                  </IconButton>
                </>
              )}
            </li>
          );
        })}
      </ul>
      <form
        className="mt-3 grid gap-2 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto]"
        onSubmit={(e) => {
          e.preventDefault();
          const k = newK.trim();
          if (!KEY_RE.test(k)) return setError(t("이름은 영문, 숫자, 밑줄(_)만 쓸 수 있고 숫자로 시작할 수 없습니다."));
          setError(null);
          set({ ...cur, [k]: newV });
          setNewK("");
          setNewV("");
        }}
      >
        <Input mono value={newK} onChange={(e) => setNewK(e.target.value)} placeholder="VARIABLE_NAME" aria-label={t("새 공유 변수 이름")} />
        <Input mono value={newV} onChange={(e) => setNewV(e.target.value)} placeholder={t("값")} aria-label={t("새 공유 변수 값")} autoComplete="off" />
        <Button type="submit" variant="accent" size="lg" disabled={!newK.trim()}>
          <Plus className="size-4" /> {t("추가")}
        </Button>
      </form>
      <div className="mt-5 flex items-center gap-3">
        <Button
          variant="primary"
          disabled={changes === 0}
          loading={busy}
          onClick={async () => {
            setBusy(true);
            setError(null);
            try {
              await api.setSharedVariables(env.id, cur);
              await qc.invalidateQueries({ queryKey: qk.shared(env.id) });
              setDraft(null);
              setSaved(true);
              toast(t("저장했습니다. 이 변수를 참조하는 서비스는 다음 배포부터 새 값을 씁니다."));
            } catch (e) {
              setError(e);
            } finally {
              setBusy(false);
            }
          }}
        >
          {changes ? t("변경 사항 {count}개 저장", { count: changes }) : t("저장")}
        </Button>
        {changes > 0 && (
          <Button variant="ghost" onClick={() => setDraft(null)}>
            {t("되돌리기")}
          </Button>
        )}
      </div>
      {error ? <ErrorBox className="mt-3" error={error} /> : null}
      {raw && (
        <RawEditor
          title={t("{name} 공유 변수 RAW 편집", { name: env.name })}
          initial={toDotenv(cur)}
          onClose={() => setRaw(false)}
          onApply={(text) => {
            const pairs = parseEnvPairs(text);
            const ok = pairs.filter(([k]) => KEY_RE.test(k));
            set(Object.fromEntries(ok));
            setRaw(false);
            if (ok.length < pairs.length)
              toast(t("이름이 올바르지 않은 변수 {count}개는 건너뛰었습니다: {keys}", { count: pairs.length - ok.length, keys: pairs.filter(([k]) => !KEY_RE.test(k)).map(([k]) => k).slice(0, 5).join(", ") }), "warning");
          }}
        />
      )}
    </div>
  );
}

function SharedEnvRow({ env, open: init, canEdit }: { env: Environment; open: boolean; canEdit: boolean }) {
  const [open, setOpen] = useState(init);
  // Once opened, keep the editor mounted while collapsed so an unsaved draft survives collapsing the row.
  const [mounted, setMounted] = useState(init);
  const shared = useSharedVariables(env.id);
  const n = Object.keys(shared.data ?? {}).length;
  return (
    <li>
      <button type="button" onClick={() => (setOpen((o) => !o), setMounted(true))} aria-expanded={open} className="flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left hover:bg-gray-100/50">
        <ChevronRight className={cx("size-4 text-gray-500 transition-transform", open && "rotate-90")} />
        <span className="min-w-0 flex-1 break-all text-base font-medium">{env.name}</span>
        <span className="text-sm tabular-nums text-gray-500">{shared.isPending ? "…" : t("변수 {count}개", { count: n })}</span>
        <Braces className="size-4 text-gray-500" />
      </button>
      {mounted && (
        <fieldset hidden={!open} disabled={!canEdit} className="min-w-0">
          <SharedEditor env={env} />
        </fieldset>
      )}
    </li>
  );
}

function Shared({ ws, canEdit }: { ws: Workspace; canEdit: boolean }) {
  return (
    <Card>
      <p className="mb-4 text-sm text-muted">
        {tr("환경 안의 모든 서비스가 {ref}으로 참조할 수 있는 변수입니다.", {
          ref: <span className="font-mono text-foreground">{t("${{shared.이름}}")}</span>,
        })}
      </p>
      {!canEdit && <PermFieldset readOnly note={t("공유 변수는 member 이상만 바꿀 수 있습니다.")}>{null}</PermFieldset>}
      <RowList>
        {ws.envs.map((e) => (
          <SharedEnvRow key={e.id} env={e} canEdit={canEdit} open={e.id === ws.env?.id} />
        ))}
      </RowList>
    </Card>
  );
}

/* ── integrations ────────────────────────────────────────────────────── */

const EVENT_LABEL: Record<NotifyEvent, string> = {
  "deploy.success": t("배포 성공"),
  "deploy.failed": t("배포 실패"),
  "deploy.crashed": t("크래시"),
  "volume.backup.failed": t("백업 실패"),
  "volume.near_limit": t("볼륨 90% 도달"),
  "volume.limit_exceeded": t("볼륨 상한 초과"),
};

function Pill({ ok, yes, no }: { ok: boolean; yes: string; no: string }) {
  return (
    <span
      className={cx(
        "inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-xs font-medium",
        ok ? "bg-green-100 text-success" : "bg-warn-surface text-warn",
      )}
    >
      {ok ? <Check className="size-3" /> : <X className="size-3" />}
      {ok ? yes : no}
    </span>
  );
}

/** 통합 › GitHub 웹훅: the server's payload URL, a one-click repository webhook with the user's GitHub connection, and the manual steps folded below. */
function GitHubWebhook() {
  const gh = useGithub();
  return (
    <Card
      title={
        <span className="flex items-center gap-2.5">
          <BrandIcon name="github" className="size-5" /> {t("GitHub 웹훅")}
        </span>
      }
      description={t("자동 배포가 켜진 서비스는 브랜치에 푸시하면 배포됩니다.")}
    >
      <div className="space-y-5">
        {gh.error ? (
          <ErrorBox error={gh.error} />
        ) : !gh.data ? (
          <Spinner />
        ) : (
          <>
            <div>
              <div className={LABEL_CLS}>Payload URL</div>
              <CopyField value={gh.data.webhook_url} label={t("웹훅 URL")} />
            </div>
            <div className="flex flex-wrap gap-2">
              <Pill ok={gh.data.secret_configured} yes={t("웹훅 시크릿 설정됨")} no={t("웹훅 시크릿 없음")} />
              <Pill ok={gh.data.token_configured} yes={t("GitHub 토큰 있음")} no={t("GitHub 토큰 없음")} />
            </div>
            {!gh.data.secret_configured && (
              <p className="text-sm text-warn">
                {tr("서버에 {name}이 없으면 서명을 확인할 수 없어 웹훅을 받지 않습니다.", { name: <span className="font-mono">AVEN_GITHUB_WEBHOOK_SECRET</span> })}
              </p>
            )}
            {!gh.data.token_configured && (
              <p className="text-sm text-gray-600">
                {tr("비공개 저장소를 클론하려면 {link}에서 GitHub를 연결하거나 서버에 {token}을 설정하세요.", {
                  link: (
                    <Link href="/account/?section=integrations" className="text-pink-600 hover:underline">
                      {t("계정 설정")}
                    </Link>
                  ),
                  token: <span className="font-mono">AVEN_GITHUB_TOKEN</span>,
                })}
              </p>
            )}
            <RepoWebhookForm />
            <Disclosure label={t("직접 만드는 방법")}>
              <ol className="list-decimal space-y-1.5 pl-5 text-sm text-gray-600 marker:text-gray-400">
                  <li>
                    {tr("GitHub 저장소의 {menu}을 엽니다.", { menu: <b className="text-foreground">Settings › Webhooks › Add webhook</b> })}
                  </li>
                  <li>
                    {tr("{url}에 위 주소를 붙여넣고, {type}은 {value}으로 고릅니다.", {
                      url: <b className="text-foreground">Payload URL</b>,
                      type: <b className="text-foreground">Content type</b>,
                      value: <span className="font-mono text-foreground">application/json</span>,
                    })}
                  </li>
                  <li>
                    {tr("{field}에 서버의 {name} 값을 넣습니다.", {
                      field: <b className="text-foreground">Secret</b>,
                      name: <span className="font-mono text-foreground">AVEN_GITHUB_WEBHOOK_SECRET</span>,
                    })}
                  </li>
                  <li>
                    {tr("이벤트는 {push}를 고르고 저장합니다. PR 미리보기 환경을 쓰면 {pr}, CI 대기를 쓰면 {checks} 또는 {runs}도 고르세요.", {
                      push: <b className="text-foreground">Pushes</b>,
                      pr: <b className="text-foreground">Pull requests</b>,
                      checks: <b className="text-foreground">Check suites</b>,
                      runs: <b className="text-foreground">Workflow runs</b>,
                    })}
                  </li>
                  <li>{t("서비스 설정 › 소스에서 저장소, 브랜치, 자동 배포를 확인하세요.")}</li>
                </ol>
            </Disclosure>
          </>
        )}
      </div>
    </Card>
  );
}

/**
 * The project webhook from before notification channels (notify_webhook_url + notify_events). The server still delivers it
 * as an implicit channel, so it stays editable here, on the notifications page, while one is set; clearing the URL removes it.
 */
function LegacyNotifyWebhook({ ws }: { ws: Workspace }) {
  const qc = useQueryClient();
  const p = ws.detail!;
  const [url, setUrl] = useState(p.notify_webhook_url ?? "");
  const [events, setEvents] = useState<NotifyEvent[]>(p.notify_events);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const dirty = (url.trim() || null) !== p.notify_webhook_url || [...events].sort().join() !== [...p.notify_events].sort().join();
  useUnsavedGuard(dirty);
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        if (url.trim() && !/^https:\/\//.test(url.trim())) return setError(t("https://로 시작하는 주소를 입력하세요."));
        setBusy(true);
        setError(null);
        try {
          await api.updateProject(p.id, { notify_webhook_url: url.trim() || null, notify_events: events });
          await qc.invalidateQueries({ queryKey: qk.project(p.id) });
          toast(t("저장했습니다."));
        } catch (err) {
          setError(err);
        } finally {
          setBusy(false);
        }
      }}
    >
      <Card
        title={t("예전 알림 웹훅")}
        description={t("알림 채널 전에 만든 프로젝트 웹훅입니다. 주소를 비우고 저장하면 지워집니다.")}
        footer={
          <Button type="submit" variant="primary" disabled={!dirty} loading={busy}>
            {t("저장")}
          </Button>
        }
      >
        <div className="space-y-5">
            <Field label={t("웹훅 URL")}>
              <Input mono value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://discord.com/api/webhooks/…" />
            </Field>
            <fieldset>
              <legend className={LABEL_CLS}>{t("보낼 이벤트")}</legend>
              <div className="grid gap-2 sm:grid-cols-2">
                {NOTIFY_EVENTS.map((ev) => (
                  <label key={ev} className="flex cursor-pointer items-center gap-2.5 rounded-md border border-gray-200 px-3 py-2.5 text-sm hover:border-gray-300">
                    <input
                      type="checkbox"
                      checked={events.includes(ev)}
                      onChange={(e) => {
                        setEvents((cur) => (e.target.checked ? [...cur, ev] : cur.filter((x) => x !== ev)));
                      }}
                      className="size-4 cursor-pointer accent-pink-500"
                    />
                    <span className="flex-1">{EVENT_LABEL[ev]}</span>
                    <span className="font-mono text-xs text-gray-400">{ev}</span>
                  </label>
                ))}
              </div>
            </fieldset>
              {error ? <ErrorBox error={error} /> : null}
        </div>
      </Card>
    </form>
  );
}

/* ── system ──────────────────────────────────────────────────────────── */

/* ── danger ──────────────────────────────────────────────────────────── */

function DangerNote({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-start gap-3 rounded-md border border-red-200 px-4 py-3 text-sm text-danger">
      <AlertTriangle className="mt-0.5 size-4 shrink-0" />
      {children}
    </div>
  );
}

function Danger({ ws }: { ws: Workspace }) {
  const qc = useQueryClient();
  const router = useRouter();
  const p = ws.detail!;
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const remove = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.deleteProject(p.id);
      rememberSelection("project", null);
      await qc.invalidateQueries({ queryKey: qk.projects });
      router.replace("/");
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };
  return (
    <>
      <Card title={t("서비스 관리")}>
        <div className="space-y-4">
          <DangerNote>{t("서비스를 프로젝트에서 삭제하면 모든 환경의 데이터와 배포가 영구 삭제됩니다. 서비스는 캔버스의 서비스 설정에서 삭제하세요.")}</DangerNote>
          <RowList>
            {p.services.map((sv) => (
              <li key={sv.id} className="flex items-center gap-3 px-4 py-3">
                <span className="min-w-0 flex-1 truncate text-sm font-medium">{sv.name}</span>
                <Link
                  href={withCtx("/", { project: p.id, env: ws.env?.name, ws: ws.wsid }, { svc: sv.id, tab: "settings" })}
                  className="inline-flex h-[26px] items-center rounded-md border border-red-200 px-1.5 text-xs text-red-500 hover:bg-red-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-red-600 dark:text-red-700"
                >
                  {t("삭제…")}
                </Link>
              </li>
            ))}
          </RowList>
        </div>
      </Card>
      <Card title={t("프로젝트 삭제")}>
        <div className="space-y-4">
          <DangerNote>{t("프로젝트를 삭제하면 모든 환경의 서비스, 컨테이너, 볼륨, 배포 기록이 영구 삭제됩니다. 되돌릴 수 없습니다.")}</DangerNote>
          <Button variant="danger" onClick={() => (setTyped(""), setError(null), setOpen(true))}>
            {t("프로젝트 삭제")}
          </Button>
        </div>
      </Card>
      <Dialog
        open={open}
        onClose={() => !busy && setOpen(false)}
        title={t("{name} 삭제", { name: p.name })}
        footer={
          <>
            <Button variant="outline" onClick={() => setOpen(false)} disabled={busy}>
              {t("취소")}
            </Button>
            <Button
              variant="danger"
              loading={busy}
              disabled={typed !== p.name}
              onClick={remove}
            >
              {t("영구 삭제")}
            </Button>
          </>
        }
      >
        <form
          className="space-y-3 pt-1"
          onSubmit={(e) => {
            e.preventDefault();
            if (typed === p.name && !busy) void remove();
          }}
        >
          <p>
            {tr("서비스 {count}개와 볼륨 데이터가 모두 지워집니다. 확인을 위해 프로젝트 이름 {name}을 입력하세요.", {
              count: p.services.length,
              name: <span className="font-mono text-foreground">{p.name}</span>,
            })}
          </p>
          <Input mono autoFocus value={typed} onChange={(e) => setTyped(e.target.value)} aria-label={t("프로젝트 이름 확인")} autoComplete="off" />
          {error ? <ErrorBox error={error} /> : null}
        </form>
      </Dialog>
    </>
  );
}
/* ── page ────────────────────────────────────────────────────────────── */

function isWorkspaceSection(section: SectionId) {
  return section === "workspace-members" || section === "access-groups";
}

function SettingsContent({ section, ws, caps }: { section: SectionId; ws: Workspace; caps: ReturnType<typeof useCaps> }) {
  if (ws.error) return <ErrorBox error={ws.error} />;
  if (section === "workspace-members" && ws.curWorkspace) return <WorkspaceMembersSettings key={ws.wsid} ws={ws} />;
  if (section === "access-groups" && ws.wsid) return <AccessGroupsSettings key={ws.wsid} wsid={ws.wsid} />;
  if (isWorkspaceSection(section)) return ws.isPending ? <Spinner /> : <p className="text-sm text-muted">{t("작업 공간을 찾을 수 없습니다.")}</p>;
  const project = ws.detail;
  if (!project) {
    if (ws.isPending) return <Spinner />;
    return (
      <div className="space-y-2 text-sm">
        <p className="text-muted">{t("설정을 보려면 프로젝트를 선택하세요.")}</p>
        <Link href={withCtx("/projects/", { ws: ws.wsid })} className="text-pink-600 hover:underline">{t("프로젝트 목록 열기")}</Link>
      </div>
    );
  }

  switch (section) {
    case "general":
      return (
        <>
          {caps.readOnly && (
            <p className="mb-4 max-w-3xl rounded-md border border-border bg-gray-100 px-3 py-2 text-sm text-muted">
              {t("이 프로젝트의 Viewer라서 읽기만 할 수 있습니다. 변수 값은 가려집니다.")}
            </p>
          )}
          <PermFieldset readOnly={!caps.canAdmin} note={t("프로젝트 정보는 프로젝트 admin만 바꿀 수 있습니다.")}>
            <General key={project.id} ws={ws} />
          </PermFieldset>
          <Card title={t("프로젝트 ID")}>
            <CopyField value={project.id} label={t("프로젝트 ID")} />
          </Card>
          <ProjectWorkspaceGithub key={project.id + "-github"} ws={ws} />
        </>
      );
    case "members":
      return (
        <>
          <ProjectMembers key={project.id} pid={project.id} />
          <div role="group" aria-label={t("그룹")} data-settings-target={t("그룹")}>
            <ProjectAccessGroups key={project.id} pid={project.id} />
          </div>
        </>
      );
    case "iac":
      return <IACSettings key={project.id + "-" + ws.env?.id} ws={ws} canEdit={caps.canEdit} canAdmin={caps.canAdmin} />;
    case "environments":
      return <Environments key={project.id} ws={ws} />;
    case "flags":
      return <FeatureFlags key={project.id} pid={project.id} environments={ws.envs} currentEnvironmentID={ws.env?.id ?? ""} canAdmin={caps.canAdmin} />;
    case "shared":
      return <Shared key={project.id} ws={ws} canEdit={caps.canEdit} />;
    case "registries":
      return <RegistriesView key={project.id} pid={project.id} />;
    case "integrations":
      return (
        <>
          <GitHubWebhook />
          <GitConnections key={project.id} pid={project.id} canAdmin={caps.canAdmin} />
        </>
      );
    case "mcp":
      return <MCPSettings project={project.name} env={ws.env?.name} />;
    case "notifications":
      return (
        <>
          <p className="mb-5 max-w-3xl text-sm text-muted">{t("프로젝트 이벤트를 webhook, Slack, Discord, Telegram, 이메일로 보냅니다.")}</p>
          <PermFieldset readOnly={!caps.canAdmin} note={t("알림 채널은 프로젝트 admin만 바꿀 수 있습니다.")} className="max-w-3xl">
            <NotificationChannels key={project.id} pid={project.id} canEdit={caps.canAdmin} title={t("{name} 프로젝트", { name: project.name })} />
          </PermFieldset>
          {project.notify_webhook_url && (
            <div className="mt-8 max-w-3xl border-t border-border pt-8">
              <PermFieldset readOnly={!caps.canAdmin} note={t("알림 웹훅은 프로젝트 admin만 바꿀 수 있습니다.")}>
                <LegacyNotifyWebhook key={project.id} ws={ws} />
              </PermFieldset>
            </div>
          )}
        </>
      );
    case "usage":
      return (
        <>
          {!caps.canAdmin && (
            <PermFieldset readOnly note={t("사용량 알림 기준과 한도는 프로젝트 admin만 바꿀 수 있습니다.")} className="max-w-3xl">
              {null}
            </PermFieldset>
          )}
          <UsageAlertSettings key={project.id} project={project} canEdit={caps.canAdmin} />
          <div className="mt-8 max-w-3xl border-t border-border pt-8">
            <UsageLimitSettings key={project.id} project={project} canEdit={caps.canAdmin} />
          </div>
        </>
      );
    case "danger":
      return <Danger key={project.id} ws={ws} />;
  }
}

function SettingsInner() {
  const ws = useWorkspace();
  const params = useSearchParams();
  const router = useRouter();
  const caps = useCaps(ws.pid, ws.wsid);
  const raw = params.get("section");
  const adminSection = raw && Object.hasOwn(ADMIN_SECTIONS, raw) ? ADMIN_SECTIONS[raw] : null;
  const workspace = ws.curWorkspace;
  const emptyWorkspace = !params.has("project") && !!workspace && !ws.isPending && !ws.error && ws.projects.data?.length === 0;
  const allowed = (id: SectionId) => {
    if (id === "access-groups") return caps.workspaceAdmin;
    if (id === "danger" || id === "registries") return caps.canAdmin;
    return true;
  };
  const section = GROUPS.flatMap((group) => group.ids).find((id) => id === raw && allowed(id))
    ?? (emptyWorkspace && raw === null ? "workspace-members" : "general");
  const groups = GROUPS.map((group) => ({
    label: group.label,
    items: group.ids
      .filter((id) => allowed(id) && (!emptyWorkspace || isWorkspaceSection(id) || id === section))
      .map((id) => ({ id, label: LABEL[id], icon: ICON[id], danger: id === "danger" })),
  })).filter((group) => group.items.length > 0);
  const workspaceScope = isWorkspaceSection(section);
  const scopeTitle = workspaceScope ? t("작업 공간 설정") : t("프로젝트 설정");
  const scopeName = workspaceScope ? workspace?.name : ws.detail?.name ?? ws.projects.data?.find((p) => p.id === ws.pid)?.name;
  const index = [...SEARCH];
  if (workspace) {
    index.push({
      section: "workspace-members", title: t("작업 공간 · {name}", { name: workspace.name }),
      keywords: [t("멤버"), t("초대"), t("역할"), "workspace members invite role rename"].join(" "),
    });
    if (workspace.role === "owner" && !workspace.personal && !workspace.default) {
      index.push({ section: "workspace-members", title: t("작업 공간 삭제"), keywords: "delete workspace" });
    }
  }

  useEffect(() => {
    if (adminSection) router.replace(withCtx("/admin/", { project: params.get("project"), env: params.get("env"), ws: params.get("ws") }, { section: adminSection }));
  }, [adminSection, params, router]);

  useEffect(() => {
    document.title = [LABEL[section], scopeName, scopeTitle, "aven"].filter(Boolean).join(" · ");
    return () => { document.title = "Aven"; };
  }, [section, scopeName, scopeTitle]);

  if (adminSection) return <Spinner />;
  return (
    <div className={cx("flex min-h-full min-w-0 flex-col bg-background dark:bg-secondaryBg", ws.env && !ws.isDefaultEnv && "[--settings-nav-top:1.375rem]")}>
      <UnsavedChangesProvider render={(guard) => (
        <SettingsNav
          label={t("설정 메뉴")} groups={groups} index={index} value={section}
          onChange={(id) => {
            if (id === section) return;
            const ctx = { ws: ws.wsid ?? params.get("ws"), project: ws.pid ?? params.get("project"), env: params.get("env") };
            guard(() => window.history.replaceState(null, "", withCtx(window.location.pathname, ctx, { section: id === "general" ? null : id })));
          }}
        >
          <header className="mb-6 max-w-3xl border-b border-border pb-5">
            <p className="mb-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted">
              {workspaceScope ? <Building2 className="size-4 shrink-0" aria-hidden /> : <Folder className="size-4 shrink-0" aria-hidden />}
              {scopeTitle}
              {scopeName && <><span aria-hidden className="text-dim">/</span><span className="min-w-0 break-all font-medium text-foreground">{scopeName}</span></>}
            </p>
            <h1 className="text-h3 font-semibold text-foreground">{LABEL[section]}</h1>
          </header>
          <SettingsContent ws={ws} section={section} caps={caps} />
        </SettingsNav>
      )} />
    </div>
  );
}

export default function ProjectSettingsPage() {
  return (
    <Suspense fallback={<div className="dot-grid min-h-full" />}>
      <SettingsInner />
    </Suspense>
  );
}
