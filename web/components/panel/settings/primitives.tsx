"use client";

/* Shared building blocks for the service Settings tab (layout modeled on Railway's dashboard, design spec §4.5).
   Every setting is a SettingItem so the sticky filter can show/hide it individually. Its title row (SettingHead) is the one
   every on/off setting in the dashboard uses (ToggleRow in ../../ui). */

import { Children, type ReactNode } from "react";
import { AlertTriangle, Plus } from "lucide-react";
import { t } from "@/lib/i18n";
import { Button, SettingHead, cx, type HeaderToggle } from "../../ui";

export { Hint } from "../../ui";

/**
 * One setting: section header, modeled on Railway's dashboard (`grid gap-1 mb-3`, title `text-sm font-semibold`, description `text-sm text-gray-600`).
 * `data-setting` + `data-keywords` feed the filter; the header text is matched too. A setting that is on or off passes `toggle`
 * and puts only what the switch reveals in `children`.
 */
export function SettingItem({
  label,
  description,
  children,
  badge,
  keywords,
  className,
  danger,
  id,
  toggle,
}: {
  label: string;
  description?: ReactNode;
  children?: ReactNode;
  badge?: ReactNode;
  /** Extra search terms (English aliases etc.) that are not visible in the header. */
  keywords?: string;
  className?: string;
  danger?: boolean;
  id?: string;
  toggle?: HeaderToggle;
}) {
  return (
    <div id={id} data-setting="" data-keywords={keywords} className={cx("min-w-0", className)}>
      <SettingHead
        label={label}
        description={description}
        toggle={toggle}
        danger={danger}
        gap={Children.toArray(children).length > 0}
        title={
          <h3 className={cx("flex cursor-default items-center gap-2 text-sm font-semibold", danger ? "text-red-500" : "text-foreground")}>
            {label}
            {badge}
          </h3>
        }
      />
      {children}
    </div>
  );
}

/** Pink dot next to a setting label while it has an unapplied (staged) change. */
export function Changed({ on }: { on: boolean }) {
  return on ? <span className="size-1.5 shrink-0 rounded-full bg-pink-600" title={t("적용하지 않은 변경")} aria-label={t("적용하지 않은 변경")} /> : null;
}

export const CARD = "px-4 py-2 bg-secondaryBg dark:bg-[#201F2D] border border-gray-100 rounded-md shadow-sm";

export function AddButton({ children, onClick, disabled }: { children: ReactNode; onClick: () => void; disabled?: boolean }) {
  return (
    <Button variant="outline" onClick={onClick} disabled={disabled} className="w-max">
      <span className="text-gray-500">
        <Plus />
      </span>
      <span className="inline-block min-w-0">{children}</span>
    </Button>
  );
}

export function WarnBanner({ title, children, className }: { title: ReactNode; children?: ReactNode; className?: string }) {
  return (
    <div data-setting-note="" role="note" className={cx("relative flex items-center gap-3 rounded-md bg-warn-surface p-3 text-sm text-warn", className)}>
      <span className="icon-container icon-md mr-3 shrink-0 text-warn">
        <AlertTriangle className="size-5" />
      </span>
      <div className="grid gap-1">
        <p className="font-semibold">{title}</p>
        {children && <p>{children}</p>}
      </div>
    </div>
  );
}

export function PrimaryNotice({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cx("relative flex items-center gap-3 rounded-md bg-primary-surface p-3 text-sm text-primary", className)}>{children}</div>;
}

/**
 * Settings controls are 34px tall so an Input and an inline Button (Aven md = Railway sm, 34px) line up.
 * `Input size="sm"` + FIELD gives Railway's sm input height with the md horizontal padding.
 */
export const FIELD = "px-3";
