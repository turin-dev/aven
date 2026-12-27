"use client";

import { useLogout } from "@/lib/useLogout";
import { IntentLink } from "@/components/IntentLink";
import { usePathname, useRouter } from "next/navigation";
import { Suspense, createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  Check,
  ChevronDown,
  Copy,
  GitPullRequest,
  LayoutTemplate,
  LogOut,
  MoreHorizontal,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plus,
  RefreshCcw,
  RotateCw,
  Search,
  Settings,
  ShieldCheck,
  ChevronRight,
  Share2,
  Trash2,
  UserRound,
} from "lucide-react";
import { api, type Environment } from "@/lib/api";
import { qk, useCanvas, useCaps, useMe, useSystem } from "@/lib/queries";
import dynamic from "next/dynamic";
import { SHELL_NAV, withCtx, useCtxHref, type ShellNavItem } from "@/lib/nav";
import { Toaster } from "./Toaster";
import { MfaSetupGate } from "./MfaSetupGate";
import { UnsavedChangesProvider } from "./SettingsGuard";
import { useLeaveGuard } from "@/lib/leaveGuard";
import { InstanceNotice } from "./InstanceNotice";
import { FirstRunOnboarding } from "./SetupChecklist";
import { setActivityOpen, useActivityOpen } from "@/lib/uiState";
import { envColor, useWorkspace, type Workspace } from "@/lib/workspace";
import { useProjectEvents } from "@/lib/useProjectEvents";
import { NO_PERM } from "./Perm";
import { AgentButton } from "./AgentPanel";
import { BootSplash } from "./Providers";
import { InboxMenu } from "./InboxMenu";
import { CommandPalette, openCommandPalette } from "./CommandPalette";
import { Button, BottomSheet, Dialog, ErrorBox, Field, Input, AvenMark, Menu, MenuItem, Select, Spinner, Textarea, Tooltip, cx, errorMessage } from "./ui";
import { useKeyboardShortcuts } from "./KeyboardShortcuts";
import { t, tr } from "@/lib/i18n";

const ActivityPanel = dynamic(() => import("./canvas/ActivityPanel").then(m => m.ActivityPanel));
const PublishTemplateDialog = dynamic(() => import("./TemplateParts").then(m => m.PublishTemplateDialog));
export const SyncEnvironmentDialog = dynamic(() => import("./SyncEnvironmentDialog").then(m => m.SyncEnvironmentDialog));

function useHealth() {
  const { data, error, isPending } = useSystem();
  if (isPending) return { ok: true, pending: true, label: t("시스템 상태 확인 중") };
  if (error) return { ok: false, pending: false, label: t("시스템 상태를 불러오지 못했습니다: {error}", { error: errorMessage(error) }) };
  const bad: string[] = [];
  if (data?.docker !== "ok" && data?.docker !== "off") bad.push("Docker");
  if (data?.proxy !== "ok" && data?.proxy !== "off") bad.push(t("프록시"));
  return bad.length
    ? { ok: false, pending: false, label: t("{list} 응답 없음. 서버에서 해당 서비스 상태를 확인하세요.", { list: bad.join(", ") }) }
    : { ok: true, pending: false, label: data?.docker === "off" ? t("이 서버는 로컬 Docker 없이 동작하며 워크로드는 연결된 노드에서 실행됩니다") : t("Docker와 프록시가 정상입니다") };
}

const crumbBtn =
  "flex items-center border border-gray-200 h-md py-2 px-3 space-x-2 hover:border-gray-400 focus:outline-none focus-visible:border-pink-400 group min-w-0 max-w-full border-none text-center !px-2 !py-0 !h-[30px] rounded-md hover:bg-gray-100 data-[state=open]:bg-gray-100 !space-x-1.5 cursor-pointer font-medium text-sm";
const crumbChevron = <span className="icon-container icon-sm text-lg !ml-0 text-gray-300"><ChevronDown /></span>;

const NAME_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;


/* ── dialogs ─────────────────────────────────────────────────────────── */
export function NewProjectDialog({ open, onClose, onCreated, workspaceId, workspaceName }: { open: boolean; onClose: () => void; onCreated: (id: string) => void; workspaceId?: string | null; workspaceName?: string | undefined }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [desc, setDesc] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const submit = async () => {
    if (!name.trim()) return setError(t("프로젝트 이름을 입력하세요."));
    setBusy(true);
    setError(null);
    try {
      const p = await api.createProject({ name: name.trim(), ...(desc.trim() && { description: desc.trim() }), ...(workspaceId != null && { workspace_id: workspaceId }) });
      await qc.invalidateQueries({ queryKey: qk.projects });
      setName("");
      setDesc("");
      onCreated(p.id);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={() => !busy && onClose()}
      title={t("새 프로젝트")}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="primary" type="submit" form="new-project" loading={busy}>
            {t("프로젝트 만들기")}
          </Button>
        </>
      }
    >
      <form
        id="new-project"
        className="space-y-4 pt-1"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <p>
          {t("프로젝트는 서비스와 환경을 묶는 단위입니다. production 환경이 함께 만들어집니다.")}
          {workspaceName && <> {tr("{workspace} 작업 공간에 만듭니다.", { workspace: <b className="text-foreground">{workspaceName}</b> })}</>}
        </p>
        <Field label={t("이름")}>
          <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="my-project" />
        </Field>
        <Field label={t("설명")}>
          <Textarea rows={2} value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={t("선택 사항")} />
        </Field>
        {error ? <ErrorBox error={error} /> : null}
      </form>
    </Dialog>
  );
}
/** v1.6: create a new (team) workspace. Any user can create one and becomes its owner. */
export function NewWorkspaceDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated?: (id: string) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const submit = async () => {
    if (!name.trim()) return setError(t("작업 공간 이름을 입력하세요."));
    setBusy(true);
    setError(null);
    try {
      const w = await api.createWorkspace(name.trim());
      await qc.invalidateQueries({ queryKey: qk.workspaces });
      await qc.invalidateQueries({ queryKey: qk.me });
      setName("");
      onClose();
      onCreated?.(w.id);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={() => !busy && onClose()}
      title={t("새 작업 공간")}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="primary" type="submit" form="new-workspace" loading={busy}>
            {t("만들기")}
          </Button>
        </>
      }
    >
      <form
        id="new-workspace"
        className="space-y-4 pt-1"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <p>{t("작업 공간은 프로젝트와 멤버를 묶는 단위입니다. 당신이 Owner가 되고, 멤버를 초대할 수 있습니다.")}</p>
        <Field label={t("이름")}>
          <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder={t("우리 팀")} />
        </Field>
        {error ? <ErrorBox error={error} /> : null}
      </form>
    </Dialog>
  );
}
export function NewEnvironmentDialog({
  ws,
  open,
  onClose,
  onCreated,
}: {
  ws: Workspace;
  open: boolean;
  onClose: () => void;
  onCreated?: (env: Environment) => void;
}) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [copyFrom, setCopyFrom] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const source = copyFrom || ws.env?.id || "";
  const [mode, setMode] = useState<"copy" | "empty">("copy");
  const submit = async () => {
    const n = name.trim();
    if (!NAME_RE.test(n)) return setError(t("이름에는 영문 소문자, 숫자, 하이픈(-)만 쓸 수 있습니다."));
    if (!ws.pid) return;
    setBusy(true);
    setError(null);
    try {
      const env = await api.createEnvironment(ws.pid, { name: n, ...(mode === "copy" && { copy_from: source }) });
      await qc.invalidateQueries({ queryKey: qk.project(ws.pid) });
      setName("");
      onClose();
      onCreated?.(env);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={() => !busy && onClose()}
      title={t("새 환경")}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="primary" type="submit" form="new-env" loading={busy}>
            {t("환경 만들기")}
          </Button>
        </>
      }
    >
      <form
        id="new-env"
        className="space-y-4 pt-1"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <p>{t("환경마다 설정, 변수, 도메인, 볼륨이 따로 있습니다. 기존 환경을 복제하면 설정과 변수를 가져옵니다.")}</p>
        <Field label={t("이름")}>
          <Input mono autoFocus value={name} onChange={(e) => setName(e.target.value.toLowerCase())} placeholder="staging" />
        </Field>
        <div className="grid grid-cols-2 gap-2">
          {(["copy", "empty"] as const).map((m) => (
            <button
              key={m}
              type="button"
              onClick={() => setMode(m)}
              aria-pressed={mode === m}
              className={cx(
                "cursor-pointer rounded-md border px-3 py-2.5 text-left transition-colors",
                mode === m ? "border-pink-500 bg-pink-100/40" : "border-gray-200 hover:border-gray-300",
              )}
            >
              <div className="text-sm font-medium text-foreground">{m === "copy" ? t("환경 복제") : t("빈 환경")}</div>
              <div className="mt-0.5 text-xs text-gray-500">
                {m === "copy" ? t("설정과 변수를 복사합니다") : t("서비스만 있고 설정은 기본값")}
              </div>
            </button>
          ))}
        </div>
        {mode === "copy" && (
          <Field label={t("복제할 환경")} hint={t("볼륨 데이터는 복사하지 않습니다.")}>
            <Select value={source} onChange={(e) => setCopyFrom(e.target.value)}>
              {ws.envs.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {error ? <ErrorBox error={error} /> : null}
      </form>
    </Dialog>
  );
}
export function RenameEnvironmentDialog({
  env,
  onClose,
  onRenamed,
}: {
  env: Environment | null;
  onClose: () => void;
  onRenamed?: (env: Environment) => void;
}) {
  const qc = useQueryClient();
  const [name, setName] = useState(env?.name ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [prev, setPrev] = useState(env);
  if (env !== prev) {
    setPrev(env);
    setName(env?.name ?? "");
    setError(null);
  }
  const submit = async () => {
    if (!env) return;
    const n = name.trim();
    if (!NAME_RE.test(n)) return setError(t("이름에는 영문 소문자, 숫자, 하이픈(-)만 쓸 수 있습니다."));
    setBusy(true);
    try {
      const next = await api.renameEnvironment(env.id, n);
      await qc.invalidateQueries({ queryKey: qk.project(env.project_id) });
      onClose();
      onRenamed?.(next);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={!!env}
      onClose={() => !busy && onClose()}
      title={t("환경 이름 바꾸기")}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="primary" type="submit" form="rename-env" loading={busy}>
            {t("이름 바꾸기")}
          </Button>
        </>
      }
    >
      <form
        id="rename-env"
        className="space-y-4 pt-1"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <p>{tr("비공개 도메인({domain})도 함께 바뀝니다.", { domain: <span className="font-mono">{t("서비스")}.{name || t("환경")}.aven.internal</span> })}</p>
        <Input mono autoFocus value={name} onChange={(e) => setName(e.target.value.toLowerCase())} aria-label={t("새 환경 이름")} />
        {error ? <ErrorBox error={error} /> : null}
      </form>
    </Dialog>
  );
}
export function DeleteEnvironmentDialog({
  env,
  onClose,
  onDeleted,
}: {
  env: Environment | null;
  onClose: () => void;
  onDeleted?: () => void;
}) {
  const qc = useQueryClient();
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const run = async () => {
    if (!env) return;
    setBusy(true);
    try {
      await api.deleteEnvironment(env.id);
      await qc.invalidateQueries({ queryKey: qk.project(env.project_id) });
      setTyped("");
      onClose();
      onDeleted?.();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={!!env}
      onClose={() => !busy && (setTyped(""), setError(null), onClose())}
      title={t("{name} 환경 삭제", { name: env?.name ?? "" })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="danger" onClick={run} loading={busy} disabled={typed !== env?.name}>
            {t("환경 삭제")}
          </Button>
        </>
      }
    >
      <div className="space-y-3 pt-1">
        <p>{t("이 환경의 컨테이너, 도메인, 변수, 볼륨이 모두 삭제됩니다. 되돌릴 수 없습니다.")}</p>
        <Field label={t("확인을 위해 {name}을(를) 입력하세요", { name: env?.name ?? "" })}>
          <Input mono value={typed} onChange={(e) => setTyped(e.target.value)} autoFocus />
        </Field>
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Dialog>
  );
}
/* ── menus ───────────────────────────────────────────────────────────── */
function WorkspaceBadge({ ws }: { ws: { default: boolean; personal: boolean } }) {
  const [label, cls] = ws.default
    ? [t("기본"), "bg-blue-100 text-blue-700"]
    : ws.personal
      ? [t("개인"), "bg-gray-100 text-gray-600"]
      : [t("팀"), "bg-green-100 text-success"];
  return <span className={cx("shrink-0 rounded px-1.5 py-0.5 text-xs font-medium", cls)}>{label}</span>;
}

/**
 * v1.6 작업 공간 전환: Railway의 프로젝트 캔버스 상단 바에는 작업 공간 경로가 없으므로, 프로젝트 드롭다운 아래쪽 섹션으로 둔다.
 * 각 항목에 기본/개인/팀 배지를 함께 보여 준다.
 */
function WorkspaceSection({ ws, close, onCreate }: { ws: Workspace; close: () => void; onCreate: () => void }) {
  const list = ws.wsList;
  if (!list.length) return null;
  return (
    <>
      <div className="my-2 h-px w-full bg-gray-100" />
      <div className="px-3 py-1 text-xs font-medium text-gray-600">{t("작업 공간")}</div>
      <div className="max-h-[200px] overflow-y-auto">
        {list.map((w) => (
          <MenuItem
            key={w.id}
            icon={w.id === ws.wsid ? <Check className="size-3.5 text-pink-600" /> : <span className="inline-block size-3.5" />}
            onSelect={() => {
              close();
              if (w.id !== ws.wsid) ws.switchWorkspace(w.id);
            }}
          >
            <span className="min-w-0 flex-1 truncate">{w.name}</span>
            <WorkspaceBadge ws={w} />
          </MenuItem>
        ))}
      </div>
      <MenuItem
        icon={<Plus className="size-3.5" />}
        onSelect={() => {
          close();
          onCreate();
        }}
      >
        {t("새 작업 공간")}
      </MenuItem>
    </>
  );
}

/** Projects of the current workspace; a filter field appears once the list gets long. */
function ProjectList({ ws, close }: { ws: Workspace; close: () => void }) {
  const [q, setQ] = useState("");
  const all = ws.projects.data ?? [];
  const needle = q.trim().toLowerCase();
  const list = needle ? all.filter((p) => p.name.toLowerCase().includes(needle)) : all;
  const searchable = all.length > 6;
  return (
    <>
      <div className="px-3 py-1 text-xs font-medium text-gray-600">{t("프로젝트|plural")}</div>
      {searchable && (
        <div className="px-1.5 pb-1">
          <input
            autoFocus
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && list[0]) {
                e.preventDefault();
                close();
                if (list[0].id !== ws.pid) ws.switchProject(list[0].id);
              }
            }}
            placeholder={t("프로젝트 검색...")}
            aria-label={t("프로젝트 검색")}
            className="h-8 w-full rounded-md border border-gray-200 bg-transparent px-2.5 text-sm text-foreground outline-none placeholder:text-gray-400 focus:border-pink-400"
          />
        </div>
      )}
      <div className="max-h-[300px] overflow-y-auto">
        {list.map((p) => (
          <MenuItem
            key={p.id}
            icon={p.id === ws.pid ? <Check className="size-3.5 text-pink-600" /> : <span className="inline-block size-3.5" />}
            onSelect={() => {
              close();
              if (p.id !== ws.pid) ws.switchProject(p.id);
            }}
          >
            <span className="min-w-0 flex-1 truncate">{p.name}</span>
          </MenuItem>
        ))}
        {needle && list.length === 0 && <div className="px-3 py-3 text-center text-xs text-gray-500">{t("“{query}”와 일치하는 프로젝트가 없습니다", { query: q.trim() })}</div>}
        {!needle && all.length === 0 && !ws.projects.isPending && <div className="px-3 py-3 text-xs text-gray-500">{t("프로젝트가 아직 없습니다")}</div>}
      </div>
    </>
  );
}

function ProjectMenu({ ws }: { ws: Workspace }) {
  const { guard } = useLeaveGuard();
  const router = useRouter();
  const health = useHealth();
  const href = useCtxHref();
  const [creating, setCreating] = useState(false);
  const [creatingWs, setCreatingWs] = useState(false);
  const caps = useCaps(ws.pid);
  const user = useMe().data?.user;
  useKeyboardShortcuts([
    {
      keys: "mod+/",
      label: t("새 프로젝트 만들기"),
      group: t("대시보드"),
      enabled: caps.canCreateProjects,
      onTrigger: () => setCreating(true),
    },
  ]);
  const name = ws.detail?.name ?? (ws.isPending ? "…" : t("프로젝트 없음"));
  return (
    <>
      <Menu
        align="start"
        label={t("프로젝트")}
        trigger={(p) => (
          <button type="button" {...p} className={cx(crumbBtn, "select-project max-md:!h-[24px] max-md:!px-1.5 max-md:text-[15px] max-md:font-semibold")} title={t("프로젝트: {name}. 프로젝트 바꾸기", { name })}>
            <span className="hidden size-4 shrink-0 overflow-hidden rounded-full sm:inline-block" aria-hidden>
              <span className="flex h-full w-full items-center justify-center rounded-full bg-pink-500 text-[9px] font-semibold leading-none text-white">
                {(user ?? "?").slice(0, 1).toUpperCase()}
              </span>
            </span>
            <span className="project-name max-w-[46vw] truncate whitespace-nowrap text-left font-medium text-sm max-md:text-[15px] max-md:font-semibold sm:max-w-[240px]">{name}</span>
            <span className="sr-only">{t("프로젝트 바꾸기")}</span>
            {!health.ok && <span className="size-2 shrink-0 rounded-full bg-red-600" title={health.label} />}
            {crumbChevron}
          </button>
        )}
      >
        {(close) => (
          <div className="w-[279px]">
            <ProjectList ws={ws} close={close} />
            <div className="my-2 h-px w-full bg-gray-100" />
            <MenuItem
              icon={<LayoutTemplate />}
              onSelect={() => {
                close();
                guard(() => router.push(withCtx("/projects/", { ws: ws.wsid })));
              }}
            >
              {t("모든 프로젝트")}
            </MenuItem>
            {caps.canCreateProjects && (
              <MenuItem
                icon={<Plus className="size-3.5" />}
                onSelect={() => {
                  close();
                  setCreating(true);
                }}
              >
                {t("새 프로젝트")}
              </MenuItem>
            )}
            <MenuItem
              icon={<Settings className="size-3.5" />}
              onSelect={() => {
                close();
                guard(() => router.push(href("/settings/")));
              }}
            >
              {t("프로젝트 설정")}
            </MenuItem>
            <WorkspaceSection ws={ws} close={close} onCreate={() => setCreatingWs(true)} />
            <div className="my-2 h-px w-full bg-gray-100" />
            <div className="flex items-center gap-1.5 px-2.5 py-1.5 text-xs text-gray-600">
              <span className={cx("size-2 shrink-0 rounded-full", health.pending ? "bg-gray-400" : health.ok ? "bg-green-600" : "bg-red-600")} />
              <span className="min-w-0">{health.label}</span>
            </div>
          </div>
        )}
      </Menu>
      <NewProjectDialog
        open={creating}
        onClose={() => setCreating(false)}
        workspaceId={ws.wsid}
        workspaceName={ws.curWorkspace?.name}
        onCreated={(id) => {
          setCreating(false);
          ws.switchProject(id);
        }}
      />
      <NewWorkspaceDialog open={creatingWs} onClose={() => setCreatingWs(false)} onCreated={(id) => ws.switchWorkspace(id)} />
    </>
  );
}

export function isPreview(e: Environment): boolean {
  return e.kind === "preview";
}

/** Standard environments first (creation order), then PR previews by PR number. */
export function sortEnvs(envs: Environment[]): Environment[] {
  const std = envs.filter((e) => !isPreview(e));
  const prs = envs.filter(isPreview).sort((a, b) => (a.pr_number ?? 0) - (b.pr_number ?? 0));
  return [...std, ...prs];
}

/** "PR #12" badge for preview environments; links to the pull request when the URL is known. */
export function PRBadge({ env, link = false }: { env: Environment; link?: boolean }) {
  if (!isPreview(env)) return null;
  const label = env.pr_number != null ? `PR #${env.pr_number}` : "PR";
  const cls =
    "inline-flex shrink-0 items-center gap-1 rounded bg-pink-500/15 px-1.5 py-0.5 text-xs font-medium text-pink-600";
  const title = env.pr_branch ? `${label} · ${env.pr_branch}` : label;
  // link는 버튼 안이 아닌 곳에서만 켠다(대화형 요소 중첩 방지).
  if (link && env.pr_url) {
    return (
      <a
        href={env.pr_url}
        target="_blank"
        rel="noreferrer noopener"
        className={cx(cls, "hover:underline")}
        title={title}
        aria-label={t("{label} GitHub에서 열기", { label })}
      >
        <GitPullRequest className="size-3" aria-hidden />
        {label}
      </a>
    );
  }
  return (
    <span className={cls} title={title}>
      <GitPullRequest className="size-3" aria-hidden />
      {label}
    </span>
  );
}
function EnvMenu({ ws }: { ws: Workspace }) {
  const [creating, setCreating] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const caps = useCaps(ws.pid);
  const [renaming, setRenaming] = useState<Environment | null>(null);
  const [deleting, setDeleting] = useState<Environment | null>(null);
  const env = ws.env;
  const color = env && !ws.isDefaultEnv ? envColor(env.name) : null;
  return (
    <>
      <Menu
        align="start"
        label={t("환경")}
        trigger={(p) => (
          <button
            type="button"
            {...p}
            aria-label={t("환경: {name}. 환경 바꾸기", { name: env?.name ?? "" })}
            className={cx(crumbBtn, color && "!border", "max-md:!h-[20px] max-md:!px-1.5 max-md:!text-xs max-md:text-gray-500")}
            style={color ? { borderColor: `${color}66`, background: `${color}1f`, color } : undefined}
          >
            {color ? <span className="size-2 shrink-0 rounded-full" style={{ background: color }} /> : <span className="size-1.5 shrink-0 rounded-full bg-green-600 md:hidden" />}
            <span className="environment-name min-w-0 max-w-[44vw] truncate text-left font-medium text-sm max-md:text-xs sm:max-w-[160px]">{env?.name ?? "…"}</span>
            {crumbChevron}
          </button>
        )}
      >
        {(close) => (
          <div className="w-[224px] sm:w-[259px]">
            <div className="px-3 py-1 text-xs font-medium text-gray-600">{t("환경")}</div>
            {sortEnvs(ws.envs).flatMap((e, i, all) => {
              const def = e.id === ws.detail?.default_environment_id;
              const previous = all[i - 1];
              const firstPreview = isPreview(e) && (!previous || !isPreview(previous));
              const heading = firstPreview ? (
                <div key="pr-heading" className="px-3 py-1 text-xs font-medium text-gray-600">
                  {t("PR 미리보기")}
                </div>
              ) : null;
              return [
                heading,
                <MenuItem
                  key={e.id}
                  className={e.id === env?.id ? "!text-neutral" : undefined}
                  icon={e.id === env?.id ? <Check className="size-4 text-pink-600" /> : <span className="inline-block size-4" />}
                  onSelect={() => {
                    close();
                    if (e.id !== env?.id) ws.switchEnv(e.name);
                  }}
                >
                  <span className="min-w-0 flex-1 truncate">{e.name}</span>
                  {isPreview(e) && <PRBadge env={e} />}
                  {def && <span className="ml-2 shrink-0 text-xs text-gray-400">{t("기본")}</span>}
                </MenuItem>,
              ];
            })}
            <div className="my-2 h-px w-full bg-gray-100" />
            <MenuItem
              icon={<Plus className="size-3.5" />}
              disabled={!caps.canEdit}
              reason={NO_PERM}
              onSelect={() => {
                close();
                setCreating(true);
              }}
            >
              {t("새 환경")}
            </MenuItem>
            {env && (
              <MenuItem
                icon={<Pencil className="size-3.5" />}
                disabled={!caps.canEdit}
                reason={NO_PERM}
                onSelect={() => {
                  close();
                  setRenaming(env);
                }}
              >
                {t("{name} 이름 바꾸기", { name: env.name })}
              </MenuItem>
            )}
            {env && (
              <MenuItem
                danger
                icon={<Trash2 className="size-3.5" />}
                disabled={!caps.canAdmin || ws.envs.length <= 1}
                reason={NO_PERM}
                onSelect={() => {
                  close();
                  setDeleting(env);
                }}
              >
                {t("{name} 삭제", { name: env.name })}
              </MenuItem>
            )}
            {env && (
              <MenuItem
                icon={<Copy className="size-3.5" />}
                disabled={!caps.canEdit}
                reason={NO_PERM}
                onSelect={() => {
                  close();
                  setCreating(true);
                }}
              >
                {t("{name} 복제", { name: env.name })}
              </MenuItem>
            )}
            {env && ws.envs.length > 1 && (
              <MenuItem
                icon={<RefreshCcw className="size-3.5" />}
                disabled={!caps.canEdit}
                reason={NO_PERM}
                onSelect={() => {
                  close();
                  setSyncing(true);
                }}
              >
                {t("다른 환경에서 동기화…")}
              </MenuItem>
            )}
            {env && caps.canEdit && (
              <MenuItem
                icon={<Share2 className="size-3.5" />}
                onSelect={() => {
                  close();
                  setPublishing(true);
                }}
              >
                {t("템플릿으로 게시…")}
              </MenuItem>
            )}
          </div>
        )}
      </Menu>
      <NewEnvironmentDialog ws={ws} open={creating} onClose={() => setCreating(false)} onCreated={(e) => ws.switchEnv(e.name)} />
      {syncing && <SyncEnvironmentDialog target={env} envs={ws.envs} open={syncing} onClose={() => setSyncing(false)} />}
      {publishing && <PublishTemplateDialog pid={ws.pid} env={env} open={publishing} onClose={() => setPublishing(false)} />}
      <RenameEnvironmentDialog
        env={renaming}
        onClose={() => setRenaming(null)}
        onRenamed={(e) => {
          if (e.id === env?.id) ws.switchEnv(e.name);
        }}
      />
      <DeleteEnvironmentDialog
        env={deleting}
        onClose={() => setDeleting(null)}
        onDeleted={() => {
          if (deleting?.id === env?.id) {
            const fallback = ws.envs.find((e) => e.id !== deleting?.id);
            if (fallback) ws.switchEnv(fallback.name);
          }
        }}
      />
    </>
  );
}
const ROLE_LABEL: Record<string, string> = { owner: "Owner", admin: "Admin", member: "Member", viewer: "Viewer" };
function AccountMenu({ user }: { user: string }) {
  const { guard } = useLeaveGuard();
  const router = useRouter();
  const href = useCtxHref();
  const me = useMe().data;
  const logout = useLogout();
  const initial = (user ?? "?").slice(0, 1).toUpperCase();
  return (
    <Menu
      label={t("계정")}
      side="bottom"
      trigger={(p) => (
        <button
          type="button"
          {...p}
          aria-label={t("계정 메뉴")}
          className="account-dropdown !flex !h-10 !w-10 cursor-pointer items-center justify-center rounded-lg border border-gray-200 border-none p-0 hover:bg-transparent focus:outline-none focus-visible:ring-2 focus-visible:ring-pink-500 data-[state=open]:bg-gray-100 dark:data-[state=open]:bg-white/10"
        >
          <span className="relative flex items-center">
            <span
              title={user}
              className="inline-flex size-6 items-center justify-center overflow-hidden rounded-full bg-foreground text-xs font-semibold text-background"
            >
              {initial}
            </span>
          </span>
        </button>
      )}
    >
      {(close) => (
        <>
          <div className="px-2.5 pb-1.5 pt-1 text-xs text-gray-500">
            {tr("{user} 계정으로 로그인됨", { user: <span className="font-medium text-foreground">{user}</span> })}
            {me && (
              <div className="mt-0.5 truncate">
                {me.email} · {ROLE_LABEL[me.role] ?? me.role}
              </div>
            )}
          </div>
          <div className="my-2 h-px w-full bg-gray-100" />
          <MenuItem
            icon={<UserRound className="size-3.5" />}
            onSelect={() => {
              close();
              guard(() => router.push(href("/account/")));
            }}
          >
            {t("계정 설정")}
          </MenuItem>
          {me?.instance_admin && (
            <MenuItem icon={<ShieldCheck className="size-3.5" />} onSelect={() => { close(); guard(() => router.push("/admin/")); }}>
              {t("어드민")}
            </MenuItem>
          )}
          <MenuItem icon={<LogOut className="size-3.5" />} onSelect={() => { close(); logout(); }}>
            {t("로그아웃")}
          </MenuItem>
        </>
      )}
    </Menu>
  );
}
const barBtn =
  "relative flex min-h-[28px] cursor-pointer items-center gap-1 rounded-md border border-transparent p-1.5 text-neutral-secondary focus-visible:ring-2 focus-visible:ring-pink-500 hover:bg-gray-100 hover:text-gray-900";
/** Opens the command palette; shows the shortcut on wide screens. */
export function SearchButton() {
  const [mac, setMac] = useState(false);
  useEffect(() => setMac(/Mac|iPhone|iPad/.test(navigator.platform)), []);
  return (
    <button
      type="button"
      onClick={openCommandPalette}
      aria-keyshortcuts={mac ? "Meta+K" : "Control+K"}
      title={t("검색 및 명령")}
      className={cx(barBtn, "console-search lg:gap-2 lg:border-gray-200 lg:px-2 lg:py-1 lg:text-sm dark:lg:border-white/10")}
    >
      <span className="icon-container icon-sm text-lg text-current"><Search /></span>
      <span className="max-lg:sr-only">{t("검색 및 명령")}</span>
      <span className="hidden items-center gap-0.5 lg:flex" aria-hidden>
        <kbd className="rounded border border-gray-200 bg-gray-100 px-1 font-sans text-xs text-gray-500">{mac ? "⌘" : "Ctrl"}</kbd>
        <kbd className="rounded border border-gray-200 bg-gray-100 px-1 font-sans text-xs text-gray-500">K</kbd>
      </span>
    </button>
  );
}
function ActivityButton() {
  const { guard } = useLeaveGuard();
  const pathname = usePathname() || "/";
  const router = useRouter();
  const href = useCtxHref();
  const open = useActivityOpen();
  return (
    <button
      type="button"
      aria-label={t("활동")}
      aria-pressed={open}
      title={t("활동")}
      onClick={() => {
        if (pathname !== "/") {
          guard(() => {
            setActivityOpen(true);
            router.push(href("/"));
          });
        } else setActivityOpen((o) => !o);
      }}
      className={cx(barBtn, open && "bg-gray-100 text-gray-800")}
    >
      <span className="icon-container icon-sm text-lg text-current"><Activity /></span>
    </button>
  );
}
const EXTRA_PAGES: { prefix: string; label: string }[] = [
  { prefix: "/account", label: t("계정 설정") },
  { prefix: "/apps", label: t("앱") },
];
/** Last breadcrumb segment: the page you are on, when it is not the canvas. */
function PageCrumb() {
  const pathname = usePathname() || "/";
  if (pathname === "/") return null;
  const label = SHELL_NAV.find((n) => n.href !== "/" && n.match(pathname))?.label ?? EXTRA_PAGES.find((p) => pathname.startsWith(p.prefix))?.label;
  if (!label) return null;
  return (
    <div className="hidden min-w-0 items-center md:flex">
      <div className="mr-1 h-5 w-px shrink-0 rotate-[15deg] border-l border-neutral-secondary" />
      <span aria-current="page" className="truncate px-2 text-sm font-medium text-foreground">{label}</span>
    </div>
  );
}
function TopBar({ user, ws, admin }: { user: string; ws: Workspace; admin: boolean }) {
  return (
    <div className="console-top pt-safe relative z-10 px-3 md:px-5">
      <header className="flex h-[56px] items-center justify-between py-2 md:py-3">
        <div className="flex min-w-0 flex-1 items-center">
          <IntentLink href={withCtx("/projects/", { ws: ws.wsid })} aria-label={t("Aven 모든 프로젝트")} title={t("모든 프로젝트")} className="mr-2 flex shrink-0 items-center md:mr-3">
            <span className="console-brand"><AvenMark /><span className="hidden md:inline">Aven</span></span>
          </IntentLink>
          {admin ? (
            <div className="flex items-center gap-2 text-sm font-medium"><ShieldCheck className="size-4" />{t("서버 관리")}</div>
          ) : <nav aria-label={t("경로")} className="flex min-w-0 flex-nowrap items-center gap-1 max-md:flex-col max-md:items-start max-md:gap-0">
            <div className="ml-2 mr-2 hidden h-5 w-px shrink-0 border-l border-neutral-secondary md:block" />
            <div className="min-w-0">
              <ProjectMenu ws={ws} />
            </div>
            {(ws.pid || ws.isPending) && (
              <div className="flex min-w-0 items-center rounded-none bg-transparent">
                <div className="mr-1 hidden h-5 w-px shrink-0 rotate-[15deg] border-l border-neutral-secondary md:block" />
                <EnvMenu ws={ws} />
              </div>
            )}
            <PageCrumb />
          </nav>}
        </div>
        <nav className="ml-auto flex shrink-0 items-center gap-x-3">
          <div className="flex items-center">
            <div className="flex items-center gap-1 md:gap-2">
              <SearchButton />
              {!admin && <div className="hidden md:block">
                <ActivityButton />
              </div>}
              <InboxMenu />
              <div className="mx-1 hidden h-5 w-0.5 rounded-full bg-black/[0.05] lg:block dark:bg-white/10" />
              {!admin && <AgentButton ws={ws} />}
              <div className="hidden md:block"><AccountMenu user={user} /></div>
            </div>
          </div>
        </nav>
      </header>
    </div>
  );
}
function Rail() {
  const pathname = usePathname() || "/";
  const href = useCtxHref();
  const me = useMe().data;
  const [collapsed, setCollapsed] = useState(false);
  const expanded = !collapsed;
  const nav = SHELL_NAV.filter((n) => n.href !== "/admin/" || me?.instance_admin);
  const collapseLabel = expanded ? t("사이드바 접기") : t("사이드바 펼치기");
  // Settings and admin sit at the bottom of the rail, above the account menu.
  const renderLink = (n: ShellNavItem) => {
    const active = n.match(pathname);
    const Icon = n.icon;
    return (
      <Tooltip key={n.href} side="right" delay={150} content={expanded ? null : n.label} className="flex">
        <IntentLink
          href={n.href === "/admin/" ? n.href : href(n.href)}
          aria-label={n.label}
          aria-current={active ? "page" : undefined}
          className={cx(
            "flex h-9 items-center rounded-md transition-colors hover:bg-gray-100 hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-pink-600",
            expanded ? "w-full gap-3 px-3 text-sm" : "w-10 justify-center",
            active ? "bg-gray-100 font-medium text-foreground dark:bg-white/10" : "text-gray-600",
          )}
        >
          <Icon aria-hidden="true" className={cx("size-4 shrink-0", active && "text-pink-600")} />
          {expanded && <span className="truncate">{n.label}</span>}
        </IntentLink>
      </Tooltip>
    );
  };
  return (
    <nav
      aria-label={t("주 메뉴")}
      className={cx("console-sidebar hidden min-h-0 flex-shrink-0 flex-col px-2 pb-3 pt-3 md:flex", expanded ? "w-40 lg:w-[212px]" : "w-14")}
    >
      <div className="rail-groups scrollbar-hide flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto">
        {nav.filter((n) => !n.bottom).map(renderLink)}
      </div>
      <div className="mt-2 flex shrink-0 flex-col gap-1 border-t border-gray-200 pt-2">
        {nav.filter((n) => n.bottom).map(renderLink)}
      </div>
      <button
        type="button" aria-label={collapseLabel} title={collapseLabel} aria-expanded={expanded}
        className={cx("mt-2 flex h-10 shrink-0 cursor-pointer items-center rounded-lg text-sm text-gray-600 hover:bg-gray-100 hover:text-foreground focus-visible:outline-2 focus-visible:outline-pink-600", expanded ? "gap-3 px-3" : "w-10 justify-center")}
        onClick={() => setCollapsed(!collapsed)}
      >
        {expanded ? <PanelLeftClose className="size-4" /> : <PanelLeftOpen className="size-4" />}
        {expanded && collapseLabel}
      </button>
    </nav>
  );
}
/** Non-production environments get a colored frame and a tab hanging from the frame's top edge. */
function EnvTab({ ws }: { ws: Workspace }) {
  if (!ws.env || ws.isDefaultEnv) return null;
  return (
    <div
      className="pointer-events-none absolute left-1/2 top-0 z-[41] -translate-x-1/2 rounded-b-[6px] px-[10px] pb-[2px] text-xs font-semibold tracking-[0.02em]"
      style={{ background: envColor(ws.env.name), color: "#11130f" }}
    >
      {t("{name} 환경", { name: ws.env.name })}
    </div>
  );
}
/** Pages render their side panel (service panel) into the shell's nested-canvas grid through this. */
const PanelCtx = createContext<{ slot: HTMLElement | null; setOpen: (o: boolean) => void }>({ slot: null, setOpen: () => {} });
export function PanelPortal({ children }: { children: ReactNode }) {
  const { slot, setOpen } = useContext(PanelCtx);
  useEffect(() => {
    setOpen(true);
    return () => setOpen(false);
  }, [setOpen]);
  return slot ? createPortal(children, slot) : null;
}

/**
 * Floating side panel, modeled on Railway's dashboard (§4.1 B): `rounded-xl border border-neutral bg-background` beside the canvas with an
 * 8px right gutter, width 0→W + opacity over a 0.2s easeOut tween. Stays mounted through the exit transition.
 */
function FloatingSidePanel({ open, width = 320, label, children }: { open: boolean; width?: number; label: string; children: ReactNode }) {
  const [render, setRender] = useState(open);
  if (open && !render) setRender(true);
  useEffect(() => {
    if (open || !render) return;
    const timer = setTimeout(() => setRender(false), 200);
    return () => clearTimeout(timer);
  }, [open, render]);
  if (!render) return null;
  return (
    <div
      role="complementary"
      aria-label={label}
      aria-hidden={!open}
      inert={!open}
      className="hidden h-full min-w-0 shrink-0 overflow-hidden pb-2 transition-[width,opacity] duration-200 ease-out starting:!w-0 starting:opacity-0 motion-reduce:transition-none md:flex"
      style={{ width: open ? width + 8 : 0, opacity: open ? 1 : 0 }}
    >
      <div
        className="pointer-events-auto h-full min-w-0 shrink-0 overflow-hidden rounded-xl border border-neutral bg-background"
        style={{ width }}
      >
        {children}
      </div>
      <div className="w-2 shrink-0" />
    </div>
  );
}

/** Activity feed column of the project canvas, toggled by the top bar's ActivityButton. */
function ActivityColumn({ ws, open }: { ws: Workspace; open: boolean }) {
  const router = useRouter();
  const href = useCtxHref();
  // The canvas page owns the fetch; this only reads its cache for service names.
  const canvas = useCanvas(ws.env?.id, false);
  return (
    <FloatingSidePanel open={open} label={t("활동")}>
      {ws.pid && ws.env && (
        <ActivityPanel
          pid={ws.pid}
          envId={ws.env.id}
          services={canvas.data?.services ?? []}
          onClose={() => setActivityOpen(false)}
          onOpen={(ev) => ev.service_id && router.push(href("/", { svc: ev.service_id }), { scroll: false })}
        />
      )}
    </FloatingSidePanel>
  );
}

/* ── mobile navigation ──────────────────────────────────────────────── */
/** Tabs that stay on the phone tab bar; everything else lives in the "더보기" sheet. */
const MOBILE_PRIMARY = ["/", "/observability/", "/logs/", "/nodes/"];

function MobileTab({ label, icon, active, href, onClick, badge }: { label: string; icon: ReactNode; active: boolean; href?: string; onClick?: () => void; badge?: boolean }) {
  const inner = (
    <>
      <span
        className={cx(
          "relative flex h-8 w-14 items-center justify-center rounded-full transition-[background-color,transform] duration-200 ease-out group-active:scale-90 [&_svg]:size-[20px]",
          active ? "text-pink-600 dark:text-pink-700" : "text-gray-500",
        )}
        aria-hidden
      >
        {icon}
        {badge && <span className="absolute right-3 top-1 size-1.5 rounded-full bg-pink-500" />}
      </span>
      <span className={cx("text-[10.5px] leading-none tracking-tight", active ? "font-semibold text-foreground" : "font-medium text-gray-500")}>{label}</span>
    </>
  );
  const cls = "group flex h-full min-w-0 flex-1 flex-col items-center justify-center gap-1 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-pink-500 rounded-2xl";
  return href ? (
    <IntentLink href={href} aria-label={label} aria-current={active ? "page" : undefined} className={cls}>
      {inner}
    </IntentLink>
  ) : (
    <button type="button" aria-label={label} aria-expanded={active} onClick={onClick} className={cls}>
      {inner}
    </button>
  );
}

/** Floating tab bar for phones (the left rail on desktop). */
function MobileTabBar({ user, ws, admin }: { user?: string; ws: Workspace; admin: boolean }) {
  const pathname = usePathname() || "/";
  const href = useCtxHref();
  const me = useMe().data;
  const [more, setMore] = useState(false);
  const [activity, setActivity] = useState(false);
  // Leaving the page (a tab, a link in the sheet) closes the sheet.
  const [prevPath, setPrevPath] = useState(pathname);
  if (prevPath !== pathname) {
    setPrevPath(pathname);
    setMore(false);
  }
  const nav = SHELL_NAV.filter((n) => n.href !== "/admin/" || me?.instance_admin);
  const primary = MOBILE_PRIMARY.map((h) => nav.find((n) => n.href === h)).filter((n): n is ShellNavItem => !!n);
  const overflow = nav.filter((n) => !MOBILE_PRIMARY.includes(n.href));
  const overflowActive = overflow.some((n) => n.match(pathname)) || pathname.startsWith("/account");
  const link = (n: ShellNavItem) => (n.href === "/admin/" ? n.href : href(n.href));
  return (
    <>
      <div className="relative z-20 shrink-0 border-t border-gray-200 bg-background pb-safe md:hidden">
        <nav
          aria-label={t("주 메뉴")}
          className="project-tabbar flex h-[58px] items-stretch px-1"
        >
          {primary.map((n) => {
            const Icon = n.icon;
            return <MobileTab key={n.href} label={n.label} icon={<Icon />} href={link(n)} active={!more && n.match(pathname)} />;
          })}
          <MobileTab label={t("더보기")} icon={<MoreHorizontal />} active={more || overflowActive} badge={overflowActive && !more} onClick={() => setMore((o) => !o)} />
        </nav>
      </div>
      <BottomSheet open={more} onClose={() => setMore(false)} label={t("더보기")}>
        <MoreSheetBody
          user={user}
          items={overflow}
          link={link}
          pathname={pathname}
          canActivity={!admin && !!ws.pid && !!ws.env}
          onActivity={() => {
            setMore(false);
            setActivity(true);
          }}
          close={() => setMore(false)}
        />
      </BottomSheet>
      {!admin && <MobileActivitySheet ws={ws} open={activity} onClose={() => setActivity(false)} />}
    </>
  );
}

function MoreSheetBody({
  user,
  items,
  link,
  pathname,
  canActivity,
  onActivity,
  close,
}: {
  user?: string | undefined;
  items: ShellNavItem[];
  link: (n: ShellNavItem) => string;
  pathname: string;
  canActivity: boolean;
  onActivity: () => void;
  close: () => void;
}) {
  const href = useCtxHref();
  const me = useMe().data;
  const logout = useLogout();
  const row =
    "flex min-h-[50px] w-full items-center gap-3 rounded-xl px-3.5 text-left text-[15px] font-medium text-foreground transition-colors active:bg-gray-100 dark:active:bg-white/[0.06]";
  return (
    <div className="px-1 pb-1">
      <IntentLink href={href("/account/")} onClick={close} className="mb-3 mt-1 flex items-center gap-3 rounded-2xl border border-gray-200 bg-secondaryBg p-3 active:scale-[0.99] dark:border-white/[0.08] dark:bg-white/[0.03]">
        <span className="inline-flex size-11 shrink-0 items-center justify-center rounded-full bg-pink-500 text-base font-semibold text-white">
          {(user ?? "?").slice(0, 1).toUpperCase()}
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[15px] font-semibold text-foreground">{user ?? "…"}</span>
          {me && (
            <span className="block truncate text-xs text-gray-500">
              {me.email} · {ROLE_LABEL[me.role] ?? me.role}
            </span>
          )}
        </span>
        <ChevronRight className="size-4 shrink-0 text-gray-400" aria-hidden />
      </IntentLink>
      <div className="grid grid-cols-4 gap-2">
        {items.map((n) => {
          const Icon = n.icon;
          const active = n.match(pathname);
          return (
            <IntentLink
              key={n.href}
              href={link(n)}
              onClick={close}
              aria-current={active ? "page" : undefined}
              className={cx(
                "flex h-[78px] flex-col items-center justify-center gap-1.5 rounded-2xl border text-xs font-medium transition-transform active:scale-95",
                active
                  ? "border-pink-500/40 bg-pink-500/10 text-foreground"
                  : "border-gray-200 bg-secondaryBg text-neutral-secondary dark:border-white/[0.08] dark:bg-white/[0.03]",
              )}
            >
              <Icon className={cx("size-[22px]", active ? "text-pink-600 dark:text-pink-700" : "text-gray-500")} aria-hidden />
              {n.label}
            </IntentLink>
          );
        })}
      </div>
      <div className="mt-3 flex flex-col">
        <button
          type="button"
          className={row}
          onClick={() => {
            close();
            openCommandPalette();
          }}
        >
          <Search className="size-[18px] text-gray-500" aria-hidden />
          {t("검색 및 명령")}
        </button>
        {canActivity && (
          <button type="button" className={row} onClick={onActivity}>
            <Activity className="size-[18px] text-gray-500" aria-hidden />
            {t("활동")}
          </button>
        )}
        <div className="mx-3.5 my-1 h-px bg-gray-100 dark:bg-white/[0.06]" />
        <button type="button" className={cx(row, "text-danger")} onClick={() => { close(); logout(); }}>
          <LogOut className="size-[18px]" aria-hidden />
          {t("로그아웃")}
        </button>
      </div>
    </div>
  );
}

/** The canvas activity feed as a sheet on phones (the desktop shows it as a side column). */
function MobileActivitySheet({ ws, open, onClose }: { ws: Workspace; open: boolean; onClose: () => void }) {
  const router = useRouter();
  const href = useCtxHref();
  const { guard } = useLeaveGuard();
  const canvas = useCanvas(ws.env?.id, false);
  if (!ws.pid || !ws.env) return null;
  return (
    <BottomSheet open={open} onClose={onClose} label={t("활동")} className="h-[85dvh]">
      <div className="h-full min-h-0">
        <ActivityPanel
          pid={ws.pid}
          envId={ws.env.id}
          services={canvas.data?.services ?? []}
          onClose={onClose}
          onOpen={(ev) => {
            if (!ev.service_id) return;
            onClose();
            guard(() => router.push(href("/", { svc: ev.service_id }), { scroll: false }));
          }}
        />
      </div>
    </BottomSheet>
  );
}

// A disabled query stays pending even when there is no project to fetch. Keep the
// rail and workspace switcher usable while routing the user to a valid target.
const ENV_PAGES = new Set(["observability", "logs", "traces", "query", "sandboxes"]);

function WorkspaceContent({ ws, pathname, children }: { ws: Workspace; pathname: string; children: ReactNode }) {
  const route = pathname.split("/")[1] ?? "";
  const required = ENV_PAGES.has(route);
  const canvas = route === "";
  const invalid = ws.missingEnvironment && (required || canvas || route === "settings" || route === "templates");
  if (!required && !invalid && !(canvas && ws.error)) return children;
  if (ws.isPending) return <div className="grid h-full place-items-center"><Spinner /></div>;
  if (ws.env && !ws.error) return children;
  return <WorkspaceNotice ws={ws} />;
}

function WorkspaceNotice({ ws }: { ws: Workspace }) {
  const caps = useCaps(ws.pid, ws.wsid);
  const failed = [ws.workspaces, ws.allProjects, ws.project].filter(q => q.isError);
  const missing = ws.missingEnvironment || (!!ws.pid && !ws.error);
  const title = ws.error ? t("작업 공간을 열 수 없습니다") : missing ? t("환경을 찾을 수 없습니다") : t("프로젝트가 없습니다");
  return (
    <div className="grid min-h-full place-items-center px-5 py-10">
      <section className="max-w-md text-center" role={ws.error || missing ? "alert" : "status"}>
        <h1 className="text-xl font-semibold">{title}</h1>
        <p className="mt-2 break-words text-sm text-gray-600">
          {ws.error ? errorMessage(ws.error) : missing
            ? t("환경이 삭제되었거나 이름이 바뀌었을 수 있습니다. 사용할 환경을 다시 선택하세요.")
            : t("이 화면을 사용하려면 프로젝트가 있는 작업 공간으로 전환하거나 프로젝트를 먼저 만드세요.")}
        </p>
        <div className="mt-5 flex flex-wrap justify-center gap-2">
          {failed.length > 0 && (
            <Button loading={failed.some(q => q.isFetching)} onClick={() => failed.forEach(q => void q.refetch())}>
              <RotateCw />{t("다시 시도")}
            </Button>
          )}
          {!ws.pid && !ws.error && caps.canCreateProjects && (
            <IntentLink href={withCtx("/projects/", { ws: ws.wsid }, { new: "project" })} className="inline-flex h-[34px] items-center gap-2 rounded-md bg-pink-500 px-3 text-sm font-medium text-white">
              <Plus className="size-4" />{t("새 프로젝트")}
            </IntentLink>
          )}
          {missing && ws.envs.map(e => (
            <Button key={e.id} onClick={() => ws.switchEnv(e.name)}>{e.name}</Button>
          ))}
          <IntentLink href={withCtx("/projects/", { ws: ws.wsid })} className="inline-flex h-[34px] items-center rounded-md border border-gray-300 px-3 text-sm hover:bg-gray-100">
            {t("모든 프로젝트")}
          </IntentLink>
        </div>
      </section>
    </div>
  );
}

function ShellInner({ children }: { children: ReactNode }) {
  const me = useQuery({ queryKey: qk.me, queryFn: api.me, staleTime: 60_000 });
  const ws = useWorkspace();
  const pathname = usePathname() || "/";
  const admin = pathname.startsWith("/admin");
  useEffect(() => {
    // Reuse rail labels so multiple monitoring tabs can be distinguished
    // without copying a log filter or query into the document title.
    if (admin || pathname.startsWith("/settings") || pathname.startsWith("/account")) return;
    const page = SHELL_NAV.find(item => item.match(pathname));
    const scoped = ENV_PAGES.has(pathname.split("/")[1] ?? "") || pathname === "/";
    document.title = [page?.label, scoped && ws.detail?.name, scoped && ws.env?.name, "Aven"].filter(Boolean).join(" · ");
  }, [pathname, admin, ws.detail?.name, ws.env?.name]);
  useProjectEvents(me.data && !admin ? ws.pid : null);
  const frameColor = !admin && ws.env && !ws.isDefaultEnv ? `${envColor(ws.env.name)}80` : undefined;
  const [panelOpen, setPanelOpen] = useState(false);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const ctxVal = useMemo(() => ({ slot, setOpen: setPanelOpen }), [slot]);
  // Activity lives on the project canvas only; an open service pane takes the right side instead.
  const activityOpen = useActivityOpen();
  const activityShown = activityOpen && !admin && pathname === "/" && !panelOpen && !!ws.pid && !!ws.env;

  return (
    <div className="relative h-dvh bg-transparent dark:bg-background">
      <div className="absolute inset-0 flex flex-col">
        <Toaster shifted={activityShown} />
        {me.data && <CommandPalette ws={ws} />}
        <TopBar user={me.data?.user ?? "?"} ws={ws} admin={admin} />
        <div className="flex min-h-0 flex-1 flex-row">
          <Rail />
          <div className="flex min-h-0 min-w-0 flex-1 flex-row">
            <div className="relative min-h-0 min-w-0 flex-1">
              <div className="absolute inset-0 overflow-hidden bg-transparent">
                <div className="absolute inset-0 grid grid-cols-1 grid-rows-[minmax(0,1fr)]">
                  <div
                    className="stack-container relative z-0 col-start-1 row-start-1 grid overflow-hidden"
                    style={{ transformOrigin: "center top" }}
                  >
                    <div
                      className={cx(
                        "nested-canvas scrollbar-hide relative block h-full max-w-full grid-cols-[minmax(0px,_1fr)] grid-rows-[auto_1fr] overflow-y-auto sm:grid sm:grid-rows-1 sm:overflow-x-hidden md:grid-rows-[initial] md:px-0",
                        panelOpen && "sm:grid-cols-[0px_100%] lg:grid-cols-[1fr_70%] xl:grid-cols-[1fr_minmax(auto,_919px)] 2xl:grid-cols-[1fr_minmax(auto,_1023px)] 3xl:grid-cols-[1fr_minmax(auto,_1199px)]",
                      )}
                    >
                      <div className="absolute inset-0 flex">
                        <main
                          className="canvas-container relative grid flex-1 grid-rows-[minmax(0,1fr)] overflow-hidden bg-background"
                          style={frameColor ? { border: `1px solid ${frameColor}` } : undefined}
                        >
                          {!admin && <EnvTab ws={ws} />}
                          <div id="aven-scroll" data-page-scroll className="h-full min-h-0 overflow-y-auto">
                            {me.isPending ? (
                              <div className="dot-grid flex h-full items-center justify-center">
                                <Spinner />
                              </div>
                            ) : me.isError ? (
                              <div className="dot-grid flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
                                <div className="text-base font-semibold">{t("서버에 연결할 수 없습니다")}</div>
                                <div className="max-w-sm text-sm text-gray-600">
                                  {t("{error}. Aven 서버가 실행 중인지 확인한 뒤 다시 시도하세요.", { error: errorMessage(me.error) })}
                                </div>
                                <Button size="sm" onClick={() => me.refetch()}>
                                  <RotateCw /> {t("다시 시도")}
                                </Button>
                              </div>
                            ) : (
                              <PanelCtx.Provider value={ctxVal}>
                                <InstanceNotice />
                                <MfaSetupGate me={me.data}>
                                  <WorkspaceContent ws={ws} pathname={pathname}>{children}</WorkspaceContent>
                                </MfaSetupGate>
                                {!admin && <FirstRunOnboarding me={me.data} />}
                              </PanelCtx.Provider>
                            )}
                          </div>
                        </main>
                      </div>
                      {/* A detail stacks above the service. Its scroll region must
                          follow the available viewport, even when the service
                          underneath contains thousands of pixels of settings. */}
                      {panelOpen && (
                        <div
                          ref={setSlot}
                          className="metro-pane-wrapper relative inset-0 z-[30] col-start-2 row-start-2 grid h-full min-h-[520px] w-auto min-w-full grid-rows-[minmax(0,1fr)] justify-items-end overflow-hidden px-0 sm:row-start-1 md:min-w-[initial]"
                        />
                      )}
                    </div>
                  </div>
                </div>
              </div>
            </div>
            {!admin && <ActivityColumn ws={ws} open={activityShown} />}
          </div>
        </div>
        <MobileTabBar user={me.data?.user ?? "?"} ws={ws} admin={admin} />
      </div>
    </div>
  );
}

export function Shell({ children }: { children: ReactNode }) {
  return (
    <Suspense fallback={<BootSplash />}>
      <UnsavedChangesProvider><ShellInner>{children}</ShellInner></UnsavedChangesProvider>
    </Suspense>
  );
}
