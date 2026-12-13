"use client";

import { useId } from "react";
import { Check } from "lucide-react";
import type { Appearance } from "@/lib/api";
import { t } from "@/lib/i18n";
import { Card, ErrorBox, Segmented, cx } from "@/components/ui";
import { THEME_INIT_SCRIPT, type ColorMode } from "@/lib/theme";
import { useTheme } from "./ThemeProvider";

const MODES: { value: ColorMode; label: string }[] = [
  { value: "system", label: t("시스템") },
  { value: "light", label: t("라이트") },
  { value: "dark", label: t("다크") },
];

const THEMES: { value: Appearance["theme"]; label: string }[] = [
  { value: "classic", label: t("Aven 클래식") },
  { value: "railway", label: "Railway" },
];

function Preview({ theme }: { theme: Appearance["theme"] }) {
  return (
    <span aria-hidden="true" className="theme-preview" data-preview={theme}>
      <span className="theme-preview-nav"><i /><i /><i /></span>
      <span className="theme-preview-canvas"><i /><i /></span>
    </span>
  );
}

export function ThemeSettings() {
  const { appearance, change, canSave, saving, error } = useTheme();
  const name = useId();
  return (
    <>
      <Card title={t("테마")} description={t("선택한 테마와 색상 모드는 이 계정으로 로그인한 모든 기기에 적용됩니다.")}>
        <fieldset disabled={!canSave || saving} aria-busy={saving}>
          <legend className="sr-only">{t("테마")}</legend>
          <div className="grid max-w-md grid-cols-2 gap-3">
            {THEMES.map(({ value, label }) => (
              <label key={value} className="relative min-w-0 cursor-pointer">
                <input type="radio" name={name} value={value} checked={appearance.theme === value} onChange={() => change({ theme: value })} className="peer sr-only" />
                <span className="block overflow-hidden rounded-lg border border-gray-200 bg-background hover:border-gray-400 peer-checked:border-pink-600 peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-pink-600">
                  <Preview theme={value} />
                  <span className="flex min-h-10 items-center justify-between gap-2 border-t border-gray-200 px-3 py-2 text-sm font-medium">
                    {label}
                    <span aria-hidden="true" className={cx("flex size-4 shrink-0 items-center justify-center rounded-full border", appearance.theme === value ? "border-pink-500 bg-pink-500 text-white" : "border-gray-400")}>
                      {appearance.theme === value && <Check className="size-3" strokeWidth={3} />}
                    </span>
                  </span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
      </Card>
      <Card title={t("색상 모드")} description={t("시스템을 선택하면 기기의 라이트·다크 모드를 따릅니다.")}>
        <div className="flex flex-wrap items-center gap-3" aria-busy={saving}>
          <Segmented label={t("색상 모드")} value={appearance.mode} options={MODES.map((mode) => ({ ...mode, disabled: !canSave || saving }))} onChange={(mode) => change({ mode })} />
          <span role="status" className="text-xs text-gray-600">{saving && t("저장 중…")}</span>
        </div>
        <ErrorBox error={error} />
      </Card>
    </>
  );
}

/**
 * No-flash theme script for the root layout's <head>. It runs during HTML
 * parsing (full page loads); on the client it renders as text/plain so React
 * does not warn about or re-run it.
 */
export function ThemeScript() {
  return (
    <script
      type={typeof window === "undefined" ? "text/javascript" : "text/plain"}
      suppressHydrationWarning
      dangerouslySetInnerHTML={{ __html: THEME_INIT_SCRIPT }}
    />
  );
}
