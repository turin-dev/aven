"use client";

import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Appearance, type Me } from "@/lib/api";
import { qk } from "@/lib/queries";
import { t } from "@/lib/i18n";
import { applyAppearance, appearanceKey, cacheAppearance, claimLegacyMode, clearLegacyMode, DEFAULT_APPEARANCE, readPageAppearance, SYSTEM_QUERY } from "@/lib/theme";
import { toast } from "@/lib/uiState";

type ThemeState = {
  appearance: Appearance;
  canSave: boolean;
  saving: boolean;
  error: unknown;
  change: (patch: Partial<Appearance>) => void;
};
type Update = { userId: string; value: Appearance; importLegacy?: boolean };

const ThemeContext = createContext<ThemeState | null>(null);

export function useTheme() {
  const theme = useContext(ThemeContext);
  if (!theme) throw new Error("Missing ThemeProvider");
  return theme;
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const client = useQueryClient();
  // Authenticated routes already fetch /auth/me. Observing the cache also works on public login/invite pages.
  const { data: me } = useQuery({ queryKey: qk.me, queryFn: api.me, enabled: false });
  const [initial] = useState(readPageAppearance);
  const importedFor = useRef<string | null>(null);
  const ownSession = me?.auth === "session" && !me.view_as;
  const canSave = ownSession && !me.mfa_setup_required;
  const { mutate, isPending, variables, error } = useMutation({
    mutationFn: ({ value, importLegacy }: Update) => api.setAppearance(value, importLegacy),
    onSuccess: async (appearance, { userId }) => {
      if (client.getQueryData<Me>(qk.me)?.id !== userId) return;
      // An older in-flight profile read must not replace the saved selection.
      await client.cancelQueries({ queryKey: qk.me, exact: true });
      client.setQueryData<Me>(qk.me, (current) => current?.id === userId ? { ...current, appearance } : current);
      clearLegacyMode(userId);
    },
    onError: (_error, update) => {
      if (!update.importLegacy && client.getQueryData<Me>(qk.me)?.id === update.userId) {
        toast(t("테마를 저장하지 못했습니다. 다시 시도하세요."), "error");
      }
    },
  });

  useLayoutEffect(() => {
    if (!me || !canSave || importedFor.current === me.id) return;
    importedFor.current = me.id;
    const mode = claimLegacyMode(me.id);
    if (!mode) return;
    if (me.appearance) clearLegacyMode(me.id);
    else mutate({ userId: me.id, value: { theme: "classic", mode }, importLegacy: true });
  }, [me, canSave, mutate]);

  const ownUpdate = canSave && variables?.userId === me?.id ? variables : undefined;
  const saving = !!ownUpdate && isPending;
  const saved = me ? me.appearance ?? DEFAULT_APPEARANCE : initial;
  const appearance = ownUpdate && (saving || (error && ownUpdate.importLegacy && !me?.appearance)) ? ownUpdate.value : saved;

  useLayoutEffect(() => {
    const apply = () => applyAppearance(appearance);
    apply();
    if (appearance.mode !== "system") return;
    const system = window.matchMedia(SYSTEM_QUERY);
    system.addEventListener("change", apply);
    return () => system.removeEventListener("change", apply);
  }, [appearance]);

  useEffect(() => {
    if (ownSession) cacheAppearance(me.id, me.appearance ?? DEFAULT_APPEARANCE);
  }, [ownSession, me?.id, me?.appearance]);

  const userId = me?.id;
  useEffect(() => {
    if (!userId) return;
    const sync = (event: StorageEvent) => {
      if (event.key === appearanceKey(userId)) void client.invalidateQueries({ queryKey: qk.me, exact: true });
    };
    window.addEventListener("storage", sync);
    return () => window.removeEventListener("storage", sync);
  }, [client, userId]);

  const change = useCallback((patch: Partial<Appearance>) => {
    if (!userId || !canSave || saving) return;
    const value = { ...appearance, ...patch };
    if (me?.appearance?.theme === value.theme && me.appearance.mode === value.mode) return;
    mutate({ userId, value });
  }, [userId, canSave, saving, appearance, me?.appearance, mutate]);

  return <ThemeContext.Provider value={{ appearance, canSave, saving, error: ownUpdate && error, change }}>{children}</ThemeContext.Provider>;
}
