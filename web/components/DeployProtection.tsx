"use client";

/* Per-environment deploy protection: settings (approval, weekly freeze windows) and the decision on waiting deployments.
   The server enforces every rule (deploy/gate.go); a decision always carries the fingerprint of what the dialog showed. */

import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, ShieldCheck, Trash2 } from "lucide-react";
import { api, type Approval, type Deployment, type Environment, type FreezeWindow, type ID } from "@/lib/api";
import { useCaps } from "@/lib/queries";
import { fmtTime, shortSha } from "@/lib/format";
import { toast } from "@/lib/uiState";
import { t } from "@/lib/i18n";
import { Button, Card, Dialog, ErrorBox, Field, Hint, IconButton, Input, Spinner, Textarea, Toggle, ToggleRow, cx } from "./ui";
import { StatusBadge, TRIGGER_LABEL } from "./StatusBadge";

const protectionKey = (eid: ID) => ["protection", eid] as const;
const pendingKey = (eid: ID) => ["pending-deployments", eid] as const;
const DAYS = [t("일|weekday"), t("월|weekday"), t("화|weekday"), t("수|weekday"), t("목|weekday"), t("금|weekday"), t("토|weekday")];

function useProtection(eid: ID, enabled = true) {
  return useQuery({ queryKey: protectionKey(eid), queryFn: () => api.protection(eid), enabled, staleTime: 30_000 });
}

/** IANA names for the timezone field (older browsers get a plain text field). */
function timezones(): string[] {
  const f = (Intl as unknown as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf;
  return f ? f("timeZone") : [];
}

const newWindow = (): FreezeWindow => ({ name: "", days: [5], start: "18:00", end: "09:00" });

function ProtectionDialog({ env, canAdmin, onClose }: { env: Environment; canAdmin: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const q = useProtection(env.id);
  const [draft, setDraft] = useState<{ require_approval: boolean; timezone: string; freeze_windows: FreezeWindow[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const cur = draft ?? (q.data ? { require_approval: q.data.require_approval, timezone: q.data.timezone, freeze_windows: q.data.freeze_windows } : null);
  const patch = (p: Partial<NonNullable<typeof cur>>) => cur && setDraft({ ...cur, ...p });
  const patchWindow = (i: number, p: Partial<FreezeWindow>) => cur && patch({ freeze_windows: cur.freeze_windows.map((w, k) => (k === i ? { ...w, ...p } : w)) });
  const incomplete = !!cur?.freeze_windows.some((w) => !w.days.length || !w.start || !w.end);
  const addWindow = () => {
    if (!cur) return;
    // 첫 정지 시간을 만들 때는 저장된 UTC 대신 보고 있는 사람의 시간대에서 시작한다.
    const local = Intl.DateTimeFormat().resolvedOptions().timeZone;
    patch({ freeze_windows: [...cur.freeze_windows, newWindow()], ...(cur.freeze_windows.length === 0 && cur.timezone === "UTC" && local ? { timezone: local } : {}) });
  };
  const save = async () => {
    if (!cur) return;
    setBusy(true);
    setError(null);
    try {
      qc.setQueryData(protectionKey(env.id), await api.putProtection(env.id, cur));
      toast(t("{name} 환경의 배포 보호를 저장했습니다.", { name: env.name }));
      onClose();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open
      onClose={onClose}
      wide
      title={t("{name} 배포 보호", { name: env.name })}
      description={t("이 환경의 모든 새 배포(수동, 재배포, CLI, GitHub, 이미지 업데이트, 변수 변경)에 적용됩니다.")}
      footer={
        <>
          <Button onClick={onClose}>{canAdmin ? t("취소") : t("닫기")}</Button>
          {canAdmin && (
            <Button variant="primary" loading={busy} disabled={!draft || incomplete} onClick={save}>
              {t("저장")}
            </Button>
          )}
        </>
      }
    >
      {q.isPending ? (
        <Spinner />
      ) : !cur ? (
        <ErrorBox error={q.error} />
      ) : (
        <div className="space-y-5">
          <ToggleRow
            label={t("배포 전에 승인 필요")}
            description={t("프로젝트 Admin이 커밋과 설정을 확인하고 승인해야 배포를 시작합니다. 승인한 뒤 내용이 바뀌면 다시 승인해야 합니다.")}
            checked={cur.require_approval}
            disabled={!canAdmin}
            onChange={(v) => patch({ require_approval: v })}
          />
          <div>
            <h3 className="text-sm font-medium">{t("배포 정지 시간")}</h3>
            <p className="mt-1 text-sm text-gray-600">{t("매주 이 시간에는 배포를 시작하지 않고, 끝나면 이어서 배포합니다. 종료가 시작보다 이르면 다음 날 끝납니다. 롤백은 막지 않습니다.")}</p>
            <ul className="mt-3 space-y-3">
              {cur.freeze_windows.map((w, i) => (
                <li key={i} className="rounded-md border border-gray-200 p-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="flex flex-wrap gap-1" role="group" aria-label={t("시작 요일")}>
                      {DAYS.map((label, d) => {
                        const on = w.days.includes(d);
                        return (
                          <button
                            key={d}
                            type="button"
                            aria-pressed={on}
                            disabled={!canAdmin}
                            onClick={() => patchWindow(i, { days: on ? w.days.filter((x) => x !== d) : [...w.days, d].sort() })}
                            className={cx(
                              "min-w-8 rounded-md border px-2 py-1 text-xs font-medium focus-visible:outline-none focus-visible:ring-2 disabled:cursor-not-allowed disabled:opacity-60",
                              on ? "border-pink-500 bg-pink-100 text-pink-700" : "border-gray-200 text-gray-600 hover:bg-gray-100",
                            )}
                          >
                            {label}
                          </button>
                        );
                      })}
                    </div>
                    <Input type="time" size="sm" className="w-28" aria-label={t("시작 시각")} value={w.start} disabled={!canAdmin} onChange={(e) => patchWindow(i, { start: e.target.value })} />
                    <span aria-hidden>–</span>
                    <Input type="time" size="sm" className="w-28" aria-label={t("종료 시각")} value={w.end} disabled={!canAdmin} onChange={(e) => patchWindow(i, { end: e.target.value })} />
                    {w.start && w.end && w.end <= w.start && <span className="text-xs text-gray-500">{t("다음 날 종료")}</span>}
                    <Input size="sm" className="w-40 flex-1" maxLength={60} placeholder={t("이름 (선택)")} aria-label={t("정지 시간 이름")} value={w.name} disabled={!canAdmin} onChange={(e) => patchWindow(i, { name: e.target.value })} />
                    {canAdmin && (
                      <IconButton label={t("정지 시간 삭제")} onClick={() => patch({ freeze_windows: cur.freeze_windows.filter((_, k) => k !== i) })}>
                        <Trash2 className="size-4" />
                      </IconButton>
                    )}
                  </div>
                  {!w.days.length && <Hint tone="danger">{t("요일을 하나 이상 고르세요.")}</Hint>}
                </li>
              ))}
            </ul>
            {canAdmin && (
              <Button size="sm" className="mt-3" onClick={addWindow} disabled={cur.freeze_windows.length >= 20}>
                <Plus /> {t("정지 시간 추가")}
              </Button>
            )}
          </div>
          {cur.freeze_windows.length > 0 && (
            <Field label={t("시간대")} hint={t("서머타임을 반영합니다. 예: Asia/Seoul, Europe/Berlin")}>
              <Input list="protection-timezones" value={cur.timezone} disabled={!canAdmin} onChange={(e) => patch({ timezone: e.target.value })} />
            </Field>
          )}
          <datalist id="protection-timezones">
            {timezones().map((z) => (
              <option key={z} value={z} />
            ))}
          </datalist>
          {!canAdmin && <Hint>{t("프로젝트 Admin만 바꿀 수 있습니다")}</Hint>}
          <ErrorBox error={error} />
        </div>
      )}
    </Dialog>
  );
}

/** "배포 보호" button of an environment row. The label says what is on. */
export function EnvProtectionButton({ env, canAdmin, hidden }: { env: Environment; canAdmin: boolean; hidden: boolean }) {
  const [open, setOpen] = useState(false);
  const p = useProtection(env.id, !hidden).data;
  if (hidden) return null;
  const on = !!p && (p.require_approval || p.freeze_windows.length > 0);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)} title={p?.frozen ? t("{time}까지 배포 정지 중", { time: fmtTime(p.frozen_until) }) : undefined}>
        <ShieldCheck className={cx(on && "text-success")} />
        {p?.frozen ? t("배포 정지 중") : p?.require_approval ? t("승인 필요") : t("배포 보호")}
      </Button>
      {open && <ProtectionDialog env={env} canAdmin={canAdmin} onClose={() => setOpen(false)} />}
    </>
  );
}

/** What a waiting deployment waits for, one sentence per reason. */
export function waitingReasons(d: Deployment): string[] {
  const g = d.gate;
  if (!g) return [t("커밋의 CI가 끝나면 배포를 시작합니다")];
  const out = g.waiting_for.map((r) =>
    r === "ci"
      ? g.ci_detail
        ? t("커밋의 CI가 모두 끝나기를 기다립니다: {detail}", { detail: g.ci_detail })
        : t("커밋의 CI가 모두 끝나기를 기다립니다")
      : r === "approval"
        ? t("프로젝트 Admin의 승인을 기다립니다")
        : r === "dependency"
        ? t("의존하는 서비스의 배포가 끝나기를 기다립니다")
        : r === "status_check"
        ? t("서버가 배포 상태를 확인하지 못해 다시 시도하고 있습니다. 계속되면 서버 관리자에게 알려 주세요")
        : t("배포 정지 시간입니다. {time}에 끝납니다", { time: fmtTime(g.frozen_until) }),
  );
  return out.length ? out : [t("곧 배포를 시작합니다")];
}

/** Badge text of a waiting deployment: approval first, because someone has to act on it. */
export function waitingLabel(d: Deployment): string | undefined {
  const w = d.status === "waiting" ? d.gate?.waiting_for : undefined;
  if (w?.includes("approval")) return t("승인 대기");
  if (w?.includes("freeze")) return t("정지 시간");
  return undefined;
}

function DecisionDialog({ id, action, onClose }: { id: ID; action: "approve" | "reject"; onClose: () => void }) {
  const qc = useQueryClient();
  // 열 때마다 새로 읽고, 보고 있는 동안 저절로 바꾸지 않는다: 보여 준 내용의 fingerprint로만 결정한다.
  const q = useQuery({ queryKey: ["approval", id], queryFn: () => api.approval(id), staleTime: Infinity, gcTime: 0, refetchOnWindowFocus: false });
  const [comment, setComment] = useState("");
  const [override, setOverride] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const a = q.data;
  const waiting = a?.deployment.gate?.waiting_for ?? [];
  const frozen = waiting.includes("freeze");
  const needsApproval = waiting.includes("approval");
  const submit = async () => {
    if (!a) return;
    setBusy(true);
    setError(null);
    try {
      if (action === "approve") {
        const r = await api.approve(id, { fingerprint: a.deployment.gate?.fingerprint ?? "", comment, override_freeze: override });
        toast(r.released ? t("승인했습니다. 배포를 시작합니다.") : t("승인했습니다. 다른 조건이 풀리면 배포를 시작합니다."));
      } else {
        await api.reject(id, comment);
        toast(t("배포를 거절했습니다."));
      }
      onClose();
    } catch (e) {
      setError(e);
      void q.refetch(); // 내용이 바뀌었으면 새 내용을 보여 준다
    } finally {
      setBusy(false);
      const d = a.deployment;
      void qc.invalidateQueries({ queryKey: ["deployments", d.service_id, d.environment_id] });
      void qc.invalidateQueries({ queryKey: ["canvas", d.environment_id] });
      void qc.invalidateQueries({ queryKey: pendingKey(d.environment_id) });
    }
  };
  const blocked = !a || q.isFetching || (action === "approve" && ((override && !comment.trim()) || (!needsApproval && !override)));
  return (
    <Dialog
      open
      onClose={onClose}
      title={action === "approve" ? t("배포 승인") : t("배포 거절")}
      footer={
        <>
          <Button onClick={onClose}>{t("취소")}</Button>
          <Button variant={action === "approve" ? "primary" : "danger"} loading={busy} disabled={blocked} onClick={submit}>
            {action === "approve" ? t("승인") : t("거절|deploy")}
          </Button>
        </>
      }
    >
      {q.isPending ? <Spinner /> : !a ? <ErrorBox error={q.error} /> : (
        <div className="space-y-4">
          <ApprovalSummary a={a} />
          {action === "approve" && frozen && (
            <label className="flex items-start gap-3 rounded-md border border-yellow-200 bg-warn-surface p-3 text-sm">
              <Toggle checked={override} onChange={setOverride} label={t("정지 시간을 무시하고 지금 배포")} />
              <span>
                <span className="font-medium">{t("정지 시간을 무시하고 지금 배포")}</span>
                <span className="mt-0.5 block text-gray-600">{t("이 배포에만 적용되고, 이유와 함께 감사 기록에 남습니다.")}</span>
              </span>
            </label>
          )}
          <Field label={override ? t("이유") : t("메모 (선택)")} required={override}>
            <Textarea rows={2} maxLength={500} value={comment} onChange={(e) => setComment(e.target.value)} />
          </Field>
          <ErrorBox error={error} />
        </div>
      )}
    </Dialog>
  );
}

function ApprovalSummary({ a }: { a: Approval }) {
  const d = a.deployment;
  const row = (label: string, value: string) => (
    <>
      <dt className="text-gray-500">{label}</dt>
      <dd className="min-w-0 break-words">{value}</dd>
    </>
  );
  return (
    <dl className="grid grid-cols-[96px_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-sm">
      {row(t("서비스"), `${a.service_name} (${a.environment})`)}
      {d.gate?.requested_by && row(t("요청한 사람"), `${d.gate.requested_by} (${TRIGGER_LABEL[d.trigger] ?? d.trigger})`)}
      {d.commit_sha && row(t("커밋"), `${shortSha(d.commit_sha)} ${d.commit_message?.split("\n")[0] ?? ""}`)}
      {d.branch && row(t("브랜치"), d.branch)}
      {d.image && row(t("이미지"), d.image)}
      {row(t("바뀐 설정"), a.first_deploy ? t("이 서비스의 첫 배포입니다") : a.changes.length ? a.changes.join(", ") : t("없음"))}
    </dl>
  );
}

/** Reasons, requester and (for project admins) the decision buttons of a waiting deployment. */
export function GateNotice({ d, pid }: { d: Deployment; pid: ID | null | undefined }) {
  const caps = useCaps(pid);
  const [action, setAction] = useState<"approve" | "reject" | null>(null);
  const g = d.gate;
  const decidable = !!g && (g.waiting_for.includes("approval") || g.waiting_for.includes("freeze"));
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <div className="min-w-0 space-y-0.5">
        {waitingReasons(d).map((r) => (
          <p key={r} className="break-words">{r}</p>
        ))}
        {g?.requested_by && <p className="text-xs text-gray-600">{t("{name} 님이 요청함", { name: g.requested_by })}</p>}
        {g?.approval === "approved" && g.decided_by && <p className="text-xs text-gray-600">{t("{name} 님이 승인함", { name: g.decided_by })}</p>}
      </div>
      {decidable && caps.canAdmin && (
        <div className="flex shrink-0 gap-2">
          <Button size="sm" onClick={() => setAction("reject")}>{t("거절|deploy")}</Button>
          <Button size="sm" variant="primary" onClick={() => setAction("approve")}>{g.waiting_for.includes("approval") ? t("검토하고 승인") : t("지금 배포")}</Button>
        </div>
      )}
      {action && <DecisionDialog id={d.id} action={action} onClose={() => setAction(null)} />}
    </div>
  );
}

/** Settings → Environments: everything that waits in the selected environment. Hidden while nothing waits. */
export function PendingDeployments({ env, pid }: { env: Environment; pid: ID | null | undefined }) {
  const q = useQuery({ queryKey: pendingKey(env.id), queryFn: () => api.pendingDeployments(env.id), refetchInterval: 15_000 });
  if (!q.data?.length) return null;
  return (
    <Card title={t("{name}에서 기다리는 배포", { name: env.name })}>
      <ul className="divide-y divide-gray-200">
        {q.data.map((a) => (
          <li key={a.deployment.id} className="space-y-2 py-3 text-sm first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-center gap-2">
              <StatusBadge status="waiting" label={waitingLabel(a.deployment)} />
              <span className="font-medium">{a.service_name}</span>
              <span className="min-w-0 truncate text-gray-600">{a.deployment.commit_message?.split("\n")[0] ?? a.deployment.image ?? shortSha(a.deployment.commit_sha)}</span>
            </div>
            <GateNotice d={a.deployment} pid={pid} />
          </li>
        ))}
      </ul>
    </Card>
  );
}
