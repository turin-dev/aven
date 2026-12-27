"use client";

import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Download, Rocket, Search, Trash2, X } from "lucide-react";
import { api, type Template, type TemplateVisibility } from "@/lib/api";
import { qk, useMe, useProject, useProjects, useTemplateDetail, useTemplateSearch } from "@/lib/queries";
import { canvasHref } from "@/lib/nav";
import { replaceListParams, setListDetail } from "@/lib/listNavigation";
import { useListSearch } from "@/lib/useListSearch";
import { toast } from "@/lib/uiState";
import { t } from "@/lib/i18n";
import { useWorkspace } from "@/lib/workspace";
import { BrandIcon } from "@/components/ServiceIcon";
import { lock } from "@/components/Perm";
import { MarkdownLite, TemplateInputsForm, inputErrorsFrom, inputValues, templateBlueprint, validateInputs, visibilityLabel } from "@/components/TemplateParts";
import { Button, CenterSpinner, Dialog, EmptyState, ErrorBox, Field, Input, Segmented, Select, cx, useConfirm } from "@/components/ui";

type SortKey = "" | "popular" | "new";

const CATEGORY_LABEL: Record<string, string> = {
  databases: t("데이터베이스|plural"),
  storage: t("스토리지"),
  automation: t("자동화"),
  analytics: t("분석"),
  monitoring: t("모니터링"),
  cms: "CMS",
};

const catLabel = (c: string) => CATEGORY_LABEL[c] ?? c;

function TemplateCard({ t: tpl, onOpen }: { t: Template; onOpen: () => void }) {
  return (
    <button
      type="button"
      onClick={onOpen}
      className="template-record w-full cursor-pointer text-left transition-colors hover:bg-gray-50 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-pink-500"
    >
      <div className="flex min-w-0 items-center gap-3">
        <span className="flex size-7 shrink-0 items-center justify-center">
          <BrandIcon name={tpl.icon || tpl.services[0]?.icon || "docker"} className="size-5" />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-semibold text-foreground">{tpl.name}</span>
          <span className="block truncate font-mono text-xs text-gray-500">{tpl.key}</span>
        </span>
        {!tpl.builtin && (
          <span className="shrink-0 rounded bg-gray-100 px-1.5 py-0.5 text-xs font-medium text-gray-600">{visibilityLabel(tpl.visibility)}</span>
        )}
      </div>
      <p className="line-clamp-2 text-[13px] leading-5 text-gray-600">{tpl.description || t("설명 없음")}</p>
      <div className="template-meta flex items-center gap-3 text-xs text-gray-600">
        {tpl.category && <span className="font-medium text-gray-600">{catLabel(tpl.category)}</span>}
        <span>{t("서비스 {n}개", { n: tpl.services.length })}</span>
        <span className="ml-auto tabular-nums" aria-label={t("배포 {n}회", { n: tpl.deploy_count })}>
          <Rocket className="mr-1 inline size-3" aria-hidden="true" />
          {tpl.deploy_count.toLocaleString()}
        </span>
      </div>
    </button>
  );
}

function TemplateDetailDialog({ tkey, onClose }: { tkey: string | null; onClose: () => void }) {
  const qc = useQueryClient();
  const router = useRouter();
  const ws = useWorkspace();
  const me = useMe().data;
  const detail = useTemplateDetail(tkey);
  const tpl = detail.data;
  const projects = useProjects();
  const [pid, setPid] = useState<string>("");
  // An empty workspace must not silently select a different workspace's project.
  const targetPid = pid || ws.pid || "";
  const project = useProject(targetPid || null);
  const [eid, setEid] = useState<string>("");
  const envs = project.data?.environments ?? [];
  const wantedEnv = eid || (targetPid === ws.pid ? ws.env?.id : project.data?.default_environment_id);
  const targetEnv = envs.find(e => e.id === wantedEnv);
  const targetEid = targetEnv?.id ?? "";
  const [values, setValues] = useState<Record<string, string>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const confirm = useConfirm();

  const blueprint = useMemo(() => templateBlueprint(tpl?.definition), [tpl?.definition]);
  const role = me?.projects?.[targetPid];
  const canDeploy = role === "admin" || (role === "member" && !targetEnv?.restricted);

  const close = () => {
    if (!busy) onClose();
  };

  const deploy = async () => {
    if (!tpl || !targetPid || !targetEid || !canDeploy || busy) return;
    const errs = validateInputs(tpl.inputs, values);
    setErrors(errs);
    if (Object.keys(errs).length) return;
    setBusy(true);
    setError(null);
    try {
      const svcs = await api.deployTemplate(targetPid, tpl.key, targetEid, inputValues(values));
      // deploy_count changed (templates), new services exist (project, canvas), and a "created" event was written.
      await Promise.all([
        qc.invalidateQueries({ queryKey: qk.templates }),
        qc.invalidateQueries({ queryKey: qk.project(targetPid) }),
        qc.invalidateQueries({ queryKey: qk.canvas(targetEid) }),
        qc.invalidateQueries({ queryKey: ["events", targetPid] }),
      ]);
      const env = envs.find((e) => e.id === targetEid);
      toast(t("템플릿 {name}을(를) {env} 환경에 배포합니다", { name: tpl.name, env: env?.name ?? "" }));
      // Replace the completed dialog. Back returns to the list without reopening the form.
      router.replace(canvasHref({ svc: svcs[0]?.id ?? null }, { project: targetPid, env: targetEnv?.name ?? targetEid }));
    } catch (e) {
      const fieldErrs = inputErrorsFrom(e);
      if (fieldErrs) setErrors(fieldErrs);
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const setVisibility = async (v: TemplateVisibility) => {
    if (!tpl) return;
    try {
      await api.updateTemplate(tpl.key, { visibility: v });
      await qc.invalidateQueries({ queryKey: qk.templates });
    } catch (e) {
      setError(e);
    }
  };

  const remove = () => {
    if (!tpl) return;
    confirm.confirm({
      title: t("{name} 템플릿 삭제", { name: tpl.name }),
      message: t("템플릿만 지웁니다. 이 템플릿으로 이미 만든 서비스는 그대로 남습니다."),
      confirmLabel: t("삭제"),
      danger: true,
      run: async () => {
        try {
          await api.deleteTemplate(tpl.key);
          await qc.invalidateQueries({ queryKey: qk.templates });
          toast(t("템플릿 {name}을(를) 삭제했습니다", { name: tpl.name }));
          onClose();
        } catch (e) {
          setError(e);
        }
      },
    });
  };

  return (
    <>
      <Dialog
        open={!!tkey}
        onClose={close}
        wide
        title={tpl ? tpl.name : t("템플릿")}
        footer={
          <>
            {tpl && (
              <a
                href={api.templateExportUrl(tpl.key)}
                download={`${tpl.key}.json`}
                className="mr-auto inline-flex h-[34px] items-center gap-2 rounded-md px-3 text-sm text-foreground hover:bg-gray-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-gray-600"
              >
                <Download className="size-4 text-gray-500" aria-hidden="true" /> {t("JSON 내려받기")}
              </a>
            )}
            <Button variant="outline" onClick={close} disabled={busy}>
              {t("닫기")}
            </Button>
            <Button variant="primary" onClick={deploy} loading={busy} disabled={!tpl || !targetEid} {...lock(canDeploy)}>
              {t("배포")}
            </Button>
          </>
        }
      >
        {detail.error ? (
          <ErrorBox error={detail.error} />
        ) : !tpl ? (
          <CenterSpinner />
        ) : (
          <div className="space-y-5 pt-1">
            <div className="flex items-start gap-3">
              <span className="flex size-11 shrink-0 items-center justify-center rounded-lg border border-gray-200 bg-gray-50">
                <BrandIcon name={tpl.icon || "docker"} className="size-6" />
              </span>
              <div className="min-w-0 flex-1">
                <p className="text-sm text-foreground">{tpl.description}</p>
                <div className="mt-1 flex flex-wrap items-center gap-1.5 text-xs tabular-nums text-gray-500">
                  {tpl.builtin ? <span>{t("내장 템플릿")}</span> : <span>{visibilityLabel(tpl.visibility)}</span>}
                  {tpl.category && <span>· {catLabel(tpl.category)}</span>}
                  <span>· {t("배포 {n}회", { n: tpl.deploy_count })}</span>
                  {tpl.tags.map((tag) => (
                    <span key={tag} className="font-medium text-gray-600">
                      {tag}
                    </span>
                  ))}
                </div>
              </div>
            </div>

            {tpl.readme && (
              <section aria-label={t("설명서")} className="rounded-md border border-gray-200 bg-gray-50/40 px-4 py-3">
                <MarkdownLite text={tpl.readme} />
              </section>
            )}

            <section aria-labelledby="tpl-creates">
              <h3 id="tpl-creates" className="mb-1.5 text-sm font-semibold text-foreground">
                {t("배포하면 만들어지는 것")}
              </h3>
              <ul className="divide-y divide-gray-200 rounded-md border border-gray-200">
                {(blueprint.length
                  ? blueprint
                  : tpl.services.map((s) => ({
                      name: s.name,
                      icon: s.icon || s.database_kind || (s.source_type === "repo" ? "github" : "docker"),
                      source: (s.source_type === "database" ? s.database_kind : s.source_type === "repo" ? s.repo_url : s.image) ?? "",
                      chips: [] as string[],
                    }))
                ).map((s) => (
                  <li key={s.name} className="px-3 py-2">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <BrandIcon name={s.icon} className="size-4 shrink-0" />
                      <span className="shrink-0 text-sm font-medium text-foreground">{s.name}</span>
                      <span className="min-w-0 truncate font-mono text-xs text-gray-500" title={s.source}>
                        {s.source}
                      </span>
                    </div>
                    {s.chips.length > 0 && (
                      <div className="mt-1.5 flex flex-wrap gap-1 pl-[26px]">
                        {s.chips.map((c) => (
                          <span key={c} className="rounded bg-gray-100 px-1.5 py-0.5 text-xs text-gray-600">
                            {c}
                          </span>
                        ))}
                      </div>
                    )}
                  </li>
                ))}
              </ul>
              <p className="mt-1.5 text-xs text-gray-500">{t("서비스 사이의 변수 참조는 자동으로 연결되고, 비밀번호와 비밀 값은 배포할 때마다 새로 만듭니다.")}</p>
            </section>

            <section className="space-y-3">
              <h3 className="text-sm font-semibold text-foreground">{t("배포할 곳")}</h3>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t("프로젝트")}>
                  <Select
                    disabled={busy}
                    value={targetPid}
                    onChange={(e) => {
                      setPid(e.target.value);
                      setEid("");
                    }}
                  >
                    {!targetPid && <option value="" disabled>{t("프로젝트 선택")}</option>}
                    {(projects.data ?? []).map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label={t("환경")}>
                  <Select value={targetEid} onChange={(e) => setEid(e.target.value)} disabled={!envs.length || busy}>
                    {!targetEid && <option value="" disabled>{t("환경 선택")}</option>}
                    {envs.map((e) => (
                      <option key={e.id} value={e.id}>
                        {e.name}
                      </option>
                    ))}
                  </Select>
                </Field>
              </div>
              <ErrorBox error={project.error ?? projects.error} />
              {targetPid && me && !canDeploy && (
                <p className="text-xs text-gray-600">
                  {role === "member" && targetEnv?.restricted ? t("이 환경에는 프로젝트 관리자만 배포할 수 있습니다.") : t("이 프로젝트에 배포하려면 member 이상 권한이 필요합니다.")}
                </p>
              )}
              {projects.data && projects.data.length === 0 && <p className="text-xs text-gray-500">{t("프로젝트를 먼저 만드세요.")}</p>}
              <TemplateInputsForm
                inputs={tpl.inputs}
                values={values}
                errors={errors}
                onChange={(k, v) => {
                  setValues((x) => ({ ...x, [k]: v }));
                  setErrors((x) => {
                    const n = { ...x };
                    delete n[k];
                    return n;
                  });
                }}
              />
            </section>

            {tpl.can_edit && !tpl.builtin && (
              <section className="flex flex-wrap items-center gap-3 border-t border-gray-200 pt-4">
                <span className="text-sm font-medium text-gray-600">{t("공개 범위")}</span>
                <Segmented
                  size="sm"
                  label={t("공개 범위")}
                  value={tpl.visibility}
                  onChange={setVisibility}
                  options={[
                    { value: "private", label: t("나만") },
                    { value: "workspace", label: t("작업 공간") },
                    { value: "public", label: t("공개") },
                  ]}
                />
                <Button variant="danger" size="sm" className="ml-auto" onClick={remove}>
                  <Trash2 className="size-3.5" aria-hidden="true" /> {t("삭제")}
                </Button>
              </section>
            )}
            {error ? <ErrorBox error={error} /> : null}
          </div>
        )}
      </Dialog>
      {confirm.node}
    </>
  );
}

function TemplatesInner() {
  const params = useSearchParams();
  const open = params.get("template");
  const setOpen = (key: string | null) => setListDetail("template", key);
  const { text: q, change: setQ, query } = useListSearch(200);
  const category = params.get("category") ?? "";
  const requestedSort = params.get("sort");
  const sort: SortKey = requestedSort === "popular" || requestedSort === "new" ? requestedSort : "";
  const debounced = query.trim();
  const all = useTemplateSearch({});
  const list = useTemplateSearch({ ...(debounced && { q: debounced }), ...(category && { category }), ...(sort && { sort }) });
  const categories = useMemo(() => [...new Set((all.data ?? []).map((tp) => tp.category).filter(Boolean))].sort(), [all.data]);

  return (
    <div className="min-h-full">
      <div className="console-content">
        <div className="console-heading">
          <h1 className="flex-1">{t("템플릿")}</h1>
        </div>
        <p className="mt-5 text-sm text-gray-600">{t("템플릿을 찾아 환경에 배포하거나, 내 템플릿을 공유·수정·삭제합니다.")}</p>
        <div className="space-y-4 py-5">
          <div className="flex flex-wrap items-center gap-3">
            <div className="relative min-w-[220px] flex-1">
              <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-gray-400" aria-hidden="true" />
              <Input
                type="search"
                aria-label={t("템플릿 검색")}
                placeholder={t("이름, 설명, 태그로 검색")}
                value={q}
                onChange={(e) => setQ(e.target.value)}
                className="w-full pl-9"
              />
            </div>
            <Segmented
              label={t("정렬")}
              value={sort}
              onChange={(sort) => replaceListParams({ sort })}
              options={[
                { value: "", label: t("기본") },
                { value: "popular", label: t("인기") },
                { value: "new", label: t("최신") },
              ]}
            />
          </div>
          <div role="group" aria-label={t("분류")} className="flex flex-wrap gap-1.5">
            {["", ...categories].map((c) => (
              <button
                key={c || "all"}
                type="button"
                aria-pressed={category === c}
                onClick={() => replaceListParams({ category: c })}
                className={cx(
                  "h-8 cursor-pointer rounded-md border px-3 text-[13px] font-medium transition-colors",
                  category === c ? "border-transparent bg-gray-100 text-pink-700" : "border-transparent text-gray-600 hover:bg-gray-50 hover:text-foreground",
                )}
              >
                {c ? catLabel(c) : t("전체")}
              </button>
            ))}
          </div>
          {list.isError ? (
            <div className="space-y-3">
              <ErrorBox error={list.error} />
              <Button loading={list.isFetching} onClick={() => void list.refetch()}>{t("다시 시도")}</Button>
            </div>
          ) : list.isPending ? (
            <CenterSpinner />
          ) : (list.data ?? []).length === 0 ? (
            <EmptyState
              icon={<Search className="size-5" />}
              title={t("일치하는 템플릿이 없습니다")}
              action={
                q || category ? (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setQ("");
                      replaceListParams({ category: null });
                    }}
                  >
                    <X className="size-3.5" aria-hidden="true" /> {t("필터 지우기")}
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <>
            <p className="text-xs tabular-nums text-gray-500" aria-live="polite">
              {t("템플릿 {count}개", { count: list.data.length })}
            </p>
            <div className="template-record template-head console-columns" aria-hidden="true">
              <span>{t("템플릿")}</span><span>{t("설명")}</span><span>{t("분류")}</span>
            </div>
            <ul aria-busy={list.isFetching} className="template-list" aria-label={t("템플릿 목록")}>
              {(list.data ?? []).map((tp) => (
                <li key={tp.key}>
                  <TemplateCard t={tp} onOpen={() => setOpen(tp.key)} />
                </li>
              ))}
            </ul>
            </>
          )}
          <p className="text-xs text-gray-500">
            {t("환경 메뉴의 ‘템플릿으로 게시…’로 지금 환경을 템플릿으로 만들 수 있습니다. 정의 형식은 docs/api-v1.md의 Templates 절에 있습니다.")}
          </p>
        </div>
      </div>
      {open && <TemplateDetailDialog key={open} tkey={open} onClose={() => setOpen(null)} />}
    </div>
  );
}

export default function TemplatesPage() {
  return (
    <Suspense fallback={<div className="dot-grid min-h-full" />}>
      <TemplatesInner />
    </Suspense>
  );
}
