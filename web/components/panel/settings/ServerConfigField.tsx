import { useState } from "react";
import { KeyRound, LockKeyhole, Undo2 } from "lucide-react";
import type { ServerConfigEntry } from "@/lib/api";
import { t } from "@/lib/i18n";
import { Button, Input, Select, Toggle, cx } from "@/components/ui";
import { fileValue, flagEnabled, flagValue, validKey } from "./serverConfigDraft";
import type { ConfigFieldSpec } from "./serverConfigFields";
import styles from "./ServerConfig.module.css";

type Props = {
  entry: ServerConfigEntry;
  field: ConfigFieldSpec;
  id: string;
  form: string;
  keywords: string;
  rawName?: boolean;
  draft: string | null | undefined;
  error?: string | undefined;
  canWrite: boolean;
  saving: boolean;
  onChange: (value: string | null) => void;
  onUndo: () => void;
};

const actionClass =
  "inline-flex min-h-6 items-center gap-1 rounded px-1 text-xs text-gray-600 hover:text-foreground focus-visible:outline-2 focus-visible:outline-pink-500 disabled:opacity-50";

export function ServerConfigField({ entry, field, id, form, keywords, rawName, draft, error, canWrite, saving, onChange, onUndo }: Props) {
  const [editSecret, setEditSecret] = useState(false);
  const [customInterval, setCustomInterval] = useState(false);
  const value = draft === undefined ? fileValue(entry) : draft;
  const editable = canWrite && !entry.fixed && validKey(entry.name);
  const describedBy = [field.hint && id + "-hint", error && id + "-error"].filter(Boolean).join(" ") || undefined;
  const dirty = draft !== undefined;
  const control = () => {
    if (entry.fixed || !validKey(entry.name)) {
      return (
        <output id={id} tabIndex={-1} className="block break-all text-sm text-gray-600">
          {entry.set ? (entry.secret ? "••••••••" : value || t("빈 문자열")) : t("설정 안 됨")}
        </output>
      );
    }
    if (entry.secret) {
      if (editable && (editSecret || typeof draft === "string")) {
        return (
          <Input
            id={id}
            size="sm"
            form={form}
            type="password"
            autoComplete="new-password"
            autoFocus={editSecret}
            value={draft ?? ""}
            aria-describedby={describedBy}
            invalid={!!error}
            placeholder={t("새 비밀값 입력")}
            onBlur={() => setEditSecret(false)}
            onChange={(e) => (e.target.value ? onChange(e.target.value) : onUndo())}
          />
        );
      }
      const configured = draft !== null && entry.set;
      return (
        <div className="flex min-h-[34px] flex-wrap items-center gap-3">
          <output id={editable ? undefined : id} className="inline-flex items-center gap-2 text-sm text-gray-600">
            <KeyRound className="size-3.5" aria-hidden />
            {configured ? (
              <>
                <span aria-hidden>••••••••</span>
                <span className="sr-only">{t("비밀값이 설정되어 있습니다.")}</span>
              </>
            ) : (
              t("설정 안 됨")
            )}
          </output>
          {editable && (
            <Button
              id={id}
              variant="outline"
              size="sm"
              aria-label={t("{label} 입력", { label: field.label })}
              aria-describedby={describedBy}
              onClick={() => setEditSecret(true)}
            >
              {configured ? t("값 교체") : t("값 입력")}
            </Button>
          )}
        </div>
      );
    }
    if (field.flag) {
      const checked = flagEnabled(field.flag, value);
      return (
        <div className="flex min-h-[34px] items-center gap-2.5">
          <Toggle
            id={id}
            label={field.label}
            checked={checked}
            disabled={!editable}
            onChange={(enabled) => onChange(flagValue(entry, field.flag, enabled))}
          />
          <span className="text-sm text-gray-600" aria-hidden>
            {checked ? t("켜짐") : t("꺼짐")}
          </span>
        </div>
      );
    }
    if (field.choices) {
      const unmatched = value !== null && !field.choices.some(([v]) => v === value);
      const custom = field.customInterval && (customInterval || (unmatched && value !== ""));
      const selected = value === null ? "default" : "value:" + value;
      return (
        <div className="grid gap-2">
          <Select
            id={id}
            size="sm"
            value={custom ? "custom" : selected}
            disabled={!editable}
            aria-label={field.label}
            aria-describedby={describedBy}
            aria-invalid={!!error || undefined}
            onChange={(e) => {
              const option = e.target.value;
              setCustomInterval(option === "custom");
              if (option !== "custom") onChange(option === "default" ? null : option.slice(6));
            }}
          >
            <option value="default">{field.defaultLabel ?? t("기본값 사용")}</option>
            {field.choices.map(([v, label]) => (
              <option key={v} value={"value:" + v}>
                {label}
              </option>
            ))}
            {unmatched && !custom && (
              <option value={selected}>{value === "" ? t("빈 문자열") : t("기존 값 ({value})", { value: value! })}</option>
            )}
            {field.customInterval && <option value="custom">{t("사용자 지정")}</option>}
          </Select>
          {custom && (
            <Input
              size="sm"
              form={form}
              value={value ?? ""}
              readOnly={!editable}
              autoComplete="off"
              placeholder="2h30m"
              aria-label={t("사용자 지정 확인 주기")}
              aria-describedby={describedBy}
              invalid={!!error}
              autoFocus={customInterval && editable}
              onBlur={() => setCustomInterval(false)}
              onChange={(e) => onChange(e.target.value)}
            />
          )}
        </div>
      );
    }
    return (
      <Input
        id={id}
        size="sm"
        className="px-3"
        form={form}
        value={value ?? ""}
        readOnly={!editable}
        inputMode={field.inputMode}
        autoComplete="off"
        placeholder={value === "" ? t("빈 문자열") : (field.placeholder ?? t("설정 안 됨"))}
        aria-describedby={describedBy}
        invalid={!!error}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  };

  const canUnset = editable && !field.choices && entry.set && draft !== null && entry.name !== "AVEN_ADMIN_PASSWORD";
  return (
    <div
      data-setting=""
      data-keywords={[entry.name, entry.name.replace(/^AVEN_/, "").replaceAll("_", " "), field.aliases, keywords].join(" ")}
      className={cx(styles["field"], "min-w-0 px-4 py-4 @min-[30rem]:px-5")}
    >
      <div data-setting-head="" className={cx(styles["description"], "grid min-w-0 gap-1")}>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          {entry.fixed && <LockKeyhole aria-hidden className="size-3.5 text-gray-500" />}
          <label
            htmlFor={id}
            title={entry.name}
            className={cx("break-words text-sm font-semibold", field.label === entry.name && "break-all font-mono")}
          >
            {field.label}
          </label>
          {dirty && <span className="text-xs font-medium text-pink-600">{draft === null ? t("저장 시 해제") : t("저장 전")}</span>}
          {entry.pending && <span className="text-xs font-medium text-gray-600">{t("재배포 대기")}</span>}
        </div>
        {field.hint && (
          <p id={id + "-hint"} className="text-sm leading-5 text-gray-600">
            {field.hint}
          </p>
        )}
        {field.label !== entry.name && <code className={cx("break-all text-xs text-gray-500", !rawName && styles["rawName"])}>{entry.name}</code>}
      </div>
      <div className={cx(styles["control"], "min-w-0")}>
        {control()}
        {error && (
          <p id={id + "-error"} className="mt-1 text-xs text-red-600">
            {error}
          </p>
        )}
      </div>
      {(canUnset || dirty) && (
        <div className={cx(styles["actions"], "flex max-w-28 flex-wrap justify-end gap-x-2 @min-[30rem]:max-w-none")}>
          {dirty && (
            <button
              type="button"
              className={actionClass}
              disabled={saving}
              aria-label={t("{label} 변경 되돌리기", { label: field.label })}
              onClick={() => {
                setEditSecret(false);
                setCustomInterval(false);
                onUndo();
              }}
            >
              <Undo2 className="size-3" aria-hidden />
              {t("되돌리기")}
            </button>
          )}
          {canUnset && (
            <button
              type="button"
              className={actionClass}
              aria-label={t("{label} 설정 해제", { label: field.label })}
              onClick={() => {
                setEditSecret(false);
                onChange(null);
              }}
            >
              {t("설정 해제")}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
