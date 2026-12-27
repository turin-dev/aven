"use client";

// 백업 탭의 "백업 확인" 구역: 백업 누락 알림, 복원 검증(임시 데이터베이스에 복원해 보기), 복원 작업 기록.

import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Clock, ShieldCheck } from "lucide-react";
import { api, type CanvasService, type DbRestoreJob, type DbVerification, type Environment } from "@/lib/api";
import { useCaps } from "@/lib/queries";
import { cronError, describeCron, nextRuns } from "@/lib/cron";
import { fmtDuration, fmtRelative, fmtTime } from "@/lib/format";
import { t } from "@/lib/i18n";
import { lock } from "../Perm";
import { ToneBadge, type Tone } from "../StatusBadge";
import { Button, Card, ErrorBox, Field, Input, Select, Spinner, cx } from "../ui";
import { CronHint } from "./settings/CronHint";

const VERIFY_BADGE: Record<DbVerification["status"], { tone: Tone; label: string }> = {
  queued: { tone: "progress", label: t("대기 중") },
  running: { tone: "progress", label: t("검증 중") },
  passed: { tone: "success", label: t("통과") },
  failed: { tone: "danger", label: t("실패") },
  skipped: { tone: "warning", label: t("건너뜀") },
  interrupted: { tone: "warning", label: t("서버 재시작으로 중단") },
};

const active = (v: DbVerification) => v.status === "queued" || v.status === "running";

/** What the verification read back, e.g. "12 tables · 3,400 rows". */
function countsText(c: DbVerification["counts"]): string {
  const out: string[] = [];
  const add = (n: number | undefined, f: (n: string) => string) => n !== undefined && out.push(f(n.toLocaleString()));
  add(c.tables, (n) => t("테이블 {n}개", { n }));
  add(c.rows, (n) => t("행 {n}개", { n }));
  add(c.collections, (n) => t("컬렉션 {n}개", { n }));
  add(c.documents, (n) => t("문서 {n}개", { n }));
  add(c.keys, (n) => t("키 {n}개", { n }));
  return out.join(" · ");
}

export function BackupConfidence({ svc, env }: { svc: CanvasService; env: Environment }) {
  return (
    <>
      <FreshnessCard svc={svc} env={env} />
      <VerificationCard svc={svc} env={env} />
      <RestoreHistory svc={svc} env={env} />
    </>
  );
}

/* ── missing backup alert ────────────────────────────────────────────── */

function FreshnessCard({ svc, env }: { svc: CanvasService; env: Environment }) {
  const qc = useQueryClient();
  const canEdit = useCaps(svc.project_id).canEdit;
  // Under the backup settings key, so saving the backup schedule refreshes the derived threshold too.
  const key = ["db-backup-config", svc.id, env.id, "freshness"];
  const q = useQuery({ queryKey: key, queryFn: () => api.dbBackupFreshness(svc.id, env.id), refetchInterval: 60_000 });
  const cfg = useQuery({ queryKey: ["db-backup-config", svc.id, env.id], queryFn: () => api.dbBackupConfig(svc.id, env.id) });
  const [draft, setDraft] = useState<{ mode: "auto" | "hours" | "off"; hours: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const f = q.data;
  const c = cfg.data;
  const hours = Number(draft?.hours);
  const hoursOk = draft?.mode !== "hours" || (Number.isInteger(hours) && hours >= 1 && hours <= 8760);

  const save = async () => {
    if (!draft || !hoursOk) return;
    setBusy(true);
    setError(null);
    try {
      await api.setDbBackupConfig(svc.id, env.id, { alert_after_hours: draft.mode === "auto" ? null : draft.mode === "off" ? 0 : hours });
      await qc.invalidateQueries({ queryKey: ["db-backup-config", svc.id, env.id] });
      setDraft(null);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card
      className="!max-w-none"
      title={t("백업 누락 알림")}
      description={t("정한 시간 동안 성공한 DB 백업이 없으면 한 번 알리고, 백업이 다시 성공하면 해소를 알립니다.")}
      action={
        <Button
          variant="outline"
          disabled={!c}
          aria-expanded={!!draft}
          onClick={() => {
            if (draft || !c) return setDraft(null);
            const n = c.alert_after_hours;
            setDraft({ mode: n === null ? "auto" : n === 0 ? "off" : "hours", hours: String(n || f?.alert_after_hours || 26) });
          }}
        >
          <Clock /> {t("기준 편집")}
        </Button>
      }
    >
      <div className="flex flex-col gap-y-3">
        {q.error ? (
          <ErrorBox error={q.error} />
        ) : !f ? (
          <Spinner />
        ) : f.stale ? (
          <p role="alert" className="flex items-start gap-2 rounded-md bg-danger-surface px-3 py-2 text-sm text-danger">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
            {f.last_success_at
              ? t("{hours}시간 동안 성공한 백업이 없습니다. 마지막 성공 {time}", { hours: f.alert_after_hours, time: fmtRelative(f.last_success_at) })
              : t("{hours}시간 동안 성공한 백업이 없습니다.", { hours: f.alert_after_hours })}
          </p>
        ) : (
          <p className="text-sm text-foreground">
            {f.enabled
              ? f.automatic
                ? t("성공한 백업이 {hours}시간 동안 없으면 알립니다(일정에서 자동 계산).", { hours: f.alert_after_hours })
                : t("성공한 백업이 {hours}시간 동안 없으면 알립니다.", { hours: f.alert_after_hours })
              : c && !c.enabled
                ? t("자동 DB 백업이 꺼져 있어 알리지 않습니다.")
                : t("백업 누락 알림이 꺼져 있습니다.")}
          </p>
        )}
        {draft && (
          <form
            className="flex flex-col gap-y-4 rounded-lg border border-gray-200 p-4"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_140px]">
              <Field label={t("알림 기준")}>
                <Select value={draft.mode} onChange={(e) => setDraft({ ...draft, mode: e.target.value as "auto" | "hours" | "off" })} aria-label={t("알림 기준")} className="w-full">
                  <option value="auto">{t("자동 (가장 긴 백업 간격 + 2시간)")}</option>
                  <option value="hours">{t("직접 정하기")}</option>
                  <option value="off">{t("알리지 않음")}</option>
                </Select>
              </Field>
              {draft.mode === "hours" && (
                <Field label={t("시간 (1~8760)")}>
                  <Input mono inputMode="numeric" value={draft.hours} invalid={!hoursOk} onChange={(e) => setDraft({ ...draft, hours: e.target.value.replace(/[^0-9]/g, "") })} />
                </Field>
              )}
            </div>
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={() => setDraft(null)}>
                {t("취소")}
              </Button>
              <Button type="submit" variant="primary" loading={busy} disabled={!hoursOk} {...lock(canEdit)}>
                {t("저장")}
              </Button>
            </div>
          </form>
        )}
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Card>
  );
}

/* ── restore verification ────────────────────────────────────────────── */

function VerificationCard({ svc, env }: { svc: CanvasService; env: Environment }) {
  const qc = useQueryClient();
  const canEdit = useCaps(svc.project_id).canEdit;
  const key = ["db-verifications", svc.id, env.id];
  const q = useQuery({
    queryKey: key,
    queryFn: () => api.dbVerifications(svc.id, env.id),
    refetchInterval: (s) => (s.state.data?.runs.some(active) ? 3000 : 30000),
  });
  const [busy, setBusy] = useState<"run" | "save" | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [cron, setCron] = useState<string | null>(null); // null: the schedule form is closed
  const [all, setAll] = useState(false);

  const act = async (what: "run" | "save", fn: () => Promise<unknown>) => {
    setBusy(what);
    setError(null);
    try {
      await fn();
      await qc.invalidateQueries({ queryKey: key });
      return true;
    } catch (e) {
      setError(e);
      return false;
    } finally {
      setBusy(null);
    }
  };

  const d = q.data;
  const runs = d?.runs ?? [];
  const saved = d?.config.enabled ? d.config.cron : "";
  const cronBad = !!cron?.trim() && !!cronError(cron);
  const next = saved && !cronError(saved) ? nextRuns(saved, 1)[0] : undefined;
  const lastPassed = runs.find((r) => r.status === "passed");

  return (
    <Card
      className="!max-w-none"
      title={t("복원 검증")}
      description={t("최근 백업을 네트워크가 없는 임시 데이터베이스에 복원해 읽히는지 확인한 뒤 지웁니다. 운영 데이터베이스는 건드리지 않습니다.")}
      action={
        d && (
          <>
            {d.supported && (
              <Button variant="outline" loading={busy === "run"} disabled={runs.some(active)} onClick={() => act("run", () => api.startDbVerification(svc.id, env.id))} {...lock(canEdit)}>
                {busy !== "run" && <ShieldCheck />} {t("지금 검증")}
              </Button>
            )}
            {(d.supported || d.config.enabled) && (
              <Button variant="outline" aria-expanded={cron !== null} onClick={() => setCron(cron === null ? saved : null)}>
                <Clock /> {t("일정 편집")}
              </Button>
            )}
          </>
        )
      }
    >
      <div className="flex flex-col gap-y-3">
        {q.error ? <ErrorBox error={q.error} /> : !d ? <Spinner /> : null}
        {d && !d.supported && <p className="rounded-md bg-gray-100 px-3 py-2 text-sm text-gray-700">{t("이 데이터베이스는 복원 검증을 할 수 없습니다: {reason}", { reason: d.reason ?? "" })}</p>}
        {d && (d.supported || saved) && (
          <div>
            <p className="flex items-center gap-x-1.5 text-sm text-foreground">
              <Clock className="size-3.5 shrink-0 text-gray-500" aria-hidden />
              {saved ? describeCron(saved) : t("정기 검증 꺼짐")}
            </p>
            <p className="mt-0.5 pl-5 text-xs tabular-nums text-gray-500">
              {[
                next && t("다음 검증 {time}", { time: fmtTime(next.toISOString()) }),
                lastPassed ? t("마지막 통과 {time}", { time: fmtRelative(lastPassed.finished_at) }) : t("아직 통과한 검증이 없습니다"),
              ]
                .filter(Boolean)
                .join(" · ")}
            </p>
          </div>
        )}
        {cron !== null && (
          <form
            className="flex flex-col gap-y-4 rounded-lg border border-gray-200 p-4"
            onSubmit={async (e) => {
              e.preventDefault();
              if (cronBad) return;
              const expr = cron.trim();
              if (await act("save", () => api.setDbVerifyConfig(svc.id, env.id, expr ? { enabled: true, cron: expr } : { enabled: false }))) setCron(null);
            }}
          >
            <Field label={t("일정 (크론, UTC, 비우면 끔)")}>
              <Input mono value={cron} invalid={cronBad} onChange={(e) => setCron(e.target.value)} placeholder="0 5 * * 0" />
            </Field>
            <CronHint expr={cron} empty={t("정기 검증이 꺼집니다.")} />
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={() => setCron(null)}>
                {t("취소")}
              </Button>
              <Button type="submit" variant="primary" loading={busy === "save"} disabled={cronBad || cron.trim() === saved} {...lock(canEdit)}>
                {t("일정 저장")}
              </Button>
            </div>
          </form>
        )}
        {error ? <ErrorBox error={error} /> : null}
        {runs.length > 0 && (
          <ul className="divide-y divide-gray-200 rounded-lg border border-gray-200" aria-label={t("복원 검증 기록")}>
            {(all ? runs : runs.slice(0, 5)).map((r) => (
              <VerificationRow key={r.id} run={r} />
            ))}
          </ul>
        )}
        {runs.length > 5 && !all && (
          <Button size="sm" variant="ghost" className="self-start" onClick={() => setAll(true)}>
            {t("모두 보기 ({count})", { count: runs.length })}
          </Button>
        )}
      </div>
    </Card>
  );
}

function VerificationRow({ run }: { run: DbVerification }) {
  const b = VERIFY_BADGE[run.status];
  const details = [
    fmtRelative(run.created_at),
    run.trigger === "schedule" ? t("정기") : t("수동"),
    run.started_at && run.finished_at && fmtDuration(run.started_at, run.finished_at),
    run.status === "passed" && countsText(run.counts),
  ].filter(Boolean);
  return (
    <li className="flex items-start gap-x-3 px-3 py-2.5">
      <span className="flex shrink-0 items-center gap-2">
        <ToneBadge tone={b.tone}>{b.label}</ToneBadge>
        {active(run) && <Spinner className="size-3.5" />}
      </span>
      <div className="min-w-0 flex-1 text-sm">
        <p className="tabular-nums text-gray-600">{details.join(" · ")}</p>
        {run.error && <p className={cx("mt-0.5 break-words", run.status === "failed" ? "text-danger" : "text-gray-600")}>{run.error}</p>}
      </div>
    </li>
  );
}

/* ── restore history ─────────────────────────────────────────────────── */

function RestoreHistory({ svc, env }: { svc: CanvasService; env: Environment }) {
  const q = useQuery({
    queryKey: ["db-restores", svc.id, env.id],
    queryFn: () => api.dbRestores(svc.id, env.id),
    refetchInterval: (s) => (s.state.data?.some((j) => j.status === "running") ? 3000 : 15000),
  });
  if (!q.error && !q.data?.length) return null;
  return (
    <Card className="!max-w-none" title={t("복원 기록")} description={t("이 데이터베이스에서 가져가거나 이 데이터베이스에 넣은 복원 작업입니다.")}>
      {q.error ? (
        <ErrorBox error={q.error} />
      ) : (
        <ul className="divide-y divide-gray-200 rounded-lg border border-gray-200" aria-label={t("복원 기록")}>
          {q.data?.slice(0, 20).map((j) => <RestoreRow key={j.id} job={j} own={j.target_service_id === svc.id} />)}
        </ul>
      )}
    </Card>
  );
}

function RestoreRow({ job, own }: { job: DbRestoreJob; own: boolean }) {
  const badge: { tone: Tone; label: string } =
    job.status === "running"
      ? { tone: "progress", label: t("복원 중") }
      : job.status === "done"
        ? { tone: "success", label: t("완료") }
        : { tone: "danger", label: job.interrupted ? t("서버 재시작으로 중단") : t("실패") };
  const details = [
    fmtTime(job.started_at),
    job.type === "pitr" && job.target_time ? t("{time} 시점으로", { time: fmtTime(job.target_time) }) : t("DB 백업에서"),
    own ? t("이 서비스에") : t("다른 서비스에"),
    job.finished_at && fmtDuration(job.started_at, job.finished_at),
    job.status === "running" && job.step,
  ].filter(Boolean);
  return (
    <li className="flex items-start gap-x-3 px-3 py-2.5">
      <span className="shrink-0">
        <ToneBadge tone={badge.tone}>{badge.label}</ToneBadge>
      </span>
      <div className="min-w-0 flex-1 text-sm">
        <p className="tabular-nums text-gray-600">{details.join(" · ")}</p>
        {job.error && <p className="mt-0.5 break-words text-danger">{job.error}</p>}
      </div>
    </li>
  );
}
