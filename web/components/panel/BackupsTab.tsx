"use client";

// 서비스 패널 "백업" 탭: 볼륨 스냅샷, 시점 복구(PostgreSQL/MySQL), 데이터베이스 덤프를 위에서부터 한 구역씩 보여 준다.
// 세 구역은 같은 틀을 쓴다: 제목·한 줄 설명·오른쪽 버튼(Card), 일정 요약, 일정 폼, 백업 목록(상태 배지 + ⋮ 메뉴).

import { useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Clock, Download, MoreVertical, Plus, RotateCcw, Trash2 } from "lucide-react";
import { api, type Backup, type BackupDestination, type BackupMethod, type CanvasService, type DbBackup, type Environment, type Volume } from "@/lib/api";
import { qk, useBackupSchedule, useBackups, useCanvas, useCaps } from "@/lib/queries";
import { dbBackupSchedule } from "@/lib/dbBackupSchedule";
import { cronError, describeCron, nextRuns } from "@/lib/cron";
import { fmtBytes, fmtRelative, fmtTime } from "@/lib/format";
import { lock, NO_PERM } from "../Perm";
import { ToneBadge, type Tone } from "../StatusBadge";
import { Button, Card, ErrorBox, Field, Input, LABEL_CLS, Menu, MenuItem, Notice, Select, Spinner, cx, useConfirm } from "../ui";
import { useTypedConfirm } from "./dataKit";
import { BackupConfidence } from "./BackupConfidence";
import { PitrSection } from "./PitrSection";
import { FIELD } from "./settings/primitives";
import { t, tr } from "@/lib/i18n";

/** Database kinds with logical (dump) backups. */
const DUMP_KINDS = ["postgres", "mysql", "mariadb", "redis", "mongo"];
/** Database kinds with point-in-time recovery. */
const PITR_KINDS = ["postgres", "mysql"];

/** The service has database dump backups, so the Backups tab shows for it even without a volume. */
export const hasDumps = (svc: CanvasService | undefined) => svc?.source_type === "database" && !!svc.database_kind && DUMP_KINDS.includes(svc.database_kind);

export function BackupsTab({ svc, env }: { svc: CanvasService; env: Environment }) {
  const dumps = hasDumps(svc);
  const pitr = dumps && PITR_KINDS.includes(svc.database_kind ?? "");
  const many = svc.volumes.length > 1;
  if (!svc.volumes.length && !dumps)
    return (
      <section className="pb-8">
        <EmptyBackups>{t("백업은 볼륨 단위로 만듭니다. 설정에서 볼륨을 연결하세요.")}</EmptyBackups>
      </section>
    );
  // ServicePanel keys this tab by service and environment, so the sections below start fresh for each instance.
  return (
    // Sections are separated like consecutive Cards: a rule with 32px on both sides.
    <div className="flex flex-col pb-8 [&>*+*]:mt-8 [&>*+*]:border-t [&>*+*]:border-gray-200 [&>*+*]:pt-8">
      {svc.volumes.map((v) => (
        <VolumeBackups key={v.id} svc={svc} vol={v} many={many} />
      ))}
      {pitr && <PitrSection svc={svc} env={env} />}
      {dumps && <DbBackups svc={svc} env={env} />}
      {dumps && <BackupConfidence svc={svc} env={env} />}
    </div>
  );
}

/* ── shared pieces ───────────────────────────────────────────────────── */

const STATUS_BADGE: Record<Backup["status"], { tone: Tone; label: string }> = {
  done: { tone: "neutral", label: t("완료") },
  running: { tone: "progress", label: t("백업 중") },
  failed: { tone: "danger", label: t("실패") },
};

function EmptyBackups({ children }: { children: ReactNode }) {
  return <p className="rounded-lg border border-dashed border-gray-200 px-4 py-6 text-center text-sm text-gray-600">{children}</p>;
}

/** Schedule under a section title: the cron in words and how many backups are kept, then the next run and the last success. */
function ScheduleSummary({ cron, keep, where, list }: { cron: string; keep: number; where?: string; list: { status: string; created_at: string }[] }) {
  // Backup crons run in UTC on the server (internal/deploy/cron.go); the next run is shown in the browser's time.
  const next = cron && !cronError(cron) ? nextRuns(cron, 1)[0] : undefined;
  const lastDone = list.find((b) => b.status === "done");
  const last = lastDone ? t("마지막 성공 {time}", { time: fmtRelative(lastDone.created_at) }) : list.length ? t("성공한 백업 없음") : null;
  const sub = [next && t("다음 자동 백업 {time}", { time: fmtTime(next.toISOString()) }), last].filter(Boolean).join(" · ");
  return (
    <div>
      <p className="flex flex-wrap items-center gap-x-1.5 text-sm text-foreground">
        <Clock className="size-3.5 shrink-0 text-gray-500" aria-hidden />
        {cron ? t("{cron} · {count}개 보관", { cron: describeCron(cron), count: keep }) : t("자동 백업 꺼짐")}
        {where && <span className="text-gray-500">· {where}</span>}
      </p>
      {sub && <p className="mt-0.5 pl-5 text-xs tabular-nums text-gray-500">{sub}</p>}
    </div>
  );
}

/** Schedule form of a section: cron (empty turns it off), how many backups to keep, and fields of its own (children). */
function ScheduleForm({
  id,
  cron,
  setCron,
  keep,
  setKeep,
  note,
  busy,
  dirty,
  canEdit,
  onCancel,
  onSave,
  children,
}: {
  id: string;
  cron: string;
  setCron: (v: string) => void;
  keep: string;
  setKeep: (v: string) => void;
  /** What the schedule does with old backups, given the cron in words. */
  note: (described: string) => ReactNode;
  busy: boolean;
  dirty: boolean;
  canEdit: boolean;
  onCancel: () => void;
  onSave: () => void;
  children?: ReactNode;
}) {
  const cronErr = cron.trim() ? cronError(cron) : null;
  const runs = cron.trim() && !cronErr ? nextRuns(cron.trim(), 3) : [];
  return (
    <form
      id={id}
      className="flex flex-col gap-y-4 rounded-lg border border-gray-200 p-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!cronErr && dirty) onSave();
      }}
    >
      <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_140px]">
        <Field label={t("일정 (크론, UTC, 비우면 끔)")}>
          <Input mono value={cron} invalid={!!cronErr} onChange={(e) => setCron(e.target.value)} placeholder="0 4 * * *" />
        </Field>
        <Field label={t("보관 개수")}>
          <Input mono inputMode="numeric" value={keep} onChange={(e) => setKeep(e.target.value.replace(/[^0-9]/g, ""))} />
        </Field>
      </div>
      {children}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className={cx("text-sm", cronErr ? "text-danger" : "text-gray-500")}>
          {cronErr ?? (cron.trim() ? note(describeCron(cron)) : t("자동 백업이 꺼집니다."))}
          {runs.length > 0 && (
            <span className="mt-1 block text-xs tabular-nums">{t("다음 실행: {times}", { times: runs.map((d) => fmtTime(d.toISOString())).join(", ") })}</span>
          )}
        </p>
        <div className="flex gap-2">
          <Button variant="ghost" onClick={onCancel}>
            {t("취소")}
          </Button>
          <Button type="submit" variant="primary" loading={busy} disabled={!!cronErr || !dirty} {...lock(canEdit)}>
            {t("일정 저장")}
          </Button>
        </div>
      </div>
    </form>
  );
}

/** One backup: status, when it was made, details, and a ⋮ menu with what can be done with it. */
function BackupItem({
  status,
  at,
  details,
  error,
  busy,
  menu,
}: {
  status: Backup["status"];
  at: string;
  details?: ReactNode;
  error?: string | null;
  busy?: boolean;
  menu: (close: () => void) => ReactNode;
}) {
  return (
    <li className="relative select-none rounded-md border border-gray-200">
      <div className="m-1 flex items-center gap-x-4 rounded-md bg-gray-100 px-3 py-4">
        <div className="flex items-center gap-2 sm:min-w-20">
          <ToneBadge tone={STATUS_BADGE[status].tone}>{STATUS_BADGE[status].label}</ToneBadge>
          {busy && <Spinner className="size-3.5" />}
        </div>
        <div className="flex min-w-0 flex-1 flex-col gap-y-1">
          <p className="truncate text-sm text-foreground">{fmtTime(at)}</p>
          <p className="truncate text-sm text-gray-500" title={status === "failed" ? (error ?? undefined) : undefined}>
            <time dateTime={at}>{fmtRelative(at)}</time>
            {details}
            {status === "failed" && <span className="text-danger"> · {error ?? t("알 수 없는 오류")}</span>}
          </p>
        </div>
        <Menu
          label={t("백업 작업")}
          trigger={(p) => (
            <button
              type="button"
              {...p}
              title={t("백업 작업")}
              aria-label={t("백업 작업 더 보기")}
              className="flex shrink-0 cursor-pointer items-center justify-center rounded-md text-foreground hover:text-gray-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-gray-500"
            >
              <span className="icon-container icon-md text-2xl text-current">
                <MoreVertical aria-hidden />
              </span>
            </button>
          )}
        >
          {menu}
        </Menu>
      </div>
    </li>
  );
}

function LastFailed({ at, error }: { at: string; error: string | null }) {
  return (
    <p role="alert" className="rounded-md bg-danger-surface px-3 py-2 text-sm text-danger">
      {t("가장 최근 백업({time})이 실패했습니다: {error}", { time: fmtRelative(at), error: error ?? t("알 수 없는 오류") })}
    </p>
  );
}

/* ── volume snapshots ────────────────────────────────────────────────── */

function VolumeBackups({ svc, vol, many }: { svc: CanvasService; vol: Volume; many: boolean }) {
  const qc = useQueryClient();
  const canEdit = useCaps(svc.project_id).canEdit;
  const backups = useBackups(vol.id);
  const schedule = useBackupSchedule(vol.id);
  const { confirm, node } = useConfirm();
  const typed = useTypedConfirm();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [editing, setEditing] = useState(false);
  const [cron, setCron] = useState("");
  const [keep, setKeep] = useState("7");
  const [method, setMethod] = useState<BackupMethod>("archive");
  const run = async (key: string, fn: () => Promise<unknown>) => {
    setBusy(key);
    setError(null);
    try {
      await fn();
      await qc.invalidateQueries({ queryKey: qk.backups(vol.id) });
      await qc.invalidateQueries({ queryKey: qk.backupSchedule(vol.id) });
      return true;
    } catch (e) {
      setError(e);
      return false;
    } finally {
      setBusy(null);
    }
  };
  const savedCron = schedule.data?.cron ?? "";
  const savedKeep = schedule.data?.keep ?? 7;
  const savedMethod = schedule.data?.method ?? "archive";
  const keepN = Math.max(1, Number(keep) || 7);
  const dirty = cron.trim() !== savedCron || keepN !== savedKeep || method !== savedMethod;
  const list = backups.data ?? [];
  const running = list.some((b) => b.status === "running");
  const lastFailed = list[0]?.status === "failed" ? list[0] : undefined;
  const formId = "bk-sched-" + vol.id;
  const edit = () => {
    setCron(savedCron);
    setKeep(String(savedKeep));
    setMethod(savedMethod);
    setEditing(true);
  };

  return (
    <Card
      className="!max-w-none"
      title={many ? t("{name} 볼륨 백업", { name: vol.name }) : t("볼륨 백업")}
      description={tr("볼륨 {path} 전체를 스냅샷으로 저장합니다.", { path: <span className="font-mono">{vol.mount_path}</span> })}
      action={
        <>
          <Button variant="outline" onClick={() => run("now", () => api.createBackup(vol.id))} loading={busy === "now"} disabled={running} {...lock(canEdit)}>
            {busy !== "now" && <Plus />} {t("백업")}
          </Button>
          <Button variant="outline" onClick={() => (editing ? setEditing(false) : edit())} disabled={schedule.isPending} aria-expanded={editing} aria-controls={formId}>
            <Clock /> {t("일정 편집")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-y-3">
        <ScheduleSummary cron={savedCron} keep={savedKeep} list={list} />
        {lastFailed && <LastFailed at={lastFailed.created_at} error={lastFailed.error} />}
        {editing && (
          <ScheduleForm
            id={formId}
            cron={cron}
            setCron={setCron}
            keep={keep}
            setKeep={setKeep}
            note={(described) => t("{cron} · 보관 개수를 넘는 오래된 자동 백업은 지웁니다. 직접 만든 백업은 지우지 않습니다.", { cron: described })}
            busy={busy === "sched"}
            dirty={dirty}
            canEdit={canEdit}
            onCancel={() => setEditing(false)}
            onSave={async () => {
              if (await run("sched", () => api.setBackupSchedule(vol.id, { cron: cron.trim() || null, keep: keepN, method }))) setEditing(false);
            }}
          >
            <Field label={t("백업 방식")} hint={method === "snapshot" ? t("Kubernetes VolumeSnapshot으로 클러스터 안에 보관합니다. 클러스터를 잃으면 백업도 함께 사라집니다.") : t("볼륨을 압축해 Aven 서버에 보관합니다.")}>
              <Select value={method} onChange={(e) => setMethod(e.target.value as BackupMethod)} aria-label={t("백업 방식")}>
                <option value="archive">{t("압축 파일 (Aven 서버)")}</option>
                <option value="snapshot">{t("VolumeSnapshot (Kubernetes)")}</option>
              </Select>
            </Field>
          </ScheduleForm>
        )}
        {error ? <ErrorBox error={error} /> : null}
        {backups.error ? (
          <ErrorBox error={backups.error} />
        ) : backups.isPending ? (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        ) : !list.length ? (
          <EmptyBackups>{t("아직 볼륨 백업이 없습니다.")}</EmptyBackups>
        ) : (
          <ul className="flex flex-col gap-y-2" aria-label={t("{name} 백업 목록", { name: vol.name })}>
            {list.map((b) => (
              <BackupItem
                key={b.id}
                status={b.status}
                at={b.created_at}
                error={b.error}
                details={b.status === "done" && <> · {fmtBytes(b.size_bytes)}{b.kind === "snapshot" && <> · VolumeSnapshot</>}</>}
                busy={busy === "restore-" + b.id || busy === "del-" + b.id}
                menu={(close) => (
                  <>
                    <MenuItem
                      icon={<RotateCcw />}
                      disabled={!canEdit || b.status !== "done" || busy !== null}
                      reason={canEdit ? undefined : NO_PERM}
                      onSelect={() => {
                        close();
                        typed.confirm({
                          title: t("백업에서 복원"),
                          message: (
                            <>
                              <p>
                                {tr("{time} 백업으로 볼륨 {volume}을(를) 덮어씁니다.", {
                                  time: <b className="text-foreground">{fmtTime(b.created_at)}</b>,
                                  volume: <span className="font-mono text-foreground">{vol.name}</span>,
                                })}
                              </p>
                              <ul className="list-disc space-y-1 pl-5">
                                <li>{t("서비스를 멈추고 복원한 뒤 다시 배포합니다. 그동안 서비스를 쓸 수 없습니다.")}</li>
                                <li>
                                  <b>{t("백업 이후에 쓴 데이터는 사라집니다.")}</b> {t("필요하면 먼저 지금 상태를 백업하세요.")}
                                </li>
                              </ul>
                            </>
                          ),
                          confirmLabel: t("복원"),
                          expected: svc.name,
                          // Errors stay in the confirmation dialog.
                          run: async () => {
                            setBusy("restore-" + b.id);
                            try {
                              await api.restoreBackup(b.id);
                              await qc.invalidateQueries({ queryKey: qk.backups(vol.id) });
                            } finally {
                              setBusy(null);
                            }
                          },
                        });
                      }}
                    >
                      {t("복원")}
                    </MenuItem>
                    <MenuItem
                      danger
                      icon={<Trash2 />}
                      disabled={!canEdit || b.status === "running"}
                      reason={canEdit ? undefined : NO_PERM}
                      onSelect={() => {
                        close();
                        confirm({
                          title: t("백업 삭제"),
                          message: t("{time} 백업 파일을 지웁니다. 되돌릴 수 없습니다.", { time: fmtTime(b.created_at) }),
                          confirmLabel: t("삭제"),
                          danger: true,
                          run: () => run("del-" + b.id, () => api.deleteBackup(b.id)),
                        });
                      }}
                    >
                      {t("삭제")}
                    </MenuItem>
                  </>
                )}
              />
            ))}
          </ul>
        )}
      </div>
      {node}
      {typed.node}
    </Card>
  );
}

/* ── database dumps ──────────────────────────────────────────────────── */

export const DESTS = ["db-destinations"] as const;

export function DestinationsEditor({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [f, setF] = useState({ name: "", endpoint: "", region: "us-east-1", bucket: "", prefix: "", access_key: "", secret_key: "" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF((p) => ({ ...p, [k]: e.target.value }));
  return (
    <form
      className="space-y-3 rounded-lg border border-gray-200 bg-secondaryBg p-4"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        setError(null);
        try {
          const d = await api.createBackupDestination({ type: "s3", ...f });
          const res = await api.testBackupDestination(d.id);
          if (!res.ok) {
            await api.deleteBackupDestination(d.id);
            throw new Error(t("접속 확인 실패: {error}", { error: res.error ?? t("알 수 없는 오류") }));
          }
          await qc.invalidateQueries({ queryKey: DESTS });
          onClose();
        } catch (err) {
          setError(err);
        } finally {
          setBusy(false);
        }
      }}
    >
      <div className="text-sm font-semibold">{t("S3 호환 저장소 추가")}</div>
      <div className="grid grid-cols-2 gap-2">
        <Input size="sm" className={FIELD} value={f.name} onChange={set("name")} placeholder={t("이름")} aria-label={t("이름")} />
        <Input size="sm" className={FIELD} value={f.endpoint} onChange={set("endpoint")} placeholder="https://s3.example.com" aria-label={t("엔드포인트")} />
        <Input size="sm" className={FIELD} value={f.region} onChange={set("region")} placeholder={t("리전")} aria-label={t("리전")} />
        <Input size="sm" className={FIELD} value={f.bucket} onChange={set("bucket")} placeholder={t("버킷")} aria-label={t("버킷")} />
        <Input size="sm" className={FIELD} value={f.prefix} onChange={set("prefix")} placeholder={t("경로 접두어(선택)")} aria-label={t("접두어")} />
        <Input size="sm" className={FIELD} value={f.access_key} onChange={set("access_key")} placeholder="Access key" aria-label="Access key" autoComplete="off" />
        <Input size="sm" type="password" value={f.secret_key} onChange={set("secret_key")} placeholder="Secret key" aria-label="Secret key" autoComplete="new-password" className={cx(FIELD, "col-span-2")} />
      </div>
      <div className="text-xs leading-[18px] text-gray-600">{t("Secret key는 서버 마스터 키로 암호화해 저장하고 다시 보여주지 않습니다.")}</div>
      {error ? <ErrorBox error={error} /> : null}
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onClose}>
          {t("취소")}
        </Button>
        <Button type="submit" variant="primary" loading={busy} disabled={!f.name || !f.endpoint || !f.bucket || !f.access_key || !f.secret_key}>
          {t("추가")}
        </Button>
      </div>
    </form>
  );
}

/** Logical backups (pg_dump, mysqldump, RDB, mongodump), kept locally or on S3 and restorable into this or another database of the same kind. */
function DbBackups({ svc, env }: { svc: CanvasService; env: Environment }) {
  const qc = useQueryClient();
  const caps = useCaps(svc.project_id);
  const canEdit = caps.canEdit;
  const wsAdmin = caps.instanceAdmin; // backup destinations are server-wide: server admins add them
  const { confirm, node } = useConfirm();
  const typed = useTypedConfirm();
  const listKey = ["db-backups", svc.id, env.id];
  const cfgKey = ["db-backup-config", svc.id, env.id];
  const backups = useQuery({
    queryKey: listKey,
    queryFn: () => api.dbBackups(svc.id, env.id),
    refetchInterval: (q) => (q.state.data?.some((b) => b.status === "running") ? 2000 : 15000),
  });
  const cfg = useQuery({ queryKey: cfgKey, queryFn: () => api.dbBackupConfig(svc.id, env.id) });
  const dests = useQuery({ queryKey: DESTS, queryFn: api.backupDestinations });
  const canvas = useCanvas(env.id);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [addDest, setAddDest] = useState(false);
  const [cron, setCron] = useState("");
  const [keep, setKeep] = useState("7");
  const [dest, setDest] = useState("");
  const saved = dbBackupSchedule(cfg);
  // Close the draft on a failed refresh so the next edit starts with the reloaded settings.
  if (!saved && editing) setEditing(false);
  const keepN = Math.max(1, Number(keep) || 7);
  const list = backups.data ?? [];
  const running = list.some((b) => b.status === "running");
  const lastFailed = list[0]?.status === "failed" ? list[0] : undefined;
  const peers = (canvas.data?.services ?? []).filter((s) => s.id !== svc.id && s.source_type === "database" && s.database_kind === svc.database_kind);
  const destName = (id: string) => (id ? ((dests.data ?? []).find((d: BackupDestination) => d.id === id)?.name ?? id) : t("로컬"));
  const formId = "db-sched-" + svc.id;
  const edit = () => {
    if (!saved) return;
    setCron(saved.cron);
    setKeep(String(saved.keep));
    setDest(saved.dest);
    setAddDest(false);
    setEditing(true);
  };

  const run = async (key: string, fn: () => Promise<unknown>) => {
    setBusy(key);
    setError(null);
    try {
      await fn();
      await qc.invalidateQueries({ queryKey: listKey });
      await qc.invalidateQueries({ queryKey: cfgKey });
      return true;
    } catch (e) {
      setError(e);
      return false;
    } finally {
      setBusy(null);
    }
  };

  // Start the restore, then follow it in the background: the confirmation closes right away instead of staying busy
  // for the whole restore (up to 20 minutes).
  const startRestore = async (b: DbBackup, target: CanvasService) => {
    await api.restoreDbBackup(b.id, target.id === svc.id ? {} : { service_id: target.id });
    setNotice(t("복원을 시작했습니다. 이벤트에서 완료 여부를 확인하세요."));
    setBusy("restore");
    void qc.invalidateQueries({ queryKey: ["db-restores"] });
    void (async () => {
      try {
        for (let i = 0; i < 600; i++) {
          await new Promise((r) => setTimeout(r, 2000));
          const st = await api.dbRestoreStatus(b.id);
          if (st.status === "done") return setNotice(t("{name} 복원이 끝났습니다.", { name: target.name }));
          if (st.status === "failed") throw new Error(st.error || t("복원에 실패했습니다."));
        }
      } catch (e) {
        setNotice(null);
        setError(e);
      } finally {
        setBusy(null);
      }
    })();
  };
  const restore = (b: DbBackup, target: CanvasService) =>
    typed.confirm({
      title: t("DB 복원"),
      message: (
        <p>
          {tr("{target}의 현재 데이터를 백업 {file}의 내용으로 {overwrite}.", {
            target: <span className="font-mono text-foreground">{target.name}</span>,
            file: <span className="font-mono text-foreground">{b.file_name}</span>,
            overwrite: <b>{t("덮어씁니다")}</b>,
          })}
          {svc.database_kind === "redis" && " " + t("복원하는 동안 Redis가 잠시 멈춥니다.")}
        </p>
      ),
      confirmLabel: t("복원"),
      expected: target.name,
      run: () => startRestore(b, target),
    });
  const download = (b: DbBackup) => {
    const a = document.createElement("a");
    a.href = api.dbBackupDownloadUrl(b.id);
    document.body.appendChild(a);
    a.click();
    a.remove();
  };
  const restoreOff = !canEdit || busy === "restore";

  return (
    <Card
      className="!max-w-none"
      title={t("데이터베이스 백업")}
      description={t("볼륨 스냅샷과 따로 덤프 파일을 남겨, 이 DB나 다른 DB 서비스에 복원할 수 있습니다.")}
      action={
        <>
          <Button
            variant="outline"
            onClick={saved ? () => run("now", () => api.createDbBackup(svc.id, env.id, saved.dest)) : undefined}
            loading={busy === "now"}
            disabled={!saved || running}
            {...lock(canEdit)}
          >
            {busy !== "now" && <Plus />} {t("백업")}
          </Button>
          <Button variant="outline" onClick={() => (editing ? setEditing(false) : edit())} disabled={!saved} aria-expanded={editing} aria-controls={formId}>
            <Clock /> {t("일정 편집")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-y-3">
        {saved ? (
          <ScheduleSummary cron={saved.cron} keep={saved.keep} where={t("{dest}에 저장", { dest: destName(saved.dest) })} list={list} />
        ) : cfg.isError ? (
          <div className="flex items-center gap-2">
            <ErrorBox className="min-w-0 flex-1" error={t("DB 백업 설정을 불러오지 못했습니다. {error}", { error: cfg.error.message })} />
            <Button size="sm" variant="outline" onClick={() => cfg.refetch()} loading={cfg.isFetching}>
              {t("다시 시도")}
            </Button>
          </div>
        ) : (
          <Spinner />
        )}
        {lastFailed && <LastFailed at={lastFailed.created_at} error={lastFailed.error} />}
        {editing && saved && (
          <>
            <ScheduleForm
              id={formId}
              cron={cron}
              setCron={setCron}
              keep={keep}
              setKeep={setKeep}
              note={(described) => t("{cron} · 성공한 백업은 직접 만든 것까지 최신 {count}개만 남깁니다.", { cron: described, count: keepN })}
              busy={busy === "sched"}
              dirty={cron.trim() !== saved.cron || keepN !== saved.keep || dest !== saved.dest}
              canEdit={canEdit}
              onCancel={() => setEditing(false)}
              onSave={async () => {
                const input = cron.trim() ? { enabled: true, cron: cron.trim(), retention: keepN, destination_id: dest } : { enabled: false, retention: keepN, destination_id: dest };
                if (await run("sched", () => api.setDbBackupConfig(svc.id, env.id, input))) setEditing(false);
              }}
            >
              <div>
                <span className={LABEL_CLS}>{t("저장 위치")}</span>
                <div className="flex flex-wrap gap-2">
                  <Select value={dest} onChange={(e) => setDest(e.target.value)} aria-label={t("저장 위치")} className="min-w-[200px] flex-1">
                    <option value="">{t("로컬 (AVEN_DATA)")}</option>
                    {(dests.data ?? [])
                      .filter((d) => d.type === "s3")
                      .map((d) => (
                        <option key={d.id} value={d.id}>
                          S3 · {d.name}
                        </option>
                      ))}
                  </Select>
                  <Button variant="outline" onClick={() => setAddDest((a) => !a)} aria-expanded={addDest} {...lock(wsAdmin)}>
                    <Plus /> {t("S3 저장소")}
                  </Button>
                </div>
              </div>
            </ScheduleForm>
            {addDest && <DestinationsEditor onClose={() => setAddDest(false)} />}
          </>
        )}
        {notice && <Notice onDismiss={() => setNotice(null)}>{notice}</Notice>}
        {error ? <ErrorBox error={error} /> : null}
        {backups.error ? (
          <ErrorBox error={backups.error} />
        ) : backups.isPending ? (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        ) : !list.length ? (
          <EmptyBackups>{t("아직 DB 백업이 없습니다.")}</EmptyBackups>
        ) : (
          <ul className="flex flex-col gap-y-2" aria-label={t("DB 백업 목록")}>
            {list.map((b) => (
              <BackupItem
                key={b.id}
                status={b.status}
                at={b.created_at}
                error={b.error}
                details={
                  <>
                    {b.status === "done" && <> · {fmtBytes(b.size_bytes)}</>} · {b.trigger === "schedule" ? t("정기") : t("수동")} · {destName(b.destination_id)}
                  </>
                }
                busy={busy === "del-" + b.id}
                menu={(close) => (
                  <>
                    <MenuItem
                      icon={<RotateCcw />}
                      disabled={restoreOff || b.status !== "done"}
                      reason={canEdit ? undefined : NO_PERM}
                      onSelect={() => {
                        close();
                        restore(b, svc);
                      }}
                    >
                      {t("복원")}
                    </MenuItem>
                    {peers.map((p) => (
                      <MenuItem
                        key={p.id}
                        icon={<RotateCcw />}
                        disabled={restoreOff || b.status !== "done"}
                        reason={canEdit ? undefined : NO_PERM}
                        onSelect={() => {
                          close();
                          restore(b, p);
                        }}
                      >
                        {t("{name}에 복원", { name: p.name })}
                      </MenuItem>
                    ))}
                    <MenuItem
                      icon={<Download />}
                      disabled={!canEdit || b.status !== "done"}
                      reason={canEdit ? undefined : NO_PERM}
                      onSelect={() => {
                        close();
                        download(b);
                      }}
                    >
                      {t("다운로드")}
                    </MenuItem>
                    <MenuItem
                      danger
                      icon={<Trash2 />}
                      disabled={!canEdit || b.status === "running"}
                      reason={canEdit ? undefined : NO_PERM}
                      onSelect={() => {
                        close();
                        confirm({
                          title: t("백업 삭제"),
                          message: t("백업 기록과 저장소의 파일을 지웁니다."),
                          confirmLabel: t("삭제"),
                          danger: true,
                          run: () => run("del-" + b.id, () => api.deleteDbBackup(b.id)),
                        });
                      }}
                    >
                      {t("삭제")}
                    </MenuItem>
                  </>
                )}
              />
            ))}
          </ul>
        )}
      </div>
      {node}
      {typed.node}
    </Card>
  );
}
