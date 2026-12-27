"use client";

import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { FileText, LockKeyhole, Plus } from "lucide-react";
import { ReleaseChannelSettings } from "@/components/SelfService";
import { Button, ErrorBox, Input, cx, errorMessage, useConfirm } from "@/components/ui";
import { api, type CanvasService, type ServerConfig, type ServerConfigEntry } from "@/lib/api";
import { t } from "@/lib/i18n";
import { qk } from "@/lib/queries";
import { toast } from "@/lib/uiState";
import { ServerConfigField } from "./ServerConfigField";
import { afterConfigSave, configError, configPatch, customEntry, editConfig, validKey, type ConfigDraft } from "./serverConfigDraft";
import { configCategories, fixedLabels, knownFields, type ConfigCategory, type ConfigFieldSpec } from "./serverConfigFields";
import styles from "./ServerConfig.module.css";

const card = "min-w-0 divide-y divide-gray-100 overflow-hidden rounded-lg border border-gray-200 bg-background";
const groupTitle = "mb-2 text-sm font-semibold text-gray-600";

export function ServerConfigSettings({ svc, env, canEdit }: { svc: CanvasService; env: { id: string }; canEdit: boolean }) {
  const qc = useQueryClient();
  const query = useQuery({ queryKey: qk.serverConfig, queryFn: api.serverConfig });
  const cfg = query.data;
  const canWrite = canEdit && cfg?.writable === true;
  const [category, setCategory] = useState<ConfigCategory>("general");
  const [draft, setDraft] = useState<ConfigDraft>(() => new Map());
  const [busy, setBusy] = useState<"save" | "deploy" | null>(null);
  const sending = useRef<ConfigDraft | null>(null);
  const { confirm, node } = useConfirm();
  const id = useId();
  const form = id + "-save";
  const fieldId = (name: string) => id + "-field-" + name;
  const entries = new Map(cfg?.entries.map((entry) => [entry.name, entry]));
  const errors = new Map<string, string>();
  for (const [name, value] of draft) {
    const entry = entries.get(name) ?? customEntry(name);
    entries.set(name, entry);
    const error = configError(entry, value);
    if (error) errors.set(name, error);
  }
  const custom = Array.from(entries.values()).filter((entry) => !entry.fixed && !knownFields.has(entry.name));
  const fixed = Array.from(entries.values()).filter((entry) => entry.fixed);
  const changes = draft.size;
  const pending = cfg?.pending ?? 0;

  useEffect(() => {
    if (!changes) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [changes]);

  function stage(entry: ServerConfigEntry, value: string | null) {
    if (!canWrite || entry.fixed || !validKey(entry.name)) return;
    const submitted = sending.current;
    setDraft((current) => editConfig(current, entry, value, submitted));
  }

  function openField(entry: ServerConfigEntry) {
    setCategory(entry.fixed ? "advanced" : (knownFields.get(entry.name)?.category.id ?? "advanced"));
    requestAnimationFrame(() => document.getElementById(fieldId(entry.name))?.focus());
  }

  async function save(deploy: boolean) {
    const latest = qc.getQueryData<ServerConfig>(qk.serverConfig);
    if (sending.current || !canEdit || !latest || errors.size) return;
    if (changes ? !latest.writable : !deploy || !latest.pending) return;
    const submitted = draft;
    sending.current = submitted;
    setBusy(deploy ? "deploy" : "save");
    let saved = false;
    try {
      if (submitted.size) {
        const result = await api.updateServerConfig(configPatch(submitted));
        await qc.cancelQueries({ queryKey: qk.serverConfig, exact: true });
        qc.setQueryData(qk.serverConfig, result);
        setDraft((current) => afterConfigSave(current, submitted));
        sending.current = new Map();
        saved = true;
      }
      if (deploy) {
        const current = svc.instance.current_deployment_id;
        if (current) await api.redeploy(current);
        else await api.deploy(svc.id, env.id);
        void qc.invalidateQueries({ queryKey: qk.deployments(svc.id, env.id) });
        void qc.invalidateQueries({ queryKey: qk.canvas(env.id) });
        toast(t("서버 설정을 적용하는 배포를 시작했습니다."));
      } else {
        toast(t("서버 설정을 저장했습니다. aven-server를 다시 배포하면 적용됩니다."));
      }
    } catch (error) {
      const reason = errorMessage(error);
      toast(saved ? t("설정은 저장했지만 배포를 시작하지 못했습니다. {reason}", { reason }) : reason, "error");
    } finally {
      sending.current = null;
      setBusy(null);
    }
  }

  function askDeploy() {
    confirm({
      title: changes ? t("저장하고 aven-server 다시 배포") : t("aven-server 다시 배포"),
      confirmLabel: changes ? t("저장하고 배포") : t("지금 배포해 적용"),
      message: (
        <div className="space-y-2">
          <p>
            {svc.instance.current_deployment_id
              ? t("현재 배포의 이미지를 새 서버 설정으로 다시 시작합니다.")
              : t("첫 배포에는 선택한 릴리스 채널의 릴리스가 사용됩니다.")}
          </p>
          <p>{t("서버가 교체되는 동안 대시보드와 API 연결이 잠시 끊깁니다.")}</p>
          {changes > 0 && (
            <p className="break-words text-sm text-foreground">
              {Array.from(draft.keys(), (key) => knownFields.get(key)?.field.label ?? key).join(", ")}
            </p>
          )}
        </div>
      ),
      run: () => save(true),
    });
  }

  function renderField(entry: ServerConfigEntry, field: ConfigFieldSpec, keywords: string, rawName = false) {
    return (
      <ServerConfigField
        key={entry.name}
        entry={entry}
        field={field}
        id={fieldId(entry.name)}
        form={form}
        keywords={keywords}
        rawName={rawName}
        canWrite={canWrite}
        saving={!!busy}
        draft={draft.get(entry.name)}
        error={errors.get(entry.name)}
        onChange={(value) => stage(entry, value)}
        onUndo={() => {
          setDraft((current) => {
            const next = new Map(current);
            next.delete(entry.name);
            return next;
          });
        }}
      />
    );
  }

  return (
    <div className="@container min-w-0">
      {cfg && (
        <nav
          data-setting-note=""
          aria-label={t("서버 설정 분류")}
          className={cx(
            styles["navigation"],
            "mb-4 grid grid-cols-3 gap-1 rounded-lg border border-gray-200 bg-gray-50 p-1 @min-[32rem]:grid-cols-6 dark:bg-secondaryBg",
          )}
        >
          {configCategories.map(({ id: key, label }) => (
            <a
              key={key}
              href={"#" + id + key}
              aria-controls={id + key}
              aria-disabled={false}
              aria-current={category === key ? "location" : undefined}
              onClick={(e) => {
                e.preventDefault();
                setCategory(key);
              }}
              className={cx(
                "rounded-md border px-1.5 py-1.5 text-center text-sm font-medium focus-visible:outline-2 focus-visible:outline-pink-500",
                category === key
                  ? "border-gray-200 bg-background text-foreground shadow-sm"
                  : "border-transparent text-gray-600 hover:bg-gray-100 hover:text-foreground",
              )}
            >
              {label}
            </a>
          ))}
        </nav>
      )}

      {query.error && <ErrorBox error={query.error} className="mb-3" />}
      {cfg && !cfg.writable && (
        <p role="note" className="mb-3 flex items-start gap-2 rounded-md bg-warn-surface p-3 text-sm text-warn">
          <LockKeyhole aria-hidden className="mt-0.5 size-4 shrink-0" />
          {t("서버 설정 파일이 읽기 전용입니다. 파일을 변경하려면 aven-server에 쓰기 권한이 필요합니다.")}
        </p>
      )}
      {!cfg && query.isPending && (
        <p role="status" className="mb-3 text-sm text-gray-600">
          {t("서버 설정을 불러오는 중…")}
        </p>
      )}

      {configCategories.map(({ id: key, label, aliases, groups }) => {
        const advanced = key === "advanced";
        const keywords = label + " " + aliases;
        return (
          <section
            key={key}
            id={id + key}
            aria-label={label}
            data-current={(cfg ? category : "general") === key}
            className={cx(styles["category"], "min-w-0")}
          >
            <h3 className={cx(styles["searchHeading"], "mt-3 text-base font-semibold")}>{label}</h3>
            {advanced && cfg && (
              <>
                <div
                  data-setting=""
                  data-keywords={keywords + " env file path " + cfg.file}
                  className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-600"
                >
                  <FileText aria-hidden className="size-4" />
                  <span data-setting-head="">{t("설정 파일")}</span>
                  <code className="min-w-0 break-all">{cfg.file}</code>
                </div>
                <div className={styles["fieldGroup"]}>
                  {canWrite && <NewConfigKey entries={entries} onAdd={stage} onOpen={openField} />}
                  {custom.length > 0 && (
                    <div className={card}>
                      {custom.map((entry) => renderField(entry, { label: entry.name }, keywords + " custom " + t("사용자 지정 설정"), true))}
                    </div>
                  )}
                </div>
              </>
            )}
            {groups.map((group, index) => (
              <div key={group.title ?? index} className={styles["fieldGroup"]}>
                {group.title && <h4 className={groupTitle}>{group.title}</h4>}
                <div className={card}>
                  {Object.entries(group.fields).map(([name, field]) => {
                    const entry = entries.get(name);
                    return entry && !entry.fixed ? renderField(entry, field, keywords + " " + (group.title ?? ""), advanced) : null;
                  })}
                </div>
              </div>
            ))}
            {key === "general" && (
              <div
                data-setting=""
                data-keywords={[keywords, t("릴리스 채널"), "release update channel stable prerelease", t("정식 릴리스"), t("프리릴리스")].join(
                  " ",
                )}
                className="min-w-0 empty:hidden"
              >
                <ReleaseChannelSettings canEdit={canEdit} />
              </div>
            )}
            {advanced && fixed.length > 0 && (
              <div className={styles["fieldGroup"]}>
                <h4 className={groupTitle}>{t("고정 설정 (읽기 전용)")}</h4>
                <div className={card}>
                  {fixed.map((entry) =>
                    renderField(
                      entry,
                      { label: fixedLabels[entry.name] ?? knownFields.get(entry.name)?.field.label ?? entry.name },
                      keywords + " fixed read only " + t("고정 설정 (읽기 전용)"),
                      true,
                    ),
                  )}
                </div>
              </div>
            )}
          </section>
        );
      })}

      {(changes > 0 || pending > 0) && (
        <form
          id={form}
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            void save(false);
          }}
          className="sticky bottom-2 z-20 mt-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-gray-200 bg-background p-3 shadow-raised"
        >
          <div className="grid min-w-0 gap-1 text-sm" aria-live="polite" aria-atomic="true">
            {changes > 0 && <p className="font-medium">{t("저장하지 않은 변경 {count}개", { count: changes })}</p>}
            {changes > 0 && !pending && <p className="text-xs text-gray-600">{t("저장한 파일 설정은 다음 서버 배포에 적용됩니다.")}</p>}
            {pending > 0 && <p className="text-gray-600">{t("다음 배포에 적용될 변경 {count}개", { count: pending })}</p>}
            {Array.from(errors.keys())
              .slice(0, 1)
              .map((name) => (
                <button
                  key={name}
                  type="button"
                  className="text-left text-xs text-red-600 underline"
                  onClick={() => openField(entries.get(name)!)}
                >
                  {t("{label} 확인 필요", { label: knownFields.get(name)?.field.label ?? name })} · {errors.get(name)}
                </button>
              ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {changes > 0 && (
              <>
                <Button variant="ghost" disabled={!!busy} onClick={() => setDraft(new Map())}>
                  {t("변경 취소")}
                </Button>
                <Button type="submit" variant="outline" loading={busy === "save"} disabled={!!busy || !canWrite || !!errors.size}>
                  {t("저장")}
                </Button>
              </>
            )}
            <Button
              variant="primary"
              loading={busy === "deploy"}
              disabled={!!busy || !canEdit || !!errors.size || (changes > 0 && !canWrite)}
              onClick={askDeploy}
            >
              {changes ? t("저장하고 배포") : t("지금 배포해 적용")}
            </Button>
          </div>
        </form>
      )}
      {node}
    </div>
  );
}

function NewConfigKey({
  entries,
  onAdd,
  onOpen,
}: {
  entries: ReadonlyMap<string, ServerConfigEntry>;
  onAdd: (entry: ServerConfigEntry, value: string) => void;
  onOpen: (entry: ServerConfigEntry) => void;
}) {
  const id = useId();
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const existing = entries.get(name);
  const entry = existing ?? customEntry(name);
  const keyError = name && !validKey(name) ? t("대문자로 시작하고 대문자, 숫자, 밑줄로 128자까지 입력하세요.") : null;
  const valueError = name && !keyError && !existing ? configError(entry, value) : null;
  const finish = () => {
    setName("");
    setValue("");
    setAdding(false);
  };
  function submit(event: FormEvent) {
    event.preventDefault();
    if (!name || keyError || valueError || (!existing && entry.secret && !value)) return;
    if (existing) onOpen(existing);
    else onAdd(entry, value);
    finish();
  }
  return (
    <div data-setting="" data-keywords="advanced custom environment variable" className="mb-2 min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 data-setting-head="" className="text-sm font-semibold text-gray-600">
          {t("사용자 지정 설정")}
        </h4>
        {!adding && (
          <Button size="sm" variant="outline" onClick={() => setAdding(true)}>
            <Plus aria-hidden />
            {t("설정 추가")}
          </Button>
        )}
      </div>
      {adding && (
        <form className="mt-2 grid gap-3 rounded-lg border border-gray-200 p-4" onSubmit={submit}>
          <div>
            <label htmlFor={id + "-key"} className="mb-1 block text-sm font-medium">
              {t("환경 변수 이름")}
            </label>
            <Input
              id={id + "-key"}
              autoFocus
              size="sm"
              mono
              list={id + "-options"}
              autoComplete="off"
              placeholder="AVEN_…"
              value={name}
              invalid={!!keyError}
              aria-describedby={keyError ? id + "-error" : undefined}
              onChange={(e) => {
                setName(e.target.value.toUpperCase());
                setValue("");
              }}
            />
            <datalist id={id + "-options"}>
              {Array.from(entries.values())
                .filter((e) => !e.set && !e.fixed)
                .map((e) => (
                  <option key={e.name} value={e.name} />
                ))}
            </datalist>
          </div>
          {name && !keyError && !existing && (
            <div>
              <label htmlFor={id + "-value"} className="mb-1 block text-sm font-medium">
                {t("값")}
              </label>
              <Input
                id={id + "-value"}
                size="sm"
                mono
                type={entry.secret ? "password" : "text"}
                autoComplete={entry.secret ? "new-password" : "off"}
                value={value}
                placeholder={entry.secret ? t("새 비밀값 입력") : t("빈 문자열")}
                invalid={!!valueError}
                aria-describedby={valueError ? id + "-error" : undefined}
                onChange={(e) => setValue(e.target.value)}
              />
            </div>
          )}
          {(keyError || valueError) && (
            <p id={id + "-error"} className="text-xs text-red-600">
              {keyError || valueError}
            </p>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button size="sm" variant="ghost" onClick={finish}>
              {t("취소")}
            </Button>
            <Button size="sm" type="submit" disabled={!name || !!keyError || !!valueError || (!existing && entry.secret && !value)}>
              {existing ? t("설정 열기") : t("추가")}
            </Button>
          </div>
        </form>
      )}
    </div>
  );
}
