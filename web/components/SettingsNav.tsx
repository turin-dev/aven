"use client";

import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { ChevronDown, List, Search, X } from "lucide-react";
import { cx } from "@/components/ui";
import { t } from "@/lib/i18n";
import { useLeaveGuard } from "@/lib/leaveGuard";

export type NavItem<T extends string> = { id: T; label: string; icon: ReactNode; danger?: boolean };
export type NavGroup<T extends string> = { label: string | null; items: NavItem<T>[] };
export type SearchEntry<T extends string> = { section: T; title: string; keywords?: string };
type Destination<T extends string> = { section: T; title?: string };
type SearchResult<T extends string> = Destination<T> & { label: string; context: string | null };

const normalize = (text: string) => text.normalize("NFC").toLocaleLowerCase().trim().replace(/\s+/g, " ");
const modalSelector = 'dialog[open], [aria-modal="true"][role="dialog"], [aria-modal="true"][role="alertdialog"]';

function findResults<T extends string>(groups: NavGroup<T>[], index: SearchEntry<T>[], query: string) {
  if (!query) return [];
  const words = query.split(" ");
  const matches = (text: string) => {
    const normalized = normalize(text);
    return words.every((word) => normalized.includes(word));
  };
  const results: SearchResult<T>[] = [];
  for (const group of groups) {
    for (const item of group.items) {
      const sectionText = [group.label, item.label, item.id].join(" ");
      const sectionMatches = matches(sectionText);
      if (sectionMatches) results.push({ section: item.id, label: item.label, context: group.label });
      for (const entry of index) {
        if (entry.section !== item.id || (sectionMatches && entry.title === item.label)) continue;
        if (matches([sectionText, entry.title, entry.keywords].join(" "))) {
          results.push({ section: item.id, title: entry.title, label: entry.title, context: entry.title === item.label ? group.label : item.label });
        }
      }
    }
  }
  // A specific card name should win over incidental matches in other sections' keywords.
  return results.sort((a, b) => Number(normalize(b.label) === query) - Number(normalize(a.label) === query));
}

/** Cards can render after their section's query resolves. Non-heading targets can supply data-settings-target. */
export function focusHeading(root: HTMLElement | null, title: string) {
  if (!root) return false;
  const needle = normalize(title);
  if (!needle) return false;
  const targets = [...root.querySelectorAll<HTMLElement>("[data-settings-target], h1, h2, h3, h4")]
    .filter((el) => el.getBoundingClientRect().height > 0);
  const name = (el: HTMLElement) => normalize(el.dataset["settingsTarget"] ?? el.textContent ?? "");
  const target = targets.find((el) => name(el) === needle) ?? targets.find((el) => name(el).includes(needle));
  if (!target) return false;
  target.tabIndex = -1;
  target.focus({ preventScroll: true });
  target.scrollIntoView({ block: "start" });
  return true;
}

export function SettingsNav<T extends string>({
  groups, index, label, value, onChange, children, searchLabel = t("설정 검색"),
}: {
  groups: NavGroup<T>[];
  index: SearchEntry<T>[];
  label: string;
  value: T;
  /** A card result also supplies its title. The caller controls when a guarded change takes effect. */
  onChange: (id: T, title?: string) => void;
  children: ReactNode;
  searchLabel?: string;
}) {
  const [expanded, setExpanded] = useState(false);
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const [requested, setRequested] = useState<Destination<T> | null>(null);
  const navRef = useRef<HTMLElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLElement>(null);
  const panelId = useId();
  const listId = useId();
  const activeItem = groups.flatMap((group) => group.items).find((item) => item.id === value);
  const needle = normalize(query);
  const results = useMemo(() => findResults(groups, index, needle), [groups, index, needle]);
  const active = Math.min(activeIndex, results.length - 1);
  const optionId = active >= 0 ? listId + "-" + active : undefined;

  function search(text: string) {
    setQuery(text);
    setActiveIndex(0);
  }

  const { guard } = useLeaveGuard();
  function choose(destination: Destination<T>) {
    const navigate = () => {
      setRequested(destination);
      onChange(destination.section, destination.title);
    };
    if (destination.section === value) navigate();
    else guard(navigate);
  }

  // Only close the picker and move focus after the caller has actually switched sections.
  useEffect(() => {
    const root = contentRef.current;
    if (!requested || requested.section !== value || !root) return;
    setExpanded(false);
    setQuery("");
    setActiveIndex(0);
    let observer: MutationObserver | undefined;
    const finish = () => setRequested(null);
    const frame = requestAnimationFrame(() => {
      const title = requested.title;
      if (title && focusHeading(root, title)) return finish();
      const heading = title ? null : root.querySelector<HTMLElement>("h1, h2, h3");
      if (heading) heading.tabIndex = -1;
      (heading ?? root).focus({ preventScroll: true });
      root.scrollIntoView({ block: "start" });
      if (!title) return finish();
      // Keep the section usable while loading and stop following the result as soon as the user moves on.
      root.addEventListener("blur", finish, { once: true });
      observer = new MutationObserver(() => {
        if (focusHeading(root, title)) finish();
      });
      observer.observe(root, { childList: true, characterData: true, subtree: true });
    });
    return () => {
      cancelAnimationFrame(frame);
      observer?.disconnect();
      root.removeEventListener("blur", finish);
    };
  }, [requested, value]);

  useEffect(() => {
    let frame = 0;
    const shortcut = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.defaultPrevented || event.isComposing || event.ctrlKey || event.metaKey || event.altKey) return;
      const target = event.target;
      if (target instanceof HTMLElement && (target.isContentEditable || target.closest('input, textarea, select, [role="textbox"], [role="combobox"]'))) return;
      if (document.querySelector(modalSelector)) return;
      event.preventDefault();
      if (inputRef.current?.getClientRects().length) inputRef.current.focus();
      else {
        setExpanded(true);
        frame = requestAnimationFrame(() => inputRef.current?.focus());
      }
    };
    window.addEventListener("keydown", shortcut);
    return () => {
      window.removeEventListener("keydown", shortcut);
      cancelAnimationFrame(frame);
    };
  }, []);

  useEffect(() => {
    if (!expanded) return;
    const dismiss = (event: PointerEvent) => {
      if (!(event.target instanceof Element) || navRef.current?.contains(event.target) || event.target.closest(modalSelector)) return;
      setExpanded(false);
      setQuery("");
    };
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, [expanded]);

  // The shell owns the scrollport. Its header, notices and a page header can all affect the available height.
  useEffect(() => {
    const nav = navRef.current;
    const frame = nav?.closest("[data-page-scroll]");
    if (!nav || !frame) return;
    const fit = () => {
      const height = frame.getBoundingClientRect().bottom - nav.getBoundingClientRect().top;
      nav.style.setProperty("--settings-nav-height", Math.max(112, Math.floor(height)) + "px");
    };
    const observer = new ResizeObserver(fit);
    observer.observe(frame);
    frame.addEventListener("scroll", fit, { passive: true });
    fit();
    return () => {
      frame.removeEventListener("scroll", fit);
      observer.disconnect();
    };
  }, []);

  // Reveal an offscreen selection in the list without scrolling the form on direct links or arrow keys.
  useEffect(() => {
    const list = listRef.current;
    if (!list || !list.clientHeight) return;
    const option = optionId ? document.getElementById(optionId) : list.querySelector('[aria-current="page"]');
    if (!option) return;
    const bounds = list.getBoundingClientRect();
    const row = option.getBoundingClientRect();
    if (row.top < bounds.top) list.scrollTop += row.top - bounds.top;
    else if (row.bottom > bounds.bottom) list.scrollTop += row.bottom - bounds.bottom;
  }, [optionId, needle, value, expanded]);

  return (
    <div className="settings-frame min-w-0 w-full flex-1 lg:grid lg:grid-cols-[212px_minmax(0,1fr)]">
      <nav
        ref={navRef}
        aria-label={label}
        onBlur={(event) => {
          const next = event.relatedTarget;
          if (!(next instanceof Element) || event.currentTarget.contains(next) || next.closest(modalSelector)) return;
          setExpanded(false);
          search("");
        }}
        onKeyDown={(event) => {
          if (event.key !== "Escape" || event.defaultPrevented || event.nativeEvent.isComposing) return;
          if (query) {
            search("");
            inputRef.current?.focus();
          } else if (expanded) {
            setExpanded(false);
            triggerRef.current?.focus();
          } else return;
          event.preventDefault();
          event.stopPropagation();
        }}
        className="sticky top-0 z-10 min-w-0 self-start border-b border-border bg-background px-4 pb-2 pt-[var(--settings-nav-top,0.5rem)] dark:bg-secondaryBg lg:flex lg:max-h-[var(--settings-nav-height,calc(100dvh-5rem))] lg:flex-col lg:border-0 lg:bg-transparent lg:px-2.5 lg:py-5"
      >
        <button type="button" onClick={() => contentRef.current?.focus()} className="sr-only z-10 rounded-md bg-background text-sm text-foreground focus:not-sr-only focus:absolute focus:p-2">
          {t("섹션 내용으로 건너뛰기")}
        </button>
        <button
          type="button" ref={triggerRef} aria-expanded={expanded} aria-controls={panelId}
          onClick={() => { setExpanded(!expanded); search(""); }}
          className="flex min-h-11 w-full items-center gap-2 rounded-md border border-border px-3 text-left text-sm hover:bg-gray-50 lg:hidden"
        >
          <List className="size-4 shrink-0 text-muted" aria-hidden />
          <span className="text-muted">{t("섹션")}</span>
          <span className="min-w-0 flex-1 truncate border-l border-border pl-2 font-semibold">{activeItem?.label}</span>
          <ChevronDown className={cx("size-4 shrink-0 text-muted", expanded && "rotate-180")} aria-hidden />
        </button>
        <div id={panelId} className={cx("mt-2 max-h-[min(52dvh,28rem)] min-h-0 flex-col lg:mt-0 lg:flex lg:max-h-none", expanded ? "flex" : "hidden")}>
          <div className="relative mx-1 shrink-0">
            <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-dim" aria-hidden />
            <input
              ref={inputRef} type="search" role="combobox" aria-label={searchLabel} placeholder={searchLabel}
              aria-autocomplete="list" aria-expanded={!!needle} aria-controls={needle ? listId : undefined} aria-activedescendant={optionId}
              value={query} onChange={(event) => search(event.target.value)}
              onKeyDown={(event) => {
                if (!results.length || event.nativeEvent.isComposing) return;
                if (event.key === "ArrowDown") setActiveIndex(Math.min(active + 1, results.length - 1));
                else if (event.key === "ArrowUp") setActiveIndex(Math.max(active - 1, 0));
                else if (event.key === "Enter" && results[active]) choose(results[active]);
                else return;
                event.preventDefault();
              }}
              className="h-9 w-full rounded-md border border-border bg-background pl-9 pr-9 text-sm text-foreground placeholder:text-muted hover:border-border-hover focus-visible:outline-2 focus-visible:outline-accent [&::-webkit-search-cancel-button]:hidden"
            />
            {query ? (
              <button type="button" aria-label={t("검색어 지우기")} onClick={() => { search(""); inputRef.current?.focus(); }} className="absolute inset-y-0 right-0 flex w-9 items-center justify-center rounded-md text-muted hover:text-foreground">
                <X className="size-4" aria-hidden />
              </button>
            ) : (
              <kbd aria-hidden className="pointer-events-none absolute right-2.5 top-1/2 hidden -translate-y-1/2 rounded border border-border px-1.5 font-mono text-xs text-dim lg:block">/</kbd>
            )}
          </div>
          <div ref={listRef} className="mt-2 min-h-0 overflow-y-auto overscroll-contain p-1">
            {needle ? (
              <>
                <p role="status" className="mb-1 px-2 py-1 text-xs text-muted">
                  {results.length ? t("검색 결과 {count}개", { count: results.length }) : t("일치하는 설정이 없습니다")}
                </p>
                <ul id={listId} role="listbox" aria-label={t("검색 결과")}>
                  {results.map((result, i) => (
                    <li
                      key={result.section + ":" + (result.title ?? "")} id={listId + "-" + i} role="option" aria-selected={i === active}
                      onMouseDown={(event) => event.preventDefault()} onMouseEnter={() => setActiveIndex(i)} onClick={() => choose(result)}
                      className={cx("cursor-pointer rounded-md px-2.5 py-2 text-sm", i === active && "bg-gray-100")}
                    >
                      <span className="block break-words font-medium">{result.label}</span>
                      {result.context && <span className="block break-words text-xs text-muted">{result.context}</span>}
                    </li>
                  ))}
                </ul>
              </>
            ) : groups.map((group, i) => (
              <div key={group.label ?? i} role="group" aria-label={group.label ?? undefined} className={cx(i > 0 && "mt-3", !group.label && i > 0 && "border-t border-border pt-2")}>
                {group.label && <div className="mb-1 px-2.5 text-xs font-semibold text-muted">{group.label}</div>}
                {group.items.map((item) => (
                  <button
                    key={item.id} type="button" onClick={() => choose({ section: item.id })} aria-current={value === item.id ? "page" : undefined}
                    className={cx(
                      "flex min-h-10 w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-1.5 text-left text-[13px] leading-snug hover:bg-gray-100 focus-visible:outline-2 focus-visible:outline-accent lg:min-h-8",
                      value === item.id ? "bg-pink-50 font-semibold text-pink-700" : "text-muted",
                      item.danger && "text-danger",
                    )}
                  >
                    <span aria-hidden className={cx("shrink-0 [&_svg]:size-4", value === item.id && !item.danger && "text-pink-600")}>{item.icon}</span>
                    <span className="min-w-0 break-words">{item.label}</span>
                  </button>
                ))}
              </div>
            ))}
          </div>
        </div>
      </nav>
      <section
        ref={contentRef} tabIndex={-1} aria-label={activeItem?.label ?? label}
        className="settings-content min-w-0 scroll-mt-20 px-4 pb-14 pt-5 outline-none sm:px-6 lg:scroll-mt-0 lg:border-l lg:border-border lg:px-8 lg:pt-7 xl:px-10 [&_:is(h1,h2,h3,h4,[data-settings-target])]:scroll-mt-20 lg:[&_:is(h1,h2,h3,h4,[data-settings-target])]:scroll-mt-5 max-sm:[&_section>div:first-child.flex>div.flex-1]:basis-full"
      >
        {children}
      </section>
    </div>
  );
}
