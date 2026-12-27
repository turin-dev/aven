"use client";

import { useCallback } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { signOutWithInboxPaused } from "./useInboxStream";
import { toast } from "./uiState";
import { t } from "./i18n";
import { useLeaveGuard } from "./leaveGuard";

// Ask before invalidating the session. Cancelling a browser prompt after
// sign-out would leave the user with a draft they can no longer save.
export function useLogout() {
  const qc = useQueryClient();
  const { guardExit } = useLeaveGuard();
  return useCallback(() => guardExit(() => {
    qc.clear();
    window.location.replace("/login/");
  }, async () => {
    try {
      return await signOutWithInboxPaused();
    } catch {
      toast(t("로그아웃을 확인할 수 없습니다. 다시 시도하세요."), "error");
      return false;
    }
  }), [guardExit, qc]);
}
