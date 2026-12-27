"use client";

import { useLogout } from "@/lib/useLogout";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { usePathname, useRouter } from "next/navigation";
import { Building2, CornerDownLeft, FolderKanban, Languages, LayoutGrid, LogOut, Monitor, Moon, Palette, Plus, Search, Sparkles, Sun, UserRound } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api";
import type { ServiceTarget } from "@/lib/projectOverview";
import { useCanvas, useCaps, useMe } from "@/lib/queries";
import { SHELL_NAV, canvasHref, withCtx, type PanelTab } from "@/lib/nav";
import { useLeaveGuard } from "@/lib/leaveGuard";
import { useTheme } from "./ThemeProvider";
import type { Workspace } from "@/lib/workspace";
import { PALETTE_TERMS } from "@/lib/i18n/search";
import { LOCALES, getLocale, setLocale, t } from "@/lib/i18n";
import { useKeyboardShortcuts } from "./KeyboardShortcuts";
import { ServiceIcon } from "./ServiceIcon";
import { openAvenAgent } from "./AgentPanel";
import { cx, errorMessage, useEscape, useFocusTrap, useScrollLock } from "./ui";
import { openSettingsAt } from "./panel/settings/nav";
import { toast } from "@/lib/uiState";

const OPEN_EVENT = "aven:command-palette";
/** Opens the command palette from anywhere (top bar search button, other components). */
export function openCommandPalette() {
  window.dispatchEvent(new Event(OPEN_EVENT));
}

type Command = {
  id: string;
  label: string;
  group: string;
  icon: ReactNode;
  /** Extra words matched by the search (ids, kinds, English names). */
  keywords?: string;
  hint?: string | undefined;
  /** Only listed once something is typed (per-service actions would bury everything else). */
  searchOnly?: boolean;
  run: () => void;
};

/** Every query word must appear in label/keywords/group; earlier and prefix matches rank higher. */
export function scoreCommand(query: string, c: Pick<Command, "label" | "keywords" | "group">): number {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return 1;
  const label = c.label.toLowerCase();
  const hay = `${label} ${(c.keywords ?? "").toLowerCase()} ${c.group.toLowerCase()}`;
  let score = 0;
  for (const w of words) {
    const i = hay.indexOf(w);
    if (i < 0) return 0;
    score += label.startsWith(w) ? 4 : label.includes(w) ? 2 : 1;
  }
  return score;
}

/**
 * Cmd/Ctrl+K command palette: jump to a page, service, project or workspace and run common actions.
 * Mounted once by the shell and once by the projects dashboard. On the canvas, "Add service" opens the create palette.
 */
export function CommandPalette({ ws, targets = [] }: { ws: Workspace; targets?: ServiceTarget[] }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const h = () => setOpen(true);
    window.addEventListener(OPEN_EVENT, h);
    return () => window.removeEventListener(OPEN_EVENT, h);
  }, []);
  useKeyboardShortcuts([{ keys: "mod+k", label: t("명령 팔레트 열기"), group: t("전역"), onTrigger: () => {
    // Another modal (create palette, confirm dialog) owns the keyboard; do not stack on top of it.
    if (!open && document.querySelector('[aria-modal="true"]')) return;
    setOpen((o) => !o);
  } }]);
  if (!open) return null;
  return <PaletteDialog ws={ws} targets={targets} onClose={() => setOpen(false)} />;
}

function PaletteDialog({ ws, targets, onClose }: { ws: Workspace; targets: ServiceTarget[]; onClose: () => void }) {
  const router = useRouter();
  const qc = useQueryClient();
  const { guard, guardExit } = useLeaveGuard();
  const logout = useLogout();
  const pathname = usePathname() || "/";
  const me = useMe().data;
  const caps = useCaps(ws.pid, ws.wsid);
  const { change, canSave, saving } = useTheme();
  // The dashboard already has each project's default canvas. Other pages may
  // not have opened the current environment yet, so fetch it on demand. Stay
  // subscribed when it is cached, or old services would never be refreshed.
  const inShell = !pathname.startsWith("/projects");
  const canRead = inShell && !!ws.env && (!ws.env.restricted || caps.canAdmin);
  const canvas = useCanvas(ws.env?.id, canRead);
  const dialog = useRef<HTMLDivElement>(null);
  useFocusTrap(dialog, true);
  useScrollLock(true);
  const [q, setQ] = useState("");
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const restore = useRef<Element | null>(null);
  useEscape(onClose);
  useEffect(() => {
    restore.current = document.activeElement;
    input.current?.focus();
    return () => (restore.current as HTMLElement | null)?.focus?.();
  }, []);

  const commands = useMemo(() => {
    const out: Command[] = [];
    const ctx = { project: ws.pid, env: ws.env && !ws.isDefaultEnv ? ws.env.name : null };
    const go = (href: string) => () => guard(() => router.push(href));
    const G_ACTIONS = t("작업");
    // Same rule as the canvas page: restricted environments are editable by project admins only.
    const canAddService = pathname === "/" && !!ws.pid && !!ws.env && caps.canEdit && !(ws.env.restricted && !caps.canAdmin);
    if (canAddService)
      out.push({ id: "add-service", label: t("서비스 추가"), group: G_ACTIONS, icon: <Plus />, keywords: PALETTE_TERMS.addService, run: go(canvasHref({ isNew: "1" }, ctx)) });
    if (caps.canCreateProjects) out.push({ id: "new-project", label: t("새 프로젝트"), group: G_ACTIONS, icon: <Plus />, keywords: "new project create", run: go(withCtx("/projects/", { ws: ws.wsid }, { new: "project" })) });
    // The projects dashboard has no agent panel and no current environment.
    if (ws.pid && inShell && !pathname.startsWith("/admin")) out.push({ id: "agent", label: t("Aven 에이전트에게 묻기"), group: G_ACTIONS, icon: <Sparkles />, keywords: "ai agent assistant chat", run: () => openAvenAgent() });

    const services = inShell ? (canRead && !canvas.isError ? canvas.data?.services ?? [] : []) : [];
    for (const s of services) {
      out.push({
        id: `svc-${s.id}`, label: s.name,
        group: ws.env ? t("서비스 · {env}", { env: ws.env.name }) : t("서비스"),
        icon: <ServiceIcon service={s} className="size-4" />,
        keywords: `service ${s.source_type} ${s.database_kind ?? ""} ${s.instance.domains.map(d => d.host).join(" ")}`,
        run: go(canvasHref({ svc: s.id }, ctx)),
      });
    }
    for (const { service, project, environment } of targets) {
      out.push({
        id: `svc-${service.id}`, label: service.name,
        group: t("서비스"), hint: `${project.name} · ${environment}`,
        icon: <ServiceIcon service={service} className="size-4" />,
        keywords: `service ${project.name} ${service.source_type} ${service.database_kind ?? ""} ${service.instance.domains.map(d => d.host).join(" ")}`,
        run: go(canvasHref({ svc: service.id }, { project: project.id, env: project.default_environment_id })),
      });
    }

    // What people look for by verb ("배포", "변수", "도메인") rather than by page.
    if (ws.env)
      for (const s of services) {
        const icon = <ServiceIcon service={s} className="size-4" />;
        const group = t("서비스 작업");
        const tab = (id: string, label: string, keywords: string, panelTab: PanelTab, before?: () => void) =>
          out.push({ id: `svc-${s.id}-${id}`, label: `${s.name} › ${label}`, group, icon, keywords, searchOnly: true, run: () => guard(() => { before?.(); router.push(canvasHref({ svc: s.id, tab: panelTab }, ctx)); }) });
        const envId = ws.env.id;
        if (caps.canEdit)
          out.push({
            id: `svc-${s.id}-deploy`,
            label: `${s.name} › ${t("새로 배포")}`,
            group,
            icon,
            keywords: PALETTE_TERMS.deploy,
            searchOnly: true,
            run: () => guard(() => {
              router.push(canvasHref({ svc: s.id }, ctx));
              api.deploy(s.id, envId).then(
                () => {
                  toast(t("{name} 배포를 시작했습니다", { name: s.name }));
                  qc.invalidateQueries({ queryKey: ["deployments"] });
                },
                (e) => toast(errorMessage(e)),
              );
            }),
          });
        tab("vars", t("변수"), PALETTE_TERMS.variables, "variables");
        tab("logs", t("배포와 로그"), PALETTE_TERMS.logs, "deployments");
        tab("metrics", t("지표"), PALETTE_TERMS.metrics, "metrics");
        if (!s.database_kind) tab("shell", t("셸"), PALETTE_TERMS.shell, "shell");
        tab("settings", t("설정"), PALETTE_TERMS.settings, "settings");
        if (!s.database_kind) tab("domain", t("도메인"), PALETTE_TERMS.domain, "settings", () => openSettingsAt(s.id, "networking"));
      }

    const G_PAGES = t("페이지");
    out.push({ id: "page-projects", label: t("모든 프로젝트"), group: G_PAGES, icon: <LayoutGrid />, keywords: "projects dashboard home", run: go(withCtx("/projects/", { ws: ws.wsid })) });
    for (const n of SHELL_NAV) {
      if (n.href === "/admin/" && !me?.instance_admin) continue;
      const Icon = n.icon;
      out.push({ id: `page-${n.href}`, label: n.label, group: G_PAGES, icon: <Icon />, keywords: n.href.replace(/\//g, " "), run: go(n.href === "/admin/" ? n.href : withCtx(n.href, ctx)) });
    }
    out.push({ id: "page-account", label: t("계정 설정"), group: G_PAGES, icon: <UserRound />, keywords: "account profile", run: go("/account/") });

    for (const p of ws.projects.data ?? [])
      out.push({
        id: `project-${p.id}`,
        label: p.name,
        group: t("프로젝트|plural"),
        icon: <FolderKanban />,
        keywords: `project ${p.description ?? ""}`,
        hint: p.id === ws.pid ? t("현재") : undefined,
        run: () => (p.id === ws.pid && pathname === "/" ? undefined : ws.switchProject(p.id)),
      });
    if (ws.wsList.length > 1)
      for (const w of ws.wsList)
        out.push({
          id: `ws-${w.id}`,
          label: w.name,
          group: t("작업 공간"),
          icon: <Building2 />,
          keywords: "workspace team",
          hint: w.id === ws.wsid ? t("현재") : undefined,
          run: () => w.id !== ws.wsid && (pathname.startsWith("/projects") ? router.push(withCtx("/projects/", { ws: w.id })) : ws.switchWorkspace(w.id)),
        });

    const G_PREFS = t("환경설정");
    if (canSave && !saving) {
      out.push({ id: "theme-settings", label: t("테마 및 언어"), group: G_PREFS, icon: <Palette />, keywords: "appearance theme classic railway", run: go(withCtx("/account/", ctx, { section: "appearance" })) });
      out.push({ id: "theme-dark", label: t("다크 테마로 바꾸기"), group: G_PREFS, icon: <Moon />, keywords: "theme dark", run: () => change({ mode: "dark" }) });
      out.push({ id: "theme-light", label: t("라이트 테마로 바꾸기"), group: G_PREFS, icon: <Sun />, keywords: "theme light", run: () => change({ mode: "light" }) });
      out.push({ id: "theme-system", label: t("시스템 테마 따르기"), group: G_PREFS, icon: <Monitor />, keywords: "theme system", run: () => change({ mode: "system" }) });
    }
    out.push({
      id: "locale",
      // Language names stay in their own language, as in LanguageSelect.
      label: LOCALES.find((l) => l.value !== getLocale())?.label ?? "English",
      group: G_PREFS,
      icon: <Languages />,
      keywords: `language locale english korean ${t("언어")}`,
      run: () => guardExit(() => setLocale(getLocale() === "ko" ? "en" : "ko")),
    });
    out.push({
      id: "logout",
      label: t("로그아웃"),
      group: G_PREFS,
      icon: <LogOut />,
      keywords: "logout sign out",
      run: logout,
    });
    return out;
  }, [ws, guard, targets, canRead, inShell, canvas.isError, caps.canEdit, caps.canAdmin, caps.canCreateProjects, canvas.data, me?.instance_admin, router, pathname, canSave, saving, change, guardExit, logout, qc]);

  const shown = useMemo(() => {
    if (!q.trim()) return commands.filter((c) => !c.searchOnly);
    return commands
      .map((c, i) => ({ c, i, s: scoreCommand(q, c) }))
      .filter((x) => x.s > 0)
      .sort((a, b) => b.s - a.s || a.i - b.i)
      .map((x) => x.c);
  }, [commands, q]);
  const idx = Math.min(active, Math.max(shown.length - 1, 0));

  useEffect(() => {
    list.current?.querySelector<HTMLElement>(`[data-idx="${idx}"]`)?.scrollIntoView({ block: "nearest" });
  }, [idx]);

  const choose = (c: Command | undefined) => {
    if (!c) return;
    // Close first so focus restore does not fight with the destination page.
    restore.current = null;
    onClose();
    c.run();
  };
  const onKey = (e: React.KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key === "ArrowDown" || (e.ctrlKey && e.key === "n")) {
      e.preventDefault();
      setActive((idx + 1) % Math.max(shown.length, 1));
    } else if (e.key === "ArrowUp" || (e.ctrlKey && e.key === "p")) {
      e.preventDefault();
      setActive((idx - 1 + shown.length) % Math.max(shown.length, 1));
    } else if (e.key === "Home") {
      setActive(0);
    } else if (e.key === "End") {
      setActive(shown.length - 1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      choose(shown[idx]);
    } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      onClose();
    }
  };

  // Group headers follow the (possibly re-ranked) order; a group shows once, at its first entry.
  const seen = new Set<string>();
  return (
    <div
      className="fixed inset-0 z-[65] flex animate-fade-in items-start justify-center bg-black/[.45] px-3 pt-[12vh] motion-reduce:animate-none sm:px-4 sm:pt-[18vh] dark:bg-black/80"
      onMouseDown={(e) => e.target === e.currentTarget && onClose()}
    >
      <div
        ref={dialog}
        role="dialog"
        aria-modal="true"
        aria-label={t("명령 팔레트")}
        className="w-full max-w-[559px] animate-pop-in overflow-hidden rounded-lg border border-gray-200 bg-background text-sm shadow-dialog motion-reduce:animate-none dark:border-white/5 dark:bg-secondaryBg"
      >
        <div className="relative border-b border-gray-200 px-1.5 py-1.5">
          <Search className="pointer-events-none absolute left-4 top-1/2 size-4 -translate-y-1/2 text-gray-400" aria-hidden />
          <input
            ref={input}
            value={q}
            onChange={(e) => {
              setQ(e.target.value);
              setActive(0);
            }}
            onKeyDown={onKey}
            placeholder={t("페이지, 서비스, 프로젝트 검색 또는 명령 실행…")}
            aria-label={t("명령 검색")}
            role="combobox"
            aria-expanded="true"
            aria-controls="command-list"
            aria-autocomplete="list"
            aria-activedescendant={shown[idx] ? `cmd-${shown[idx].id}` : undefined}
            spellCheck={false}
            autoComplete="off"
            className="w-full rounded-md bg-background p-3 pl-9 text-sm text-foreground outline-none placeholder:text-gray-500 focus-visible:ring-1 focus-visible:ring-pink-500"
          />
        </div>
        <div ref={list} id="command-list" role="listbox" aria-label={t("명령")} className="max-h-[min(440px,60dvh)] overflow-y-auto overflow-x-hidden py-1.5">
          {shown.length === 0 ? (
            <div className="px-3 py-8 text-center text-sm text-gray-500">{canRead && canvas.isPending ? t("검색 결과를 불러오는 중") : t("‘{query}’와 일치하는 항목이 없습니다.", { query: q })}</div>
          ) : (
            shown.map((c, i) => {
              const header = !seen.has(c.group) ? c.group : null;
              seen.add(c.group);
              return (
                <div role="presentation" key={c.id}>
                  {header && <div aria-hidden="true" className="px-5 pb-1 pt-2.5 text-xs font-medium text-gray-500">{header}</div>}
                  <button
                    type="button"
                    id={`cmd-${c.id}`}
                    role="option"
                    tabIndex={-1}
                    aria-selected={i === idx}
                    data-idx={i}
                    onMouseMove={() => i !== idx && setActive(i)}
                    onClick={() => choose(c)}
                    className={cx(
                      "mx-2 grid w-[calc(100%-1rem)] cursor-pointer grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 rounded-lg px-3 py-2.5 text-left",
                      i === idx ? "bg-gray-100 text-foreground" : "text-gray-600",
                    )}
                  >
                    <span className="flex size-4 shrink-0 items-center justify-center [&_svg]:size-4" aria-hidden>
                      {c.icon}
                    </span>
                    <span className="min-w-0 truncate">{c.label}</span>
                    <span className="flex max-w-[min(42vw,220px)] items-center gap-2 text-xs text-gray-500">
                      {c.hint && <span className="truncate">{c.hint}</span>}
                      {i === idx && <CornerDownLeft className="size-3.5" aria-hidden />}
                    </span>
                  </button>
                </div>
              );
            })
          )}
        </div>
        <div className="hidden items-center gap-4 border-t border-gray-200 px-4 py-2 text-xs text-gray-500 sm:flex dark:border-white/5">
          <span>
            <kbd className="font-sans">↑↓</kbd> {t("이동")}
          </span>
          <span>
            <kbd className="font-sans">Enter</kbd> {t("실행")}
          </span>
          <span>
            <kbd className="font-sans">Esc</kbd> {t("닫기")}
          </span>
        </div>
      </div>
    </div>
  );
}
