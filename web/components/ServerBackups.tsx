"use client";

import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CloudUpload, Download } from "lucide-react";
import { api, type BackupDestination, type ServerBackup, type ServerBackupKeyMode, type ServerBackups } from "@/lib/api";
import { qk } from "@/lib/queries";
import { cronError, describeCron } from "@/lib/cron";
import { fmtBytes, fmtRelative, fmtTime } from "@/lib/format";
import { restoreCommand } from "@/lib/serverBackups";
import { toast } from "@/lib/uiState";
import { t, tr } from "@/lib/i18n";
import { serverBackupStaleText, useServerBackups } from "./ServerBackupBanner";
import { DESTS, DestinationsEditor } from "./panel/BackupsTab";
import { Badge, Button, Card, CenterSpinner, CopyField, Disclosure, ErrorBox, Field, Input, Segmented, Select, ToggleRow, useConfirm } from "./ui";

// 제어 평면(aven.db, 키, agent CA, 서버 설정)의 정기 원격 백업. 서버 owner만 본다(api/serverbackups.go).

const MIN_PASSPHRASE = 12;

export function ServerBackupsSettings() {
  const q = useServerBackups();
  const dests = useQuery({ queryKey: DESTS, queryFn: api.backupDestinations });
  if (q.error || dests.error) return <ErrorBox error={q.error ?? dests.error} />;
  if (!q.data || !dests.data) return <CenterSpinner />;
  const s3 = dests.data.filter((d) => d.type === "s3");
  return (
    <>
      <ScheduleCard data={q.data} dests={s3} />
      <HistoryCard data={q.data} dests={s3} />
    </>
  );
}

function ScheduleCard({ data, dests }: { data: ServerBackups; dests: BackupDestination[] }) {
  const qc = useQueryClient();
  const c = data.config;
  const s = data.status;
  const [draft, setDraft] = useState(c);
  const [dirty, setDirty] = useState(false);
  const [pass, setPass] = useState("");
  const [again, setAgain] = useState("");
  const [saved, setSaved] = useState(!!c.master_key_saved_at);
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState<"save" | "run" | null>(null);
  const [error, setError] = useState<unknown>(null);
  // 주기적으로 다시 읽을 때 편집 중인 값을 덮어쓰지 않는다.
  useEffect(() => {
    if (dirty) return;
    setDraft(c);
    setSaved(!!c.master_key_saved_at);
  }, [c, dirty]);
  const set = (v: Partial<typeof draft>) => {
    setDraft((p) => ({ ...p, ...v }));
    setDirty(true);
  };

  const byPass = draft.key_mode === "passphrase";
  const keepsPass = c.key_mode === "passphrase" && c.has_passphrase;
  const badCron = cronError(draft.cron);
  const shortPass = pass !== "" && [...pass].length < MIN_PASSPHRASE;
  const mismatch = again !== "" && pass !== again;
  const ready = !badCron && draft.retention >= 1 && draft.retention <= 365 && dests.some((d) => d.id === draft.destination_id)
    && (byPass ? (pass === "" ? keepsPass : !shortPass && pass === again) : saved);

  const act = async (key: "save" | "run", f: () => Promise<unknown>, done: string) => {
    setBusy(key);
    setError(null);
    try {
      await f();
      toast(done, "success");
      await Promise.all([qc.invalidateQueries({ queryKey: qk.serverBackups }), qc.invalidateQueries({ queryKey: qk.audit })]);
      return true;
    } catch (e) {
      setError(e);
      return false;
    } finally {
      setBusy(null);
    }
  };
  const save = async () => {
    const ok = await act("save", () => api.setServerBackupConfig({
      enabled: draft.enabled, cron: draft.cron, retention: draft.retention, destination_id: draft.destination_id, key_mode: draft.key_mode,
      ...(byPass ? { passphrase: pass } : { master_key_saved: saved }),
    }), t("서버 백업 설정을 저장했습니다"));
    if (!ok) return;
    setPass("");
    setAgain("");
    setDirty(false);
  };

  return (
    <Card
      title={<span className="flex items-center gap-2"><CloudUpload className="size-4" />{t("원격 서버 백업")}</span>}
      description={t("Aven DB와 agent 인증서, 서버 설정을 암호화해 이 서버 밖의 S3 저장소에 정기적으로 올립니다. 서비스 데이터(볼륨, 데이터베이스)는 들어가지 않습니다.")}
      action={<Button size="sm" variant="outline" loading={busy === "run" || s.running} disabled={dirty || !c.destination_id}
        title={dirty ? t("먼저 바꾼 설정을 저장하세요") : undefined}
        onClick={() => void act("run", api.startServerBackup, t("서버 백업을 시작했습니다"))}>{t("지금 백업")}</Button>}
      footer={<Button variant="primary" size="sm" loading={busy === "save"} disabled={!ready || (!dirty && s.stale_reason !== "restored")} onClick={() => void save()}>{t("저장")}</Button>}
      footerNote={s.running ? t("백업하는 중…") : s.next_run_at ? t("다음 백업 {time}", { time: fmtTime(s.next_run_at) }) : undefined}
    >
      <div className="space-y-5">
        {s.stale && <div role="alert" className="flex items-start gap-3 rounded-md bg-warn-surface p-3 text-sm text-warn"><AlertTriangle className="mt-0.5 size-4 shrink-0" /><span>{serverBackupStaleText(s)}</span></div>}
        <ToggleRow label={t("정기 백업")} description={t("예정 시각을 6시간 넘기도록 성공한 백업이 없으면 서버 owner에게 알립니다.")} checked={draft.enabled} onChange={(enabled) => set({ enabled })} />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("일정 (UTC cron)")} error={badCron ?? undefined} hint={badCron ? undefined : describeCron(draft.cron)}>
            <Input value={draft.cron} onChange={(e) => set({ cron: e.target.value })} className="font-mono" spellCheck={false} />
          </Field>
          <Field label={t("보관할 백업 수")} hint={t("성공한 백업이 이 수를 넘으면 오래된 것부터 저장소에서 지웁니다.")}>
            <Input type="number" min={1} max={365} value={String(draft.retention)} onChange={(e) => set({ retention: Number(e.target.value) })} />
          </Field>
        </div>
        <div className="space-y-2">
          <Field label={t("백업 저장소")} hint={dests.length === 0 ? t("S3 호환 저장소를 먼저 추가하세요.") : undefined}>
            <Select value={draft.destination_id} onChange={(e) => set({ destination_id: e.target.value })} disabled={dests.length === 0} aria-label={t("백업 저장소")}>
              <option value="">{t("저장소 선택")}</option>
              {dests.map((d) => <option key={d.id} value={d.id}>{d.name + " (" + d.bucket + ")"}</option>)}
            </Select>
          </Field>
          {adding ? <DestinationsEditor onClose={() => setAdding(false)} /> : <Button size="sm" variant="outline" onClick={() => setAdding(true)}>{t("S3 호환 저장소 추가")}</Button>}
        </div>
        <div className="space-y-3">
          <Segmented<ServerBackupKeyMode> label={t("복구 방식")} value={draft.key_mode} onChange={(key_mode) => set({ key_mode })}
            options={[{ value: "passphrase", label: t("복구 암호") }, { value: "master_key", label: t("master.key 따로 보관") }]} />
          {byPass ? (
            <>
              <p className="text-xs leading-[18px] text-gray-600">{t("복구 암호로 백업 전체를 암호화하고 master.key도 그 안에 넣습니다. 새 서버에서 백업 파일과 이 암호만 있으면 복원할 수 있습니다. 암호는 서버에 저장하지 않으며 잊으면 되찾을 수 없으니 비밀번호 관리자처럼 이 서버 밖에 보관하세요.")}</p>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={keepsPass ? t("새 복구 암호") : t("복구 암호")} error={shortPass ? t("{n}자 이상이어야 합니다", { n: MIN_PASSPHRASE }) : undefined}
                  hint={keepsPass ? t("비워 두면 지금 암호를 유지합니다. 이미 만든 백업은 그때의 암호로만 열립니다.") : t("{n}자 이상", { n: MIN_PASSPHRASE })}>
                  <Input type="password" autoComplete="new-password" value={pass} onChange={(e) => { setPass(e.target.value); setDirty(true); }} />
                </Field>
                <Field label={t("복구 암호 확인")} error={mismatch ? t("암호가 서로 다릅니다") : undefined}>
                  <Input type="password" autoComplete="new-password" value={again} onChange={(e) => { setAgain(e.target.value); setDirty(true); }} />
                </Field>
              </div>
            </>
          ) : (
            <div role="note" className="space-y-3 rounded-md bg-warn-surface p-3 text-sm text-warn">
              <p>{tr("백업에 {key}가 들어가지 않습니다. 이 파일을 서버 밖에 따로 보관하지 않으면 서버를 잃었을 때 백업을 열 수 없습니다.", { key: <span className="font-mono">master.key</span> })}</p>
              <CopyField value={"sudo cat " + (data.data_dir || "/var/lib/aven") + "/master.key"} label={t("master.key를 보는 명령")} />
              <label className="flex cursor-pointer items-start gap-2">
                <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-pink-500" checked={saved} onChange={(e) => { setSaved(e.target.checked); setDirty(true); }} />
                <span>{t("master.key(지문 {id})를 이 서버 밖의 안전한 곳에 보관했습니다", { id: s.master_key_id })}</span>
              </label>
            </div>
          )}
        </div>
        <ErrorBox error={error} />
      </div>
    </Card>
  );
}

const STATUS = {
  running: { tone: "info", label: t("진행 중") },
  done: { tone: "success", label: t("완료") },
  failed: { tone: "danger", label: t("실패") },
} as const;

function HistoryCard({ data, dests }: { data: ServerBackups; dests: BackupDestination[] }) {
  const qc = useQueryClient();
  const { confirm, node } = useConfirm();
  return (
    <Card title={t("원격 백업 기록")} flush>
      {node}
      {data.runs.length === 0 ? <p className="p-5 text-sm text-gray-500">{t("원격 백업이 없습니다.")}</p> : (
        <ul className="divide-y divide-gray-200" aria-label={t("원격 백업 기록")}>
          {data.runs.map((b) => (
            <li key={b.id} className="space-y-2 px-4 py-3 text-sm">
              <div className="flex flex-wrap items-center gap-3">
                <Badge tone={STATUS[b.status].tone}>{STATUS[b.status].label}</Badge>
                <div className="min-w-0 flex-1">
                  <div title={fmtTime(b.created_at)}>{fmtRelative(b.created_at)} <span className="text-gray-500">· {b.trigger === "schedule" ? t("정기") : t("수동")}</span></div>
                  <div className="truncate text-xs tabular-nums text-gray-500">
                    {b.status === "done" && fmtBytes(b.size_bytes) + " · "}{dests.find((d) => d.id === b.destination_id)?.name ?? b.destination_id} · {b.key_mode === "passphrase" ? t("복구 암호") : t("master.key 필요")}
                  </div>
                </div>
                {b.status === "done" && <a href={api.serverBackupUrl(b.id)} download className="inline-flex h-[26px] items-center gap-1.5 rounded-md px-1.5 text-xs text-foreground hover:bg-gray-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-gray-600"><Download className="size-3.5 text-gray-500" />{t("내려받기")}</a>}
                {b.status !== "running" && <Button size="sm" variant="ghost" onClick={() => confirm({
                  title: t("백업 삭제"), danger: true, confirmLabel: t("삭제"),
                  message: <p>{b.status === "done" ? t("{time}에 만든 서버 백업을 저장소에서도 지웁니다. 되돌릴 수 없습니다.", { time: fmtTime(b.created_at) }) : t("실패한 백업 기록을 지웁니다.")}</p>,
                  run: async () => {
                    await api.deleteServerBackup(b.id);
                    await qc.invalidateQueries({ queryKey: qk.serverBackups });
                  },
                })}>{t("삭제")}</Button>}
              </div>
              {b.error && <p className="whitespace-pre-line break-words text-xs text-danger">{b.error}</p>}
              {b.warning && <p className="whitespace-pre-line break-words text-xs text-warn">{b.warning}</p>}
              {b.status === "done" && <RestoreHelp b={b} dest={dests.find((d) => d.id === b.destination_id)} />}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function RestoreHelp({ b, dest }: { b: ServerBackup; dest: BackupDestination | undefined }) {
  return (
    <Disclosure label={t("복원 방법")}>
      <div className="space-y-2 text-xs leading-[18px] text-gray-600">
        <p>{t("새 서버에 Aven을 설치하고 aven-server를 멈춘 뒤 실행합니다. S3 키는 AVEN_RESTORE_S3_ACCESS_KEY와 AVEN_RESTORE_S3_SECRET_KEY 환경 변수로 전달하세요. 서버를 잃으면 이 화면도 볼 수 없으니 저장소 주소와 S3 키도 서버 밖에 보관하세요.")}</p>
        <CopyField value={restoreCommand(b, dest)} label={t("복원 명령")} />
      </div>
    </Disclosure>
  );
}
