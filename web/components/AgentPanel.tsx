"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, ArrowUp, Ban, CheckCircle2, ChevronRight, CircleX, History, MessageSquare, Plus, RotateCw, ShieldAlert, Sparkles, Square, Trash2, Wrench, X } from "lucide-react";
import { agentApi, type AgentContext, type AgentPendingAction, type AgentRun } from "@/lib/agentApi";
import { dateLocale, t } from "@/lib/i18n";
import { useCaps } from "@/lib/queries";
import type { Workspace } from "@/lib/workspace";
import { Markdown } from "./AgentMarkdown";
import { AgentWorkspace, canStart, isActive, visibleItems, type AgentView, type WorkspaceItem } from "./agentWorkspace";
import { Badge, Button, EmptyState, ErrorBox, IconButton, Menu, MenuItem, Spinner, cx, useEscape } from "./ui";

const OPEN_EVENT = "aven:agent-open";
type OpenDetail = { prompt?: string; serviceId?: string; environmentId?: string };
export function openAvenAgent(detail: OpenDetail = {}) {
  window.dispatchEvent(new CustomEvent<OpenDetail>(OPEN_EVENT, { detail }));
}

const ACTIONS = new Set(["restart_service", "redeploy_service", "set_variables", "rollback_deployment"]);
function toolLabel(name: string) {
  switch (name) {
    case "list_projects": return t("프로젝트 목록 확인");
    case "list_services": return t("서비스 상태 확인");
    case "list_deployments": return t("배포 기록 확인");
    case "get_logs": return t("로그 읽기");
    case "get_metrics": return t("지표 확인");
    case "list_variables": return t("변수 이름 확인");
    case "restart_service": return t("서비스 재시작");
    case "redeploy_service": return t("서비스 재배포");
    case "set_variables": return t("변수 변경");
    case "rollback_deployment": return t("배포 롤백");
    default: return name;
  }
}

function RunStatus({ status }: { status: AgentRun["status"] }) {
  switch (status) {
    case "running": return <Badge tone="accent"><Activity aria-hidden className="motion-safe:animate-pulse" />{t("실행 중")}</Badge>;
    case "requires_action": return <Badge tone="warning"><ShieldAlert aria-hidden />{t("승인 대기 중")}</Badge>;
    case "completed": return <Badge tone="success"><CheckCircle2 aria-hidden />{t("완료")}</Badge>;
    case "failed": return <Badge tone="danger"><CircleX aria-hidden />{t("실패")}</Badge>;
    case "cancelled": return <Badge><Ban aria-hidden />{t("취소됨")}</Badge>;
  }
}

function RunBar({ view, workspace }: { view: AgentView; workspace: AgentWorkspace }) {
  const { run, phase } = view;
  const id = run?.id ?? view.requestedRunId;
  if (!id) return null;
  return (
    <div className="flex min-h-11 shrink-0 items-center gap-2 border-b border-gray-200 bg-gray-50 px-4 py-2">
      <div role="status" className="flex min-w-0 flex-1 items-center gap-2 text-xs text-gray-500">
        {run ? <RunStatus status={run.status} /> : phase === "starting" ? <><Spinner />{t("실행을 시작하는 중…")}</> : <Badge>{t("실행 상태 미확인")}</Badge>}
        <span title={id} className="truncate select-all font-mono">{id}</span>
      </div>
      {run?.status === "requires_action" && phase === "ready" && !view.issue && (
        <IconButton label={t("실행 상태 새로고침")} size="sm" onClick={() => void workspace.reconnect()}><RotateCw /></IconButton>
      )}
      {run && isActive(run) && (
        <Button size="sm" variant="outline" disabled={phase === "deciding"} loading={phase === "cancelling"} onClick={() => void workspace.cancel(run.id)}>
          {phase !== "cancelling" && <Square aria-hidden />}{t("실행 중단")}
        </Button>
      )}
    </div>
  );
}

function preview(value: unknown, limit: number) {
  if (value == null) return null;
  const text = typeof value === "string" ? value : JSON.stringify(value, null, 2);
  return text.length <= limit ? text : text.slice(0, limit) + "\n… " + t("({count}자 생략)", { count: text.length - limit });
}

function ToolStep({ item }: { item: Extract<WorkspaceItem, { kind: "tool" }> }) {
  const args = preview(item.args, 1500);
  const result = preview(item.result, 4000);
  const outcome = item.declined ? t("거절됨") : item.isError ? t("실패") : t("완료");
  const Icon = item.declined ? Ban : item.isError ? CircleX : CheckCircle2;
  const heading = (
    <>
      <Wrench aria-hidden className="size-3.5 shrink-0 text-gray-500" />
      <span className="min-w-0 truncate font-medium text-foreground">{toolLabel(item.name)}</span>
      <span className={cx("ml-auto flex shrink-0 items-center gap-1", item.declined ? "text-gray-500" : item.isError ? "text-danger" : "text-success")}><Icon aria-hidden className="size-3" />{outcome}</span>
    </>
  );
  if (!args && !result) return <div className="flex items-center gap-2 rounded-md border border-gray-200 px-2.5 py-2 text-xs">{heading}</div>;
  return (
    <details className="group/step rounded-md border border-gray-200 bg-gray-50 text-xs">
      <summary className="flex cursor-pointer list-none items-center gap-2 rounded-md px-2.5 py-2 focus-visible:ring-2 focus-visible:ring-pink-500 [&::-webkit-details-marker]:hidden">
        {heading}<ChevronRight aria-hidden className="size-3 shrink-0 text-gray-500 group-open/step:rotate-90" />
      </summary>
      <div className="space-y-2 border-t border-gray-200 p-2.5">
        {[[t("인자"), args], [t("결과"), result]].map(([label, body]) => body && (
          <div key={label}>
            <div className="mb-1 font-medium text-gray-500">{label}</div>
            <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-foreground">{body}</pre>
          </div>
        ))}
      </div>
    </details>
  );
}

function RunTimeline({ items }: { items: WorkspaceItem[] }) {
  return (
    <ol aria-label={t("실행 단계")} className="space-y-3">
      {items.map((item, index) => (
        <li key={index}>
          {item.kind === "user" ? (
            <div className="rounded-lg bg-gray-100 px-3 py-2.5">
              <h3 className="mb-1 text-xs font-semibold text-gray-500">{t("요청")}</h3>
              <p className="whitespace-pre-wrap break-words text-sm text-foreground">{item.text}</p>
            </div>
          ) : (
            <>
              {(index === 0 || items[index - 1]?.kind === "user") && <h3 className="mb-2 text-xs font-semibold text-gray-500">{t("실행 단계")}</h3>}
              {item.kind === "tool" ? <ToolStep item={item} /> : <div className="text-sm leading-6 text-foreground"><Markdown text={item.text} /></div>}
            </>
          )}
        </li>
      ))}
    </ol>
  );
}

function Approval({ action, disabled, onDecide }: { action: AgentPendingAction; disabled: boolean; onDecide: (approve: boolean) => void }) {
  return (
    <section role="alertdialog" aria-label={t("작업 확인")} className="space-y-2 rounded-lg border border-yellow-200 bg-warn-surface p-3">
      <h3 className="flex items-center gap-2 text-sm font-semibold"><ShieldAlert aria-hidden className="size-4 text-warn" />{t("{action} 확인", { action: toolLabel(action.name) })}</h3>
      <p className="break-words text-sm leading-5 text-gray-700">{action.summary}</p>
      {action.arguments && Object.keys(action.arguments).length > 0 && (
        <details className="text-xs text-gray-500"><summary className="cursor-pointer">{t("인자 보기")}</summary>
          <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap break-words rounded bg-gray-100 p-2 font-mono text-foreground">{JSON.stringify(action.arguments, null, 2)}</pre>
        </details>
      )}
      <div className="flex justify-end gap-2 pt-1">
        <Button size="sm" variant="outline" disabled={disabled} onClick={() => onDecide(false)}>{t("거절")}</Button>
        <Button size="sm" variant={action.name === "set_variables" || action.name === "rollback_deployment" ? "danger" : "primary"} disabled={disabled} onClick={() => onDecide(true)}>{t("승인하고 실행")}</Button>
      </div>
    </section>
  );
}

function HistoryMenu({ projectId, workspace, onSelect }: { projectId: string | null; workspace: AgentWorkspace; onSelect: (id: string) => void }) {
  const threads = useQuery({ queryKey: ["agent-threads", projectId], queryFn: ({ signal }) => agentApi.threads(projectId, signal), staleTime: 10_000 });
  return (
    <Menu label={t("실행 기록")} trigger={(props) => (
      <IconButton {...props} label={t("실행 기록")} size="sm" onClick={() => {
        if (!props["aria-expanded"]) void threads.refetch({ cancelRefetch: false });
        props.onClick();
      }}><History /></IconButton>
    )}>
      {(close) => (
        <div className="w-[min(285px,80vw)]">
          <div className="px-3 py-2 text-xs font-semibold text-gray-500">{t("실행 기록")}</div>
          {threads.isPending ? <div className="flex justify-center py-4"><Spinner /></div> : threads.isError ? (
            <div className="space-y-2 p-2"><ErrorBox error={threads.error} /><Button size="sm" onClick={() => void threads.refetch()}>{t("다시 시도")}</Button></div>
          ) : !threads.data.length ? <p className="px-3 py-4 text-xs text-gray-500">{t("실행 기록이 없습니다")}</p> : (
            <div className="max-h-80 overflow-y-auto">
              {threads.data.map((thread) => (
                <div key={thread.id} className="group/thread flex items-center">
                  <MenuItem className={cx("min-w-0 flex-1 gap-2", thread.id === workspace.snapshot().threadId && "bg-gray-100")} onSelect={() => { close(); onSelect(thread.id); }}>
                    <span className="min-w-0 flex-1 truncate">{thread.title || t("제목 없음")}</span>
                    <time dateTime={thread.updated_at} className="shrink-0 text-xs text-gray-500">{new Date(thread.updated_at).toLocaleDateString(dateLocale())}</time>
                  </MenuItem>
                  <IconButton size="sm" label={t("대화 삭제")} className="mr-1 sm:[@media(hover:hover)]:opacity-0 sm:group-hover/thread:opacity-100 sm:focus-visible:opacity-100" onClick={() => { close(); void workspace.removeThread(thread.id); }}><Trash2 /></IconButton>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </Menu>
  );
}

function AgentPanel({ ws, workspace, context, clearContext, onClose }: {
  ws: Workspace; workspace: AgentWorkspace; context: AgentContext; clearContext: () => void; onClose: () => void;
}) {
  const view = useSyncExternalStore(workspace.subscribe, workspace.snapshot, workspace.snapshot);
  const { run, phase } = view;
  const settings = useQuery({ queryKey: ["agent-settings"], queryFn: agentApi.settings, staleTime: 30_000 });
  const caps = useCaps(ws.pid);
  const [prompt, setPrompt] = useState("");
  const input = useRef<HTMLTextAreaElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  useEscape(onClose);
  useEffect(() => {
    const el = scroller.current;
    if (el && pinned.current) el.scrollTo({ top: el.scrollHeight });
  }, [view]);
  useEffect(() => {
    if (phase === "starting") setPrompt("");
  }, [phase]);

  const select = (id?: string) => {
    setPrompt("");
    clearContext();
    pinned.current = true;
    if (id) void workspace.openThread(id);
    else {
      workspace.newThread();
      input.current?.focus();
    }
  };
  const configured = settings.data?.configured;
  const start = (text: string) => {
    if (!configured || !text.trim() || !canStart(workspace.snapshot())) return;
    setPrompt("");
    pinned.current = true;
    void workspace.start(text, context);
  };
  const items = visibleItems(view);
  const pending = run?.status === "requires_action" ? run.pending_action : undefined;
  const env = ws.envs.find((env) => env.id === context.environment_id);
  const service = ws.detail?.services?.find((service) => service.id === context.service_id);
  const target = [ws.detail?.name, env?.name ?? context.environment_id, service?.name ?? context.service_id].filter(Boolean).join(" · ");
  const loading = phase === "loading" || (settings.isPending && !items.length && !run);
  const canReconnect = !!(view.threadId || view.requestedRunId) && (phase === "disconnected" || phase === "ready");
  return (
    <aside role="dialog" aria-label="Aven Agent" className="fixed inset-x-2 bottom-2 top-[60px] z-[60] flex animate-modal-scale-in flex-col overflow-hidden rounded-xl border border-neutral bg-background shadow-lg sm:inset-x-auto sm:bottom-3 sm:right-3 sm:w-[500px]">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-gray-200 px-3">
        <span className="flex size-8 items-center justify-center rounded-lg bg-pink-100 text-pink-600"><Sparkles aria-hidden className="size-4" /></span>
        <div className="min-w-0 flex-1">
          <h2 className="text-sm font-semibold leading-5">Aven Agent</h2>
          {settings.data?.model && <p className="truncate text-xs text-gray-500">{settings.data.model}</p>}
        </div>
        <HistoryMenu projectId={ws.pid} workspace={workspace} onSelect={select} />
        <IconButton label={t("새 작업")} size="sm" onClick={() => select()}><Plus /></IconButton>
        <IconButton label={t("닫기")} size="sm" onClick={onClose}><X /></IconButton>
      </header>
      <RunBar view={view} workspace={workspace} />
      <div ref={scroller} className="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4" onScroll={(e) => {
        const el = e.currentTarget;
        pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48;
      }}>
        {settings.isError && <div className="space-y-2"><ErrorBox error={settings.error} /><Button size="sm" onClick={() => void settings.refetch()}>{t("다시 시도")}</Button></div>}
        {settings.data && !configured && (
          <EmptyState icon={<Sparkles />} title={t("Aven Agent가 아직 연결되지 않았습니다")} action={caps.instanceAdmin && (
            <Link href="/admin/?section=agent" onClick={onClose} className="text-sm font-medium text-pink-600 hover:underline">{t("설정 > Aven Agent로 이동")}</Link>
          )}>{t("작업 공간 admin이 OpenAI 호환 모델(OpenAI, OpenRouter, Ollama 등)의 endpoint와 API key를 설정하면 쓸 수 있습니다.")}</EmptyState>
        )}
        {loading ? <div className="flex justify-center py-8"><Spinner /></div> : !items.length && !run && configured && phase === "ready" ? (
          <div className="space-y-4 pt-4">
            <h3 className="text-base font-semibold">{t("어떤 작업을 실행할까요?")}</h3>
            <div className="grid gap-2">{[t("서비스 상태를 요약해 줘"), t("최근 실패한 배포의 원인을 찾아 줘")].map((text) => (
              <button type="button" key={text} onClick={() => start(text)} className="flex cursor-pointer items-center justify-between rounded-md border border-gray-200 bg-gray-50 px-3 py-2.5 text-left text-sm text-gray-700 hover:border-pink-300 focus-visible:ring-2 focus-visible:ring-pink-500">
                {text}<ChevronRight aria-hidden className="size-3.5 text-gray-400" />
              </button>
            ))}</div>
          </div>
        ) : items.length > 0 && <RunTimeline key={view.threadId ?? "new"} items={items} />}
        {phase === "syncing" && <div role="status" className="flex items-center gap-2 text-xs text-gray-500"><Spinner className="size-3" />{t("실행 상태 확인 중…")}</div>}
        {run?.status === "failed" && <ErrorBox error={run.error || t("실행에 실패했습니다.")} />}
        {view.issue && (
          <div className="space-y-2">
            <ErrorBox error={view.issue} />
            {canReconnect && <Button size="sm" variant="outline" onClick={() => void workspace.reconnect()}><RotateCw />{t("다시 연결")}</Button>}
          </div>
        )}
        {run && pending && <Approval action={pending} disabled={phase !== "ready"} onDecide={(approve) => void workspace.decide(run.id, pending.call_id, approve)} />}
      </div>
      {configured && (
        <form className="shrink-0 space-y-2 border-t border-gray-200 p-3" onSubmit={(e) => { e.preventDefault(); start(prompt); }}>
          {target && <p className="truncate px-1 text-xs text-gray-500" title={target}>{target}</p>}
          <div className="flex items-end gap-2 rounded-lg border border-gray-200 px-3 py-2 focus-within:border-pink-400">
            <textarea ref={input} aria-label={t("에이전트 작업 지시")} autoFocus rows={1} value={prompt} disabled={phase === "loading"} onChange={(e) => setPrompt(e.target.value)}
              placeholder={pending ? t("먼저 위 작업을 승인하거나 거절하세요") : t("실행할 작업을 입력하세요")}
              className="max-h-36 min-h-7 flex-1 resize-none bg-transparent py-1 text-sm outline-none placeholder:text-gray-500" style={{ fieldSizing: "content" } as React.CSSProperties}
              onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); start(prompt); } }} />
            <IconButton type="submit" label={t("작업 실행")} size="sm" disabled={!prompt.trim() || !canStart(view)} className="!text-pink-600 disabled:!text-gray-400"><ArrowUp /></IconButton>
          </div>
        </form>
      )}
    </aside>
  );
}

function AgentLauncher({ ws }: { ws: Workspace }) {
  const qc = useQueryClient();
  const [workspace] = useState(() => new AgentWorkspace(
    () => { void qc.invalidateQueries({ queryKey: ["agent-threads"] }); },
    (name) => {
      if (ACTIONS.has(name)) {
        for (const key of ["canvas", "instance", "deployments", "project"]) void qc.invalidateQueries({ queryKey: [key] });
      }
    },
  ));
  const [open, setOpen] = useState(false);
  const [overrides, setOverrides] = useState<OpenDetail | null>(null);
  const button = useRef<HTMLButtonElement>(null);
  const serviceId = useSearchParams().get("svc") ?? undefined;
  const projectId = ws.pid ?? undefined;
  const environmentId = ws.env?.id;
  function contextFor(detail: OpenDetail | null): AgentContext {
    const env = detail?.environmentId ?? environmentId;
    const service = detail?.serviceId ?? serviceId;
    return {
      ...(projectId && { project_id: projectId }),
      ...(env && { environment_id: env }),
      ...(service && { service_id: service }),
    };
  }
  useEffect(() => () => workspace.dispose(), [workspace]);
  useEffect(() => {
    const onOpen = (event: Event) => {
      const detail = (event as CustomEvent<OpenDetail>).detail;
      setOpen(true);
      if (detail?.prompt) {
        workspace.newThread();
        setOverrides(detail);
        void workspace.attach();
        void workspace.start(detail.prompt, contextFor(detail));
      } else void workspace.attach();
    };
    window.addEventListener(OPEN_EVENT, onOpen);
    return () => window.removeEventListener(OPEN_EVENT, onOpen);
  }, [workspace, projectId, environmentId, serviceId]);
  const close = () => {
    workspace.detach();
    setOpen(false);
    button.current?.focus();
  };
  const toggle = () => {
    if (open) close();
    else {
      setOpen(true);
      void workspace.attach();
    }
  };
  return (
    <>
      <button ref={button} type="button" aria-label={t("Aven 에이전트")} title={t("Aven 에이전트")} aria-pressed={open}
        onClick={toggle}
        className={cx("flex h-9 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border border-transparent px-2 text-sm font-medium text-neutral-secondary hover:bg-gray-100 hover:text-gray-900 sm:h-[30px] dark:hover:bg-white/10", open && "bg-gray-100 text-gray-800 dark:bg-white/10")}>
        <span className="icon-container icon-sm text-lg text-current"><MessageSquare /></span><span className="hidden sm:inline">{t("에이전트")}</span>
      </button>
      {open && createPortal(<AgentPanel ws={ws} workspace={workspace} clearContext={() => setOverrides(null)} onClose={close}
        context={contextFor(overrides)} />, document.body)}
    </>
  );
}

export function AgentButton({ ws }: { ws: Workspace }) {
  return <AgentLauncher key={ws.pid ?? ws.wsid} ws={ws} />;
}
