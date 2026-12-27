"use client";

import { IntentLink } from "@/components/IntentLink";
import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useCanvasList } from "@/lib/listQueries";
import { replaceListParams } from "@/lib/listNavigation";
import { useListSearch } from "@/lib/useListSearch";
import { ArrowUpRight, ChevronDown, FolderPlus, LayoutTemplate, LayoutGrid, List, Plus, Search, X } from "lucide-react";
import { useRouter, useSearchParams } from "next/navigation";
import { useCaps, useMe } from "@/lib/queries";
import { useWorkspace } from "@/lib/workspace";
import { withCtx } from "@/lib/nav";
import { Button, AvenMark, errorMessage } from "@/components/ui";
import { Toaster } from "@/components/Toaster";
import { BootSplash } from "@/components/Providers";
import { CommandPalette } from "@/components/CommandPalette";
import { InboxMenu } from "@/components/InboxMenu";
import { NewProjectDialog, SearchButton } from "@/components/Shell";
import { useKeyboardShortcuts } from "@/components/KeyboardShortcuts";
import { ProjectCard, ProjectRow, ProjectSkeleton, LIST_FRAME } from "@/components/projects/ProjectCard";
import { ProjectSummary, RecentDeployments, ServiceMatches } from "@/components/projects/ProjectOverview";
import { isFailed, projectOverview, serviceTargets, matchesService } from "@/lib/projectOverview";
import { DashboardSidebar, MobileNav, ScopeMenu, UserMenu } from "@/components/projects/DashboardSidebar";
import { t } from "@/lib/i18n";
import { readStorage, writeStorage } from "@/lib/storage";

const FAV_KEY = "aven.favorites.v1";
const VIEW_KEY = "aven.projects.view.v1";
const SORT_KEY = "aven.projects.sort.v1";

const SORTS = [
  { value: "recent", label: t("정렬: 최근 활동") },
  { value: "created", label: t("정렬: 생성일") },
  { value: "name", label: t("정렬: 이름순") },
] as const;
type Sort = (typeof SORTS)[number]["value"];

function useFavorites() {
  const [fav, setFav] = useState<string[]>([]);
  useEffect(() => {
    try {
      const stored: unknown = JSON.parse(readStorage(FAV_KEY) ?? "[]");
      if (Array.isArray(stored)) setFav(stored.filter((id): id is string => typeof id === "string"));
    } catch {
      /* ignore */
    }
  }, []);
  const toggle = useCallback((id: string) =>
    setFav((f) => {
      const n = f.includes(id) ? f.filter((x) => x !== id) : [...f, id];
      writeStorage(FAV_KEY, JSON.stringify(n));
      return n;
    }), []);
  return { fav, toggle };
}

/** A string preference persisted in localStorage (read after mount so SSR markup matches). */
function useStoredPref<T extends string>(key: string, allowed: readonly T[], fallback: T) {
  const [value, setValue] = useState<T>(fallback);
  useEffect(() => {
    const v = readStorage(key);
    if (v && (allowed as readonly string[]).includes(v)) setValue(v as T);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  const set = (v: T) => {
    setValue(v);
    writeStorage(key, v);
  };
  return [value, set] as const;
}

function ViewToggle({ view, onChange }: { view: "grid" | "list"; onChange: (v: "grid" | "list") => void }) {
  const items = [
    { value: "grid" as const, label: t("카드로 보기"), icon: <LayoutGrid /> },
    { value: "list" as const, label: t("목록으로 보기"), icon: <List /> },
  ];
  return (
    <div role="radiogroup" aria-label={t("보기 방식")} className="flex rounded-lg border border-black/5 bg-gray-50 dark:border-white/5">
      {items.map((it) => {
        const on = view === it.value;
        return (
          <button
            key={it.value}
            type="button"
            role="radio"
            aria-checked={on}
            tabIndex={on ? 0 : -1}
            onKeyDown={(event) => {
              if (!["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End"].includes(event.key)) return;
              event.preventDefault();
              const next = event.key === "Home" ? "grid" : event.key === "End" ? "list" : view === "grid" ? "list" : "grid";
              onChange(next);
              event.currentTarget.parentElement?.querySelectorAll("button")[next === "grid" ? 0 : 1]?.focus();
            }}
            aria-label={it.label}
            title={it.label}
            data-state={on ? "on" : "off"}
            onClick={() => onChange(it.value)}
            className="relative flex h-[32px] w-[32px] cursor-pointer items-center justify-center border-transparent text-sm focus:outline-none focus-visible:rounded-lg focus-visible:outline-offset-0 focus-visible:outline-pink-200 data-[state=off]:text-gray-600 data-[state=on]:text-foreground data-[state=off]:hover:text-gray-800"
          >
            {on && <div className="absolute inset-0 rounded-lg border-[0.5px] border-black/10 bg-white dark:border-black/60 dark:bg-secondaryBg" />}
            <div className="z-10 flex items-center justify-center">
              <div aria-hidden="true" className="icon-container icon-sm text-current text-lg">
                {it.icon}
              </div>
            </div>
          </button>
        );
      })}
    </div>
  );
}

/** First run of a workspace: what a project is and the two ways to start. */
function EmptyProjects({ canCreate, workspace, onCreate, templatesHref }: { canCreate: boolean; workspace?: string; onCreate: () => void; templatesHref: string }) {
  return (
    <div className="dot-grid flex flex-col items-center rounded-lg border border-dashed border-gray-200 px-6 py-16 text-center">
      <div className="flex size-12 items-center justify-center rounded-xl border border-gray-200 bg-secondaryBg">
        <FolderPlus className="size-5 text-pink-500" aria-hidden />
      </div>
      <h2 className="mt-4 text-base font-semibold text-foreground">{t("프로젝트가 아직 없습니다")}</h2>
      <p className="mt-1.5 max-w-sm text-sm leading-relaxed text-gray-500">
        {canCreate
          ? t("프로젝트에 서비스, 데이터베이스, 환경을 모아 둡니다. 빈 프로젝트로 시작하거나 템플릿을 배포해 보세요.")
          : workspace
            ? t("{workspace}에 볼 수 있는 프로젝트가 없습니다. 작업 공간 admin에게 초대를 요청하세요.", { workspace })
            : t("볼 수 있는 프로젝트가 없습니다. 작업 공간 admin에게 초대를 요청하세요.")}
      </p>
      {canCreate && (
        <div className="mt-5 flex flex-wrap items-center justify-center gap-2">
          <Button variant="primary" onClick={onCreate}>
            <Plus /> {t("새 프로젝트")}
          </Button>
          <IntentLink href={templatesHref} className="inline-flex h-[34px] items-center gap-2 rounded-md border border-gray-200 px-3 text-sm text-foreground hover:bg-gray-100">
            <LayoutTemplate className="size-4" aria-hidden /> {t("템플릿 둘러보기")}
          </IntentLink>
        </div>
      )}
    </div>
  );
}

function ProjectsInner() {
  const ws = useWorkspace();
  const router = useRouter();
  const caps = useCaps(null, ws.wsid);
  const [creating, setCreating] = useState(false);
  const { text: q, change: setQ } = useListSearch();
  const searchRef = useRef<HTMLInputElement>(null);
  // ?new=project (from the command palette) opens the create dialog once, then drops the param.
  const params = useSearchParams();
  const wantNew = params.get("new") === "project";
  useEffect(() => {
    if (!wantNew || !caps.canCreateProjects) return;
    setCreating(true);
    router.replace(withCtx("/projects/", { ws: params.get("ws") }));
  }, [wantNew, caps.canCreateProjects, router, params]);
  useKeyboardShortcuts([
    { keys: "/", label: t("프로젝트 검색에 포커스"), group: t("대시보드"), onTrigger: () => searchRef.current?.focus() },
    { keys: "mod+/", label: t("새 프로젝트 만들기"), group: t("대시보드"), enabled: caps.canCreateProjects, onTrigger: () => setCreating(true) },
  ]);
  const [sort, setSort] = useStoredPref<Sort>(SORT_KEY, ["recent", "created", "name"], "recent");
  const [view, setView] = useStoredPref(VIEW_KEY, ["grid", "list"] as const, "list");
  const { fav, toggle } = useFavorites();
  const projects = ws.projects;
  const all = useMemo(() => projects.data ?? [], [projects.data]);

  // "Recent activity" = newest deployment in the default environment (same canvas queries the cards use), else creation time.
  const environmentIds = useMemo(() => all.map(p => p.default_environment_id), [all]);
  const canvases = useCanvasList(environmentIds);
  const byProject = useMemo(() => new Map(all.map((p, i) => [p.id, canvases[i]])), [all, canvases]);
  const targets = useMemo(() => serviceTargets(all, canvases), [all, canvases]);
  const attention = params.get("health") === "failed";
  const matches = useMemo(() => {
    if (!q.trim() && !attention) return [];
    return targets.filter(target => (!attention || isFailed(target.service)) &&
      (!q.trim() || matchesService(target, q) || (attention && target.project.name.toLowerCase().includes(q.trim().toLowerCase()))));
  }, [targets, q, attention]);
  const failed = canvases.filter(c => c.isError && !c.restricted);
  const activity = useMemo(() => {
    const m: Record<string, string> = {};
    all.forEach((p, i) => {
      let t = p.created_at;
      for (const s of canvases[i]?.data?.services ?? []) if (s.latest_deployment && s.latest_deployment.created_at > t) t = s.latest_deployment.created_at;
      m[p.id] = t;
    });
    return m;
  }, [all, canvases]);

  const list = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const related = new Set(matches.map(m => m.project.id));
    const base = all.filter((p) => attention ? related.has(p.id) : !needle || related.has(p.id) || `${p.name} ${p.description}`.toLowerCase().includes(needle));
    const sorted = [...base].sort((a, b) =>
      sort === "name" ? a.name.localeCompare(b.name) : sort === "created" ? b.created_at.localeCompare(a.created_at) : (activity[b.id] ?? "").localeCompare(activity[a.id] ?? ""),
    );
    return [...sorted.filter((p) => fav.includes(p.id)), ...sorted.filter((p) => !fav.includes(p.id))];
  }, [all, q, sort, fav, activity, matches, attention]);

  const user = useMe().data?.user;
  const overview = useMemo(() => projectOverview(all, canvases), [all, canvases]);
  useEffect(() => {
    document.title = [t("프로젝트|plural"), ws.curWorkspace?.name, "Aven"].filter(Boolean).join(" · ");
  }, [ws.curWorkspace?.name]);
  const workspaceAdmin = ws.curWorkspace?.role === "owner" || ws.curWorkspace?.role === "admin";

  return (
    <div className="relative min-h-dvh bg-background sm:h-dvh">
      <Toaster />
      <CommandPalette ws={ws} targets={targets} />
      <NewProjectDialog
        open={creating}
        onClose={() => setCreating(false)}
        workspaceId={ws.wsid}
        workspaceName={ws.curWorkspace?.name}
        onCreated={(id) => router.push(withCtx("/", { project: id }))}
      />
      <div className="flex flex-col sm:absolute sm:inset-0">
        <header className="console-bar pt-safe">
          <div className="flex min-w-0 items-center gap-3">
            <IntentLink href="/projects/" className="console-brand"><AvenMark /> Aven</IntentLink>
            <span className="text-gray-300" aria-hidden>/</span>
            <div className="min-w-0 max-w-48"><ScopeMenu wsList={ws.wsList} cur={ws.curWorkspace} wsid={ws.wsid} /></div>
          </div>
          <SearchButton />
          <div className="flex shrink-0 items-center gap-2">
            <InboxMenu />
            <div className="hidden max-w-44 border-l border-gray-200 pl-2 sm:block"><UserMenu user={user ?? ""} /></div>
          </div>
        </header>
        <div className="flex min-h-0 flex-1">
          <DashboardSidebar wsid={ws.wsid} workspaceAdmin={workspaceAdmin} />
          <main className="min-w-0 flex-1 sm:overflow-y-auto">
            <div className="project-content">
              <div className="flex items-center justify-between gap-2">
                <h1 className="text-[23px] font-bold tracking-tight">{t("프로젝트|plural")}</h1>
                <span className="mr-auto hidden text-xs text-gray-600 sm:block">{t("기본 환경 기준")}</span>
                {caps.canCreateProjects && (
                  <Button variant="primary" className="console-create" onClick={() => setCreating(true)}>
                    <span>{t("새 프로젝트")}</span><ArrowUpRight aria-hidden />
                  </Button>
                )}
              </div>
              {all.length > 0 && <ProjectSummary overview={overview} count={all.length} favorites={all.filter(p => fav.includes(p.id)).length} attention={attention} onAttention={() => replaceListParams({ health: attention ? null : "failed" })} />}
              <div className="project-tools">
                <label className="group mr-auto flex min-w-0 cursor-text items-center gap-2 rounded-md border border-gray-200 bg-transparent px-2.5 py-1.5 text-sm text-neutral-secondary hover:border-gray-400 focus-within:border-pink-400 w-56">
                  <div className="icon-container icon-sm shrink-0 text-lg text-gray-500" aria-hidden="true">
                    <Search />
                  </div>
                  <input
                    ref={searchRef}
                    value={q}
                    onChange={(e) => setQ(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Escape") {
                        e.stopPropagation();
                        setQ("");
                        e.currentTarget.blur();
                      }
                    }}
                    placeholder={t("프로젝트 또는 서비스 검색")}
                    aria-label={t("프로젝트 또는 서비스 검색")}
                    className="h-5 min-w-0 flex-1 bg-transparent text-left text-sm text-foreground placeholder:text-neutral-secondary focus:outline-none"
                  />
                  {q ? (
                    <button type="button" aria-label={t("검색 지우기")} onClick={() => setQ("")} className="shrink-0 cursor-pointer text-gray-500 hover:text-foreground">
                      <X className="size-3.5" />
                    </button>
                  ) : (
                    <span className="hidden shrink-0 items-center gap-0.5 sm:flex" aria-hidden>
                      <kbd className="rounded border border-gray-200 bg-gray-100 px-1 font-sans text-xs text-gray-500">/</kbd>
                    </span>
                  )}
                </label>
                <div className="group flex w-auto flex-col">
                  <label className="sr-only" htmlFor="project-sort">
                    {t("프로젝트 정렬")}
                  </label>
                  <div className="relative flex items-center">
                    <select
                      id="project-sort"
                      value={sort}
                      onChange={(e) => setSort(e.target.value as Sort)}
                      className="select h-[34px] w-full min-w-0 cursor-pointer appearance-none rounded-none border-none bg-transparent py-1 pl-0 pr-6 text-sm text-neutral-secondary hover:bg-transparent hover:text-gray-700 focus:outline-none focus-visible:underline"
                    >
                      {SORTS.map((s) => (
                        <option key={s.value} value={s.value} className="bg-background text-foreground">
                          {s.label}
                        </option>
                      ))}
                    </select>
                    <div className="pointer-events-none absolute right-1.5 top-px flex min-h-full items-center">
                      <div className="icon-container icon-sm w-1 text-lg text-gray-400" aria-hidden="true">
                        <ChevronDown />
                      </div>
                    </div>
                  </div>
                </div>
                <ViewToggle view={view} onChange={setView} />
              </div>
              {failed.length > 0 && (
                <div role="alert" className="mb-4 flex flex-wrap items-center justify-between gap-2 text-sm">
                  <span>{t("일부 서비스 상태를 불러오지 못했습니다.")}</span>
                  <Button onClick={() => failed.forEach(row => void row.refetch())}>{t("다시 시도")}</Button>
                </div>
              )}
              {attention && (
                <div className="mb-4 flex items-center justify-between gap-2 text-sm">
                  <strong>{t("확인 필요")}</strong>
                  <button type="button" className="cursor-pointer text-pink-600 hover:underline" onClick={() => replaceListParams({ health: null })}>{t("필터 지우기")}</button>
                </div>
              )}
              {matches.length > 0 && <ServiceMatches key={q + String(attention)} matches={matches} />}
              {projects.isPending || (!list.length && (q.trim() || attention) && overview.pending) ? (
                <ProjectSkeleton view={view} />
              ) : projects.isError ? (
                <div className="rounded-lg border border-gray-200 p-4 text-sm">
                  {t("프로젝트를 불러오지 못했습니다.")}{" "}
                  <button type="button" onClick={() => projects.refetch()} className="cursor-pointer underline hover:text-pink-600">
                    {t("다시 시도")}
                  </button>
                </div>
              ) : ws.error && !ws.wsid ? (
                <div role="alert" className="rounded-lg border border-gray-200 p-4 text-sm">
                  {errorMessage(ws.error)}{" "}
                  <IntentLink href="/projects/" className="text-pink-600 hover:underline">
                    {t("내 작업 공간으로 돌아가기")}
                  </IntentLink>
                </div>
              ) : list.length === 0 && attention && !q.trim() ? (
                <p role="status" className="py-10 text-center text-sm text-gray-600">
                  {overview.error ? t("상태를 불러오지 못했습니다") : t("현재 확인이 필요한 서비스가 없습니다.")}
                </p>
              ) : list.length === 0 && q.trim() ? (
                <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-gray-200 px-6 py-14 text-center">
                  <Search className="size-5 text-gray-400" aria-hidden />
                  <p className="text-sm font-medium text-foreground">{t("“{query}”와 일치하는 프로젝트나 서비스가 없습니다", { query: q.trim() })}</p>
                  <button type="button" onClick={() => setQ("")} className="cursor-pointer text-sm text-pink-600 hover:underline">
                    {t("검색 지우기")}
                  </button>
                </div>
              ) : list.length === 0 ? (
                <EmptyProjects canCreate={caps.canCreateProjects} workspace={ws.curWorkspace?.name ?? ""} onCreate={() => setCreating(true)} templatesHref={withCtx("/templates/", { ws: ws.wsid })} />
              ) : view === "grid" ? (
                <div className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
                  {list.map((p) => (
                    <ProjectCard key={p.id} p={p} canvas={byProject.get(p.id)} favorite={fav.includes(p.id)} onFavorite={toggle} />
                  ))}
                </div>
              ) : (
                <div className={LIST_FRAME}>
                  <div className="project-line console-columns" aria-hidden>
                    <span>{t("프로젝트")}</span><span>{t("상태")}</span><span>{t("서비스")}</span><span>{t("최근 배포")}</span>
                  </div>
                  {list.map((p) => (
                    <ProjectRow key={p.id} p={p} canvas={byProject.get(p.id)} favorite={fav.includes(p.id)} onFavorite={toggle} />
                  ))}
                </div>
              )}
              {!attention && !q.trim() && <RecentDeployments overview={overview} />}
            </div>
          </main>
        </div>
        <MobileNav wsid={ws.wsid} />
      </div>
    </div>
  );
}

export default function ProjectsPage() {
  return (
    <Suspense fallback={<BootSplash />}>
      <ProjectsInner />
    </Suspense>
  );
}
