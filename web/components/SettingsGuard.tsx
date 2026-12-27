"use client";

// The console shell outlives each settings route. Register dirty forms there
// so both section switches and rail links can ask before discarding edits.

import { createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, type ReactNode } from "react";
import { useConfirm } from "./ui";
import { t } from "@/lib/i18n";
import { LeaveContext } from "@/lib/leaveGuard";

type Registry = {
  set: (id: string, dirty: boolean) => void;
  leavingDocument: () => boolean;
};

const Ctx = createContext<Registry | null>(null);

export function useUnsavedGuard(dirty: boolean) {
  const reg = useContext(Ctx);
  const id = useId();
  useEffect(() => {
    reg?.set(id, dirty);
    return () => reg?.set(id, false);
  }, [reg, id, dirty]);
  useEffect(() => {
    if (!dirty) return;
    const h = (e: BeforeUnloadEvent) => {
      if (reg?.leavingDocument()) return;
      e.preventDefault();
      // Older browsers need returnValue set to show the prompt.
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", h);
    return () => window.removeEventListener("beforeunload", h);
  }, [dirty, reg]);
}

export function UnsavedChangesProvider({ children }: { children: ReactNode }) {
  const dirty = useRef(new Set<string>());
  const leaving = useRef(false);
  const { confirm, node } = useConfirm();
  const reg = useMemo<Registry>(
    () => ({
      leavingDocument: () => leaving.current,
      set: (id, d) => {
        if (d) dirty.current.add(id);
        else dirty.current.delete(id);
      },
    }),
    [],
  );
  const guard = useCallback(
    (run: () => void) => {
      if (dirty.current.size === 0) return run();
      confirm({
        title: t("저장하지 않은 변경 사항"),
        message: t("이 화면에 저장하지 않은 변경 사항이 있습니다. 나가면 변경 사항이 사라집니다."),
        confirmLabel: t("저장하지 않고 나가기"),
        danger: true,
        // The registry is cleared by form cleanup. A cancelled navigation
        // or a link to the current page must not disarm the next warning.
        run,
      });
    },
    [confirm],
  );
  useEffect(() => {
    // A same-document history traversal bypasses Link and beforeunload. Only
    // intercept cancellable traversals and replay the exact entry after consent.
    // The info token avoids recursion without adding a fake history entry.
    const nav = window.navigation;
    if (!nav?.traverseTo) return;
    const accepted = {};
    function onNavigate(event: NavigateEvent) {
      if (event.navigationType !== "traverse" || event.info === accepted ||
        !event.cancelable || event.defaultPrevented || event.hashChange ||
        !event.destination.sameDocument || !event.destination.key ||
        dirty.current.size === 0 || event.destination.url === location.href) return;
      event.preventDefault();
      const key = event.destination.key;
      guard(() => {
        // The destination may have been discarded while the prompt was open.
        if (nav.entries().some(entry => entry.key === key)) {
          void nav.traverseTo(key, { info: accepted }).finished?.catch(() => {});
        }
      });
    }
    nav.addEventListener("navigate", onNavigate);
    return () => nav.removeEventListener("navigate", onNavigate);
  }, [guard]);

  const guardExit = useCallback((run: () => void, prepare?: () => Promise<boolean>) => guard(async () => {
    // Sign-out and locale changes leave this document. Confirm before the API
    // call or reload, then let the approved exit pass the native unload prompt.
    if (prepare && !await prepare()) return;
    leaving.current = true;
    run();
  }), [guard]);
  const value = useMemo(() => ({
    guard, guardExit, hasChanges: () => dirty.current.size > 0,
  }), [guard, guardExit]);
  return (
    <LeaveContext.Provider value={value}>
      <Ctx.Provider value={reg}>{children}</Ctx.Provider>
      {node}
    </LeaveContext.Provider>
  );
}
