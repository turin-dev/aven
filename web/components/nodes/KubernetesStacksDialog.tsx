"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, type AvenNode, type KubernetesStack, type KubernetesStackPreview } from "@/lib/api";
import { qk } from "@/lib/queries";
import { t } from "@/lib/i18n";
import { Button, Dialog, ErrorBox, Field, Input, Textarea, Toggle, cx } from "../ui";

export function KubernetesStacksDialog({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [stacks, setStacks] = useState<KubernetesStack[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const selectedRef = useRef<string | null>(null);
  const [name, setName] = useState("");
  const [namespace, setNamespace] = useState("");
  const [manifest, setManifest] = useState("");
  const [allowClusterScoped, setAllowClusterScoped] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [preview, setPreview] = useState<KubernetesStackPreview | null>(null);

  const refresh = useCallback(async () => {
    const nodeID = node?.id;
    if (!nodeID) return;
    const list = await api.kubernetesStacks(nodeID);
    setStacks(list);
    if (selectedRef.current && !list.some((stack) => stack.id === selectedRef.current)) {
      selectedRef.current = null;
      setSelectedId(null);
      setName("");
      setNamespace("");
      setManifest("");
      setAllowClusterScoped(false);
    }
  }, [node?.id]);

  useEffect(() => {
    if (!node) return;
    setStacks([]);
    selectedRef.current = null;
    setSelectedId(null);
    setName("");
    setNamespace("");
    setManifest("");
    setAllowClusterScoped(false);
    setConfirmDelete(false);
    setError(null);
    setPreview(null);
    void refresh().catch(setError);
    const timer = setInterval(() => void refresh().catch(setError), 5000);
    return () => clearInterval(timer);
  }, [node?.id, refresh]);

  const selectStack = async (stackId: string) => {
    if (!node || busy) return;
    setError(null);
    setPreview(null);
    try {
      const stack = await api.kubernetesStack(node.id, stackId);
      selectedRef.current = stack.id;
      setSelectedId(stack.id);
      setName(stack.name);
      setNamespace(stack.namespace ?? "");
      setManifest(stack.manifest ?? "");
      setAllowClusterScoped(stack.allow_cluster_scoped);
      setConfirmDelete(false);
    } catch (e) {
      setError(e);
    }
  };

  const newStack = () => {
    selectedRef.current = null;
    setSelectedId(null);
    setName("");
    setNamespace("");
    setManifest("");
    setAllowClusterScoped(false);
    setConfirmDelete(false);
    setError(null);
    setPreview(null);
  };

  const previewManifest = async () => {
    if (!node || busy || !manifest.trim()) return;
    setBusy(true);
    setError(null);
    setPreview(null);
    try {
      const result = await api.previewKubernetesManifest(node.id, {
        ...(selectedId != null && { stack_id: selectedId }),
        namespace: namespace.trim(),
        manifest,
        allow_cluster_scoped: allowClusterScoped,
      });
      setPreview(result);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const save = async () => {
    if (!node || busy) return;
    setBusy(true);
    setError(null);
    setPreview(null);
    try {
      const body = { namespace: namespace.trim(), manifest, allow_cluster_scoped: allowClusterScoped };
      const stack = selectedId
        ? await api.updateKubernetesStack(node.id, selectedId, body)
        : await api.createKubernetesStack(node.id, { ...body, name: name.trim() });
      selectedRef.current = stack.id;
      setSelectedId(stack.id);
      setName(stack.name);
      setManifest(stack.manifest ?? manifest);
      await refresh();
      await qc.invalidateQueries({ queryKey: qk.nodes });
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!node || !selectedId || busy) return;
    setBusy(true);
    setError(null);
    try {
      const result = await api.deleteKubernetesStack(node.id, selectedId);
      setConfirmDelete(false);
      if (!result) newStack();
      await refresh();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const selected = stacks.find((stack) => stack.id === selectedId);
  const deleting = selected?.status === "deleting";

  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("Kubernetes 리소스")}
      wide
      footer={
        <>
          {selectedId ? (
            confirmDelete ? (
              <div className="mr-auto flex items-center gap-2 text-sm text-danger">
                <span>{t("Aven이 관리하는 객체를 삭제합니다.")}</span>
                <Button size="sm" variant="danger" loading={busy} onClick={() => void remove()}>{t("삭제 확인")}</Button>
              </div>
            ) : (
              <Button className="mr-auto" variant="outline" disabled={busy || deleting} onClick={() => setConfirmDelete(true)}>{t("스택 삭제")}</Button>
            )
          ) : <span className="mr-auto" />}
          <Button variant="ghost" onClick={onClose} disabled={busy}>{t("닫기")}</Button>
          <Button variant="outline" loading={busy} disabled={deleting || !manifest.trim()} onClick={() => void previewManifest()}>{t("미리보기")}</Button>
          <Button variant="primary" loading={busy} disabled={deleting || !manifest.trim() || (!selectedId && !name.trim())} onClick={() => void save()}>
            {selectedId ? t("저장") : t("스택 만들기")}
          </Button>
        </>
      }
    >
      <div className="grid gap-4 md:grid-cols-[220px_minmax(0,1fr)]">
        <aside className="min-w-0 space-y-2">
          <Button variant="outline" size="sm" className="w-full" onClick={newStack} disabled={busy}>{t("새 스택")}</Button>
          {stacks.length === 0 ? <p className="px-1 py-2 text-xs text-gray-500">{t("저장된 Kubernetes 스택이 없습니다.")}</p> : null}
          <div className="max-h-[420px] space-y-1 overflow-auto">
            {stacks.map((stack) => (
              <button
                key={stack.id}
                type="button"
                onClick={() => void selectStack(stack.id)}
                className={cx("w-full rounded-md border px-2.5 py-2 text-left", selectedId === stack.id ? "border-pink-300 bg-pink-50" : "border-gray-200 hover:bg-gray-50")}
              >
                <span className="block truncate text-sm font-medium">{stack.name}</span>
                <span className={cx("mt-0.5 block text-xs", stack.status === "error" ? "text-danger" : stack.status === "ready" ? "text-success" : "text-gray-500")}>
                  {stack.status === "ready" ? t("동기화됨") : stack.status === "error" ? t("오류") : stack.status === "deleting" ? t("삭제 중") : t("대기 중")}
                  {stack.managed_refs?.length ? ` · ${stack.managed_refs.length}` : ""}
                </span>
              </button>
            ))}
          </div>
        </aside>
        <div className="min-w-0 space-y-3">
          <p className="text-sm text-gray-600">{t("YAML/JSON 매니페스트를 저장하면 Aven이 클러스터에 적용하고 주기적으로 원하는 상태를 맞춥니다. 삭제하면 이 스택이 소유한 객체를 정리합니다.")}</p>
          {selected?.last_error ? <div className="rounded-md bg-red-50 px-3 py-2 text-xs text-danger">{selected.last_error}</div> : null}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("스택 이름")}>
              <Input mono value={name} disabled={!!selectedId} onChange={(e) => setName(e.target.value.toLowerCase())} placeholder="my-resources" />
            </Field>
            <Field label={t("기본 namespace")} hint={selectedId ? t("만든 뒤에는 바꿀 수 없습니다.") : t("매니페스트에 namespace가 없을 때 사용합니다.")}>
              <Input mono value={namespace} disabled={deleting || !!selectedId} onChange={(e) => { setNamespace(e.target.value); setPreview(null); }} placeholder="default" />
            </Field>
          </div>
          <Field label={t("매니페스트")}>
            <Textarea mono rows={18} disabled={deleting} value={manifest} onChange={(e) => { setManifest(e.target.value); setPreview(null); }} placeholder={'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: example\ndata:\n  message: hello'} />
          </Field>
          <Toggle label={t("cluster-scoped 객체와 CRD 허용")} checked={allowClusterScoped} disabled={deleting} onChange={(value) => { setAllowClusterScoped(value); setPreview(null); }} />
          <p className="text-xs text-gray-500">{t("클러스터 설치 시 해당 ServiceAccount에도 cluster-scoped RBAC가 설정되어 있어야 합니다. 매니페스트는 저장할 때 암호화됩니다.")}</p>
          {preview ? (
            <div className="space-y-2 rounded-md border border-gray-200 bg-gray-50 p-3 text-xs">
              <p className="font-semibold text-gray-700">{t("미리보기 결과: {count}개", { count: preview.objects.length })}</p>
              <p className="text-gray-500">{t("서버 dry-run으로 검증했습니다. 아직 스택이나 클러스터 리소스는 변경되지 않았습니다.")}</p>
              <div className="max-h-36 space-y-1 overflow-auto font-mono">
                {preview.objects.map((object, index) => (
                  <div key={`${object.ref.api_version}-${object.ref.kind}-${object.ref.namespace}-${object.ref.name}-${index}`}>
                    {object.ref.namespace ? `${object.ref.namespace}/` : `${t("클러스터 범위")}/`}{object.ref.kind}/{object.ref.name}
                    <span className="ml-2 font-sans text-gray-500">{object.created ? t("생성 예정") : t("이미 있음")}</span>
                  </div>
                ))}
              </div>
              {preview.pruned?.length ? (
                <div className="space-y-1 border-t border-gray-200 pt-2">
                  <p className="font-semibold text-gray-700">{t("적용 후 제거될 객체: {count}개", { count: preview.pruned.length })}</p>
                  {preview.pruned.map((ref) => (
                    <div key={`${ref.api_version}-${ref.kind}-${ref.namespace}-${ref.name}`} className="font-mono text-danger">
                      {ref.namespace ? `${ref.namespace}/` : `${t("클러스터 범위")}/`}{ref.kind}/{ref.name}
                    </div>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}
          {error ? <ErrorBox error={error} /> : null}
        </div>
      </div>
    </Dialog>
  );
}
