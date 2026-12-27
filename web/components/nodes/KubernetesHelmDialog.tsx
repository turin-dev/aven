"use client";

import { useEffect, useState } from "react";
import { api, type AvenNode, type KubernetesHelmRelease, type KubernetesHelmRevision } from "@/lib/api";
import { t } from "@/lib/i18n";
import { Button, Dialog, ErrorBox, Field, Input, Textarea, Toggle, cx } from "../ui";

const RELEASE_NAME = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
// Helm statuses for revisions that completed successfully and can be rolled back to.
const ROLLBACK_STATUSES = new Set(["deployed", "superseded"]);

type ReleaseTarget = { nodeId: string; namespace: string; release: string };

function sameTarget(target: ReleaseTarget | null, nodeId: string | undefined, namespace: string, release: string) {
  return !!target && target.nodeId === nodeId && target.namespace === namespace.trim() && target.release === release.trim();
}

export function KubernetesHelmDialog({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const [namespace, setNamespace] = useState("default");
  const [releaseName, setReleaseName] = useState("");
  const [chart, setChart] = useState("");
  const [repository, setRepository] = useState("");
  const [repositoryUsername, setRepositoryUsername] = useState("");
  const [repositoryPassword, setRepositoryPassword] = useState("");
  const [version, setVersion] = useState("");
  const [values, setValues] = useState("");
  const [releases, setReleases] = useState<KubernetesHelmRelease[]>([]);
  const [history, setHistory] = useState<{ target: ReleaseTarget; revisions: KubernetesHelmRevision[] } | null>(null);
  const [dryRun, setDryRun] = useState(false);
  const [uninstallTarget, setUninstallTarget] = useState<ReleaseTarget | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [result, setResult] = useState<KubernetesHelmRelease | null>(null);

  useEffect(() => {
    if (!node) return;
    setNamespace("default");
    setReleaseName("");
    setChart("");
    setRepository("");
    setRepositoryUsername("");
    setRepositoryPassword("");
    setVersion("");
    setValues("");
    setReleases([]);
    setHistory(null);
    setDryRun(false);
    setUninstallTarget(null);
    setError(null);
    setResult(null);
    void api.kubernetesHelmReleases(node.id, "default").then(setReleases).catch(setError);
  }, [node?.id]);

  const refresh = async () => {
    if (!node || !namespace.trim()) return;
    setError(null);
    try {
      setReleases(await api.kubernetesHelmReleases(node.id, namespace.trim()));
    } catch (e) {
      setError(e);
    }
  };
  const loadHistory = async (release: string) => {
    if (!node || !namespace.trim()) return;
    const target = { nodeId: node.id, namespace: namespace.trim(), release };
    try {
      setHistory({ target, revisions: await api.kubernetesHelmHistory(target.nodeId, target.namespace, target.release) });
    } catch (e) {
      setHistory(null);
      setError(e);
    }
  };
  const upgrade = async () => {
    if (!node || busy) return;
    if (!namespace.trim() || !releaseName.trim() || !RELEASE_NAME.test(releaseName.trim()) || !chart.trim()) {
      setError(new Error(t("namespace, 올바른 릴리스 이름, chart를 입력하세요.")));
      return;
    }
    setBusy(true);
    setError(null);
    setResult(null);
    try {
      const status = await api.upgradeKubernetesHelmRelease(node.id, releaseName.trim(), {
        namespace: namespace.trim(), chart: chart.trim(),
        ...(repository.trim() && { repository: repository.trim() }),
        ...(repositoryUsername && { repository_username: repositoryUsername }),
        ...(repositoryPassword && { repository_password: repositoryPassword }),
        ...(version.trim() && { version: version.trim() }),
        values, timeout_s: 300, dry_run: dryRun,
      });
      setRepositoryPassword("");
      setResult(status);
      if (!dryRun) {
        await refresh();
        await loadHistory(releaseName.trim());
      }
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  // Rollback and uninstall act on the release captured when its history was loaded or the
  // confirmation was armed, so editing the form afterwards cannot redirect them.
  const rollback = async (target: ReleaseTarget, revision: number) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      setResult(await api.rollbackKubernetesHelmRelease(target.nodeId, target.release, { namespace: target.namespace, revision }));
      await refresh();
      await loadHistory(target.release);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const uninstall = async (target: ReleaseTarget) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      setResult(await api.uninstallKubernetesHelmRelease(target.nodeId, target.release, { namespace: target.namespace }));
      setUninstallTarget(null);
      setHistory(null);
      await refresh();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const confirmingUninstall = uninstallTarget && sameTarget(uninstallTarget, node?.id, namespace, releaseName) ? uninstallTarget : null;
  const visibleHistory = history && sameTarget(history.target, node?.id, namespace, releaseName) ? history : null;

  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("Kubernetes Helm 릴리스")}
      wide
      footer={
        <>
          {releaseName && (confirmingUninstall ? (
            <div className="mr-auto flex items-center gap-2 text-sm text-danger">
              <span>{t("Helm 릴리스를 제거합니다.")} <span className="font-mono">{confirmingUninstall.namespace}/{confirmingUninstall.release}</span></span>
              <Button size="sm" variant="danger" loading={busy} onClick={() => void uninstall(confirmingUninstall)}>{t("제거 확인")}</Button>
            </div>
          ) : (
            <Button
              className="mr-auto"
              variant="outline"
              disabled={busy || !node || !releases.some((item) => item.release === releaseName && item.namespace === namespace.trim())}
              onClick={() => node && setUninstallTarget({ nodeId: node.id, namespace: namespace.trim(), release: releaseName.trim() })}
            >
              {t("릴리스 제거")}
            </Button>
          ))}
          <Button variant="ghost" onClick={onClose} disabled={busy}>{t("닫기")}</Button>
          <Button variant="primary" loading={busy} disabled={!releaseName.trim() || !chart.trim()} onClick={() => void upgrade()}>{dryRun ? t("미리보기") : t("설치 / 업그레이드")}</Button>
        </>
      }
    >
      <div className="grid gap-4 md:grid-cols-[220px_minmax(0,1fr)]">
        <aside className="min-w-0 space-y-2">
          <div className="flex gap-1.5">
            <Input mono value={namespace} onChange={(e) => setNamespace(e.target.value)} placeholder="default" aria-label={t("namespace")} />
            <Button variant="outline" onClick={() => void refresh()} disabled={busy}>{t("새로고침")}</Button>
          </div>
          <div className="max-h-[440px] space-y-1 overflow-auto">
            {releases.length === 0 ? <p className="px-1 py-2 text-xs text-gray-500">{t("이 namespace에 Aven이 관리하는 Helm 릴리스가 없습니다.")}</p> : null}
            {releases.map((item) => (
              <button
                key={`${item.namespace}/${item.release}`}
                type="button"
                onClick={() => {
                  setReleaseName(item.release);
                  setResult(null);
                  void loadHistory(item.release);
                }}
                className={cx("w-full rounded-md border px-2.5 py-2 text-left", releaseName === item.release ? "border-pink-300 bg-pink-50" : "border-gray-200 hover:bg-gray-50")}
              >
                <span className="block truncate text-sm font-medium">{item.release}</span>
                <span className="mt-0.5 block text-xs text-gray-500">{item.status} · r{item.revision ?? 0}</span>
              </button>
            ))}
          </div>
          {visibleHistory && visibleHistory.revisions.length > 0 ? (
            <div className="space-y-1 border-t border-gray-200 pt-2">
              <p className="px-1 text-xs font-semibold text-gray-600">{t("이력")}</p>
              {visibleHistory.revisions.map((revision) => (
                <div key={revision.revision} className="flex items-center justify-between gap-2 px-1 text-xs">
                  <span>r{revision.revision} · {revision.status}</span>
                  <Button size="sm" variant="ghost" disabled={busy || !ROLLBACK_STATUSES.has(revision.status)} onClick={() => void rollback(visibleHistory.target, revision.revision)}>{t("롤백")}</Button>
                </div>
              ))}
            </div>
          ) : null}
        </aside>
        <div className="min-w-0 space-y-3">
          <p className="text-sm text-gray-600">{t("Helm chart repository와 chart 경로를 지정해 설치하거나 업그레이드합니다. Private repository는 HTTPS 사용자 인증을, oci:// chart는 레지스트리 로그인을 지원하며 비밀번호는 요청 중에만 사용합니다.")}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("릴리스 이름")}>
              <Input mono value={releaseName} onChange={(e) => setReleaseName(e.target.value.toLowerCase())} placeholder="my-release" />
            </Field>
            <Field label={t("Chart 참조")}>
              <Input mono value={chart} onChange={(e) => setChart(e.target.value)} placeholder="bitnami/postgresql" />
            </Field>
            <Field label={t("Repository URL")}>
              <Input mono value={repository} onChange={(e) => setRepository(e.target.value)} placeholder="https://charts.example.com" />
            </Field>
            <Field label={t("Repository 사용자 이름")}>
              <Input autoComplete="username" value={repositoryUsername} onChange={(e) => setRepositoryUsername(e.target.value)} placeholder={t("인증이 필요한 경우")} />
            </Field>
            <Field label={t("Repository 비밀번호")}>
              <Input type="password" autoComplete="new-password" value={repositoryPassword} onChange={(e) => setRepositoryPassword(e.target.value)} placeholder={t("요청 중에만 사용")}/>
            </Field>
            <Field label={t("Chart 버전")}>
              <Input mono value={version} onChange={(e) => setVersion(e.target.value)} placeholder="latest" />
            </Field>
          </div>
          <Field label={t("Helm values YAML")}>
            <Textarea mono rows={12} value={values} onChange={(e) => setValues(e.target.value)} placeholder={'replicaCount: 1\nservice:\n  type: ClusterIP'} />
          </Field>
          <Toggle label={t("미리보기만 실행") } checked={dryRun} onChange={setDryRun} disabled={busy} />
          {result ? <div className="rounded-md bg-gray-50 px-3 py-2 text-xs">{result.release} · {result.status}{result.revision ? ` · r${result.revision}` : ""}</div> : null}
          {error ? <ErrorBox error={error} /> : null}
        </div>
      </div>
    </Dialog>
  );
}
