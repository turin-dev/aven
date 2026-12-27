"use client";

import Link from "next/link";
import { IntentLink } from "@/components/IntentLink";
import { useEffect, useState, type ReactNode } from "react";
import { usePathname } from "next/navigation";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, BookOpen, CheckCircle2, ChevronRight, Circle, RefreshCw, Rocket } from "lucide-react";
import { api, type Me, type SetupItemID, type SetupStatus } from "@/lib/api";
import { qk, useSystem } from "@/lib/queries";
import { toast } from "@/lib/uiState";
import { GitHubOnboarding } from "./GitHubOnboarding";
import { SelfServiceSetupAction } from "./SelfService";
import { Button, Card, CenterSpinner, CopyButton, CopyField, Dialog, ErrorBox, ToggleRow, cx } from "./ui";
import { t, tr } from "@/lib/i18n";
import { readStorage, writeStorage } from "@/lib/storage";

// 초기 설정 체크리스트(서버 owner 전용, GET /api/owner/setup). 완료 여부는 서버가 계산하고 문구는 여기서 id로 고른다.

export const SETUP_GUIDE_URL = "https://github.com/turin-dev/aven/blob/main/docs/self-hosting.md";

type ItemCopy = { title: string; body: ReactNode; action?: (s: SetupStatus) => ReactNode };

const Env = ({ children }: { children: ReactNode }) => <code className="rounded bg-gray-100 px-1 py-0.5 font-mono text-xs">{children}</code>;
const Go = ({ href, children }: { href: string; children: ReactNode }) => (
  <IntentLink href={href}><Button size="sm">{children}</Button></IntentLink>
);

/** A/AAAA records to create for a host, pointing at this server's public addresses (GET /system). */
function DnsRecords({ host }: { host: string }) {
  const sys = useSystem();
  const d = sys.data;
  if (!d) return null;
  const rows = [
    d.public_ipv4 ? { type: "A", value: d.public_ipv4 } : null,
    d.public_ipv6 ? { type: "AAAA", value: d.public_ipv6 } : null,
  ].filter((r): r is { type: string; value: string } => !!r);
  if (rows.length === 0) return <p className="text-xs text-gray-500">{t("이 서버의 공개 IP를 알 수 없습니다. DNS 레코드는 서버의 공인 IPv4/IPv6로 만드세요.")}</p>;
  return (
    <div className="max-w-xl overflow-hidden rounded-md border border-gray-200 text-xs">
      <div className="grid grid-cols-[56px_minmax(0,1fr)_minmax(0,1fr)_32px] gap-3 border-b border-gray-200 bg-gray-50 px-3 py-1.5 text-gray-500">
        <span>{t("유형")}</span><span>{t("이름")}</span><span>{t("값")}</span><span />
      </div>
      {rows.map((r) => (
        <div key={r.type} className="grid grid-cols-[56px_minmax(0,1fr)_minmax(0,1fr)_32px] items-center gap-3 border-b border-gray-100 px-3 py-1 font-mono last:border-0">
          <span>{r.type}</span>
          <span className="truncate" title={host}>{host}</span>
          <span className="truncate" title={r.value}>{r.value}</span>
          <CopyButton value={r.value} label={t("{type} 레코드 값 복사", { type: r.type })} />
        </div>
      ))}
    </div>
  );
}

const hostOf = (url: string) => {
  try {
    return new URL(url).hostname;
  } catch {
    return "";
  }
};

const COPY: Record<SetupItemID, ItemCopy> = {
  public_url: {
    title: t("공개 URL"),
    body: tr("대시보드, GitHub OAuth·웹훅, agent 설치 명령이 쓰는 주소입니다. {file}의 {env}에 https:// 주소를 넣고 aven-server를 재시작하세요.", {
      file: <Env>/etc/aven/aven.env</Env>,
      env: <Env>AVEN_PUBLIC_URL</Env>,
    }),
    action: (s) => s.server.public_url ? (
      <div className="space-y-2">
        <span className="font-mono text-xs text-gray-500">{s.server.public_url}</span>
        {hostOf(s.server.public_url) && <DnsRecords host={hostOf(s.server.public_url)} />}
      </div>
    ) : null,
  },
  base_domain: {
    title: t("기본 도메인"),
    body: tr("서비스에 자동으로 붙는 {svcDomain} 주소의 뿌리입니다. {baseEnv}을 설정하고 DNS에 와일드카드 레코드({wildcard}의 A/AAAA)를 이 서버로 향하게 하세요.", {
      svcDomain: <Env>{t("서비스.기본도메인")}</Env>,
      baseEnv: <Env>AVEN_BASE_DOMAIN</Env>,
      wildcard: <Env>{t("*.기본도메인")}</Env>,
    }),
    action: (s) => s.server.base_domain ? <DnsRecords host={`*.${s.server.base_domain}`} /> : null,
  },
  owner_account: {
    title: t("개인 owner 계정"),
    body: tr("{admin} 기본 계정은 {password}로 로그인하는 비상용 계정입니다. 내 이메일로 계정을 만들고(사용자·초대) 서버 owner로 지정한 뒤(Owner · 권한) 그 계정으로 작업하세요.", {
      admin: <Env>admin@local</Env>,
      password: <Env>AVEN_ADMIN_PASSWORD</Env>,
    }),
    action: () => <div className="flex gap-2"><Go href="/admin/?section=users">{t("사용자·초대")}</Go><Go href="/admin/?section=owner-access">{t("Owner · 권한")}</Go></div>,
  },
  mfa: {
    title: t("2단계 인증"),
    body: t("지금 로그인한 계정에 OTP 앱이나 패스키를 등록하세요. 서버 owner 계정은 모든 프로젝트를 다룰 수 있으니 꼭 보호해야 합니다."),
    action: () => <Go href="/account/?section=security">{t("계정 › 보안")}</Go>,
  },
  first_project: {
    title: t("첫 프로젝트 배포"),
    body: t("프로젝트를 만들고 GitHub 저장소, Docker 이미지 또는 템플릿으로 서비스를 추가해 배포해 보세요."),
    action: () => <Go href="/projects/">{t("프로젝트|plural")}</Go>,
  },
  github: {
    title: t("GitHub 연동"),
    body: tr("GitHub OAuth App을 만들고 {clientId}, {clientSecret}, 웹훅 비밀값 {webhookSecret}을 설정하면 저장소 선택, 비공개 저장소 배포, push 자동 배포를 쓸 수 있습니다. OAuth App의 callback URL은 아래 주소입니다.", {
      clientId: <Env>AVEN_GITHUB_CLIENT_ID</Env>,
      clientSecret: <Env>AVEN_GITHUB_CLIENT_SECRET</Env>,
      webhookSecret: <Env>AVEN_GITHUB_WEBHOOK_SECRET</Env>,
    }),
    action: (s) => s.server.public_url ? (
      <div className="grid max-w-xl gap-2">
        <div><div className="mb-1 text-xs text-gray-500">OAuth callback URL</div><CopyField value={s.server.github_callback_url} className="w-full" /></div>
        {s.server.github_webhook_url && <div><div className="mb-1 text-xs text-gray-500">{t("웹훅 URL")}</div><CopyField value={s.server.github_webhook_url} className="w-full" /></div>}
      </div>
    ) : null,
  },
  smtp: {
    title: t("메일 발송(SMTP)"),
    body: tr("초대, 비밀번호 재설정, 알림 메일에 필요합니다. {host}, {port}, {username}, {password}, {from}을 설정하세요.", {
      host: <Env>AVEN_SMTP_HOST</Env>,
      port: <Env>AVEN_SMTP_PORT</Env>,
      username: <Env>AVEN_SMTP_USERNAME</Env>,
      password: <Env>AVEN_SMTP_PASSWORD</Env>,
      from: <Env>AVEN_SMTP_FROM</Env>,
    }),
    action: () => <Go href="/admin/?section=notifications">{t("메일 발송 확인")}</Go>,
  },
  backup_destination: {
    title: t("백업 저장소"),
    body: t("데이터베이스 서비스의 설정 › DB 백업에서 S3 호환 저장소를 백업 대상으로 추가하세요. Aven 자체 DB(사용자, 프로젝트, 설정)는 Owner · DB 백업에서 받아 둘 수 있습니다."),
    action: () => <Go href="/admin/?section=owner-backups">{t("Owner · DB 백업")}</Go>,
  },
  self_service: {
    title: t("Aven을 캔버스에서 관리"),
    body: t("aven-server 자신을 Aven 프로젝트의 서비스로 둡니다. 캔버스에서 배포하면 저장소의 새 버전으로 이 서버를 바꾸고, 정상이 되지 않으면 이전 버전으로 되돌립니다. 이 프로젝트는 서버 owner만 볼 수 있습니다."),
    action: () => <SelfServiceSetupAction />,
  },
  node: {
    title: t("서버 노드 추가"),
    body: t("다른 서버에 aven-agent를 설치하면 그 서버에도 서비스를 배치할 수 있습니다. 한 대로 운영한다면 건너뛰어도 됩니다."),
    action: () => <Go href="/admin/?section=nodes">{t("서버 노드")}</Go>,
  },
};

/** 첫 로그인 안내에서 쓰는 한 줄 요약과 바로가기(필수 항목만). 없으면 어드민 › 초기 설정의 해당 항목으로 간다. */
const QUICK: Partial<Record<SetupItemID, { summary: string; href?: string }>> = {
  public_url: { summary: t("대시보드와 GitHub 연동이 쓰는 https:// 주소") },
  base_domain: { summary: t("서비스에 자동으로 붙는 주소의 와일드카드 도메인") },
  owner_account: { summary: t("admin@local 대신 내 이메일로 owner 계정 만들기"), href: "/admin/?section=users" },
  mfa: { summary: t("OTP 앱이나 패스키로 이 계정 보호하기"), href: "/account/?section=security" },
  first_project: { summary: t("저장소, 이미지 또는 템플릿으로 서비스 배포하기"), href: "/projects/" },
};

export function useSetupStatus(enabled = true) {
  return useQuery({ queryKey: qk.setupStatus, queryFn: api.setupStatus, enabled, staleTime: 30_000 });
}

function useDismiss() {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const set = async (dismissed: boolean) => {
    setBusy(true);
    try {
      await api.setSetupDismissed(dismissed);
      await qc.invalidateQueries({ queryKey: qk.setupStatus });
      return true;
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), "error");
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { busy, set };
}

function Check({ done }: { done: boolean }) {
  return done
    ? <CheckCircle2 className="size-4 shrink-0 text-success" aria-label={t("완료")} />
    : <Circle className="size-4 shrink-0 text-gray-400" aria-label={t("남음")} />;
}

/* ── 어드민 › 초기 설정 ─────────────────────────────────────────────── */

export function SetupChecklist() {
  const query = useSetupStatus();
  const dismiss = useDismiss();
  const s = query.data;
  const next = s?.items.find((i) => !i.optional && !i.done) ?? s?.items.find((i) => !i.done);
  const total = s?.items.length ?? 0;
  const doneAll = s?.items.filter((i) => i.done).length ?? 0;
  const section = (title: string, items: SetupStatus["items"]) => (
    <Card title={title} flush>
      <ul className="divide-y divide-gray-100">
        {items.map((it) => {
          const c = COPY[it.id];
          const action = c.action?.(s!);
          const isNext = next?.id === it.id;
          return (
            <li key={it.id} id={`setup-${it.id}`} className={cx("flex gap-3 px-5 py-4", isNext && "bg-pink-50/60 dark:bg-pink-950/20")} aria-current={isNext ? "step" : undefined}>
              <div className="pt-0.5"><Check done={it.done} /></div>
              <div className="min-w-0 flex-1 space-y-2">
                <div className={cx("flex flex-wrap items-center gap-2 text-sm font-medium", it.done && "text-gray-500")}>
                  {c.title}
                  {isNext && <span className="rounded bg-pink-100 px-1.5 py-0.5 text-xs font-medium text-pink-600">{t("다음 단계")}</span>}
                  {it.done && <span className="text-xs font-normal text-success">{t("완료")}</span>}
                </div>
                <p className="text-sm text-gray-600">{c.body}</p>
                {action && <div>{action}</div>}
              </div>
            </li>
          );
        })}
      </ul>
    </Card>
  );
  return (
    <div className="space-y-8">
      <Card
        title={<span className="flex items-center gap-2"><Rocket className="size-4 text-pink-600" />{t("초기 설정")}</span>}
        description={t("새로 설치한 Aven 서버를 운영할 준비가 됐는지 확인합니다.")}
        action={<Button size="sm" loading={query.isFetching} onClick={() => void query.refetch()}><RefreshCw className="size-3.5" />{t("새로고침")}</Button>}
        footerNote={s?.complete ? t("필수 항목을 모두 마쳤습니다.") : undefined}
        footer={<a href={SETUP_GUIDE_URL} target="_blank" rel="noreferrer"><Button size="sm"><BookOpen className="size-3.5" />{t("설치 가이드")}</Button></a>}
      >
        {s && (
          <div className="mb-5 space-y-2">
            <div className="flex flex-wrap items-baseline justify-between gap-2 text-sm">
              <span className="font-medium tabular-nums">{t("필수 {done}/{total}", { done: s.required_done, total: s.required })}</span>
              <span className="text-xs tabular-nums text-gray-500">{t("전체 {done}/{total} 완료", { done: doneAll, total })}</span>
            </div>
            <div role="progressbar" aria-label={t("필수 항목 진행률")} aria-valuemin={0} aria-valuemax={s.required} aria-valuenow={s.required_done} className="h-2 overflow-hidden rounded-full bg-gray-100">
              <div className={cx("h-full rounded-full transition-[width] duration-500 motion-reduce:transition-none", s.complete ? "bg-green-500" : "bg-pink-500")} style={{ width: `${s.required ? (s.required_done / s.required) * 100 : 100}%` }} />
            </div>
            {next && (
              <a href={`#setup-${next.id}`} className="inline-block text-sm text-pink-600 hover:underline">
                {t("다음 단계: {title}", { title: COPY[next.id].title })}
              </a>
            )}
          </div>
        )}
        {s && (
          <ToggleRow
            label={t("로그인할 때 초기 설정 안내 띄우기")}
            description={t("필수 항목이 남아 있는 동안 서버 owner에게 한 번씩 보여 줍니다.")}
            checked={!s.dismissed}
            disabled={dismiss.busy}
            onChange={(on) => void dismiss.set(!on)}
          />
        )}
      </Card>
      <ErrorBox error={query.error} />
      {!s ? query.isPending && <CenterSpinner /> : <>
        {section(t("필수"), s.items.filter((i) => !i.optional))}
        {section(t("선택"), s.items.filter((i) => i.optional))}
      </>}
    </div>
  );
}

/* ── 첫 로그인 안내 ─────────────────────────────────────────────────── */

const laterKey = "aven.setup-onboarding.later";

/**
 * 서버 owner가 로그인했을 때 필수 초기 설정이 남아 있으면 한 번 안내한다. "나중에"는 이 브라우저 세션 동안만,
 * "다시 보지 않기"는 서버에 저장해 모든 owner에게 다시 띄우지 않는다(어드민 › 초기 설정에서 다시 켤 수 있다).
 * 이 안내가 뜨지 않을 때만 GitHub 연결 안내를 보여 줘서 두 창이 겹치지 않게 한다.
 */
export function FirstRunOnboarding({ me }: { me: Me | undefined }) {
  const pathname = usePathname() || "/";
  const eligible = !!me && me.auth === "session" && me.instance_owner === true && !me.mfa_setup_required && !me.view_as;
  const query = useSetupStatus(eligible);
  const dismiss = useDismiss();
  const [later, setLater] = useState(() => readStorage(laterKey, "sessionStorage") === "1");
  const s = query.data;
  const open = eligible && !!s && !s.complete && !s.dismissed && !later && !pathname.startsWith("/admin") && !pathname.startsWith("/account");
  // Closing this dialog used to pop the GitHub one straight after: two modals in a row on the first
  // login. Once this one has been shown, the GitHub hint waits for the next page load.
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (open) setShown(true);
  }, [open]);
  if (eligible && (query.isPending || open)) {
    const close = () => {
      writeStorage(laterKey, "1", "sessionStorage");
      setLater(true);
    };
    if (!s) return null;
    const required = s.items.filter((i) => !i.optional);
    const todo = required.filter((i) => !i.done);
    const done = required.filter((i) => i.done);
    return (
      <Dialog
        open={open}
        onClose={close}
        title={t("Aven 초기 설정")}
        description={t("운영을 시작하기 전에 필수 항목 {remaining}개만 마치면 됩니다.", { remaining: todo.length })}
        footer={
          <>
            <Button loading={dismiss.busy} onClick={async () => { if (await dismiss.set(true)) close(); }}>{t("다시 보지 않기")}</Button>
            <Button variant="ghost" onClick={close}>{t("나중에")}</Button>
            <IntentLink href="/admin/?section=setup" onClick={close}><Button variant="primary">{t("초기 설정 열기")}<ArrowRight className="size-3.5" /></Button></IntentLink>
          </>
        }
      >
        <div className="space-y-5">
          <div className="space-y-1.5">
            <div className="flex items-baseline justify-between text-xs">
              <span className="font-medium text-foreground">{t("필수 항목")}</span>
              <span className="tabular-nums text-gray-500">{t("{done}/{total} 완료", { done: s.required_done, total: s.required })}</span>
            </div>
            <div role="progressbar" aria-label={t("필수 항목 진행률")} aria-valuemin={0} aria-valuemax={s.required} aria-valuenow={s.required_done} className="flex gap-1">
              {required.map((it) => (
                <div key={it.id} className={cx("h-1.5 flex-1 rounded-full", it.done ? "bg-pink-500" : "bg-gray-200")} />
              ))}
            </div>
          </div>
          <ol className="space-y-2">
            {todo.map((it, i) => {
              const q = QUICK[it.id];
              return (
                <li key={it.id}>
                  <Link
                    href={q?.href ?? `/admin/?section=setup#setup-${it.id}`}
                    onClick={close}
                    className={cx(
                      "group flex items-center gap-3 rounded-lg border px-4 py-3 transition-colors",
                      i === 0 ? "border-pink-200 bg-pink-50/60 hover:bg-pink-50 dark:border-pink-900 dark:bg-pink-950/20" : "border-gray-200 hover:bg-gray-50",
                    )}
                  >
                    <span className={cx("grid size-6 shrink-0 place-items-center rounded-full text-xs font-semibold tabular-nums", i === 0 ? "bg-pink-500 text-white" : "bg-gray-100 text-gray-600")}>{i + 1}</span>
                    <span className="min-w-0 flex-1">
                      <span className="block text-sm font-medium text-foreground">{COPY[it.id].title}</span>
                      {q && <span className="block text-xs text-gray-500">{q.summary}</span>}
                    </span>
                    <ChevronRight className="size-4 shrink-0 text-gray-400 transition-transform group-hover:translate-x-0.5" />
                  </Link>
                </li>
              );
            })}
          </ol>
          {done.length > 0 && (
            <p className="flex items-start gap-2 text-xs text-gray-500">
              <CheckCircle2 className="mt-px size-3.5 shrink-0 text-success" aria-hidden />
              <span>{t("완료: {items}", { items: done.map((i) => COPY[i.id].title).join(" · ") })}</span>
            </p>
          )}
          <div className="border-t border-gray-100 pt-3 text-xs text-gray-500">
            {t("언제든 어드민 › 초기 설정에서 다시 볼 수 있습니다.")}{" "}
            <button
              type="button"
              disabled={dismiss.busy}
              onClick={async () => { if (await dismiss.set(true)) close(); }}
              className="text-gray-500 underline underline-offset-2 hover:text-foreground disabled:opacity-50"
            >
              {t("다시 보지 않기")}
            </button>
          </div>
        </div>
      </Dialog>
    );
  }
  return <GitHubOnboarding me={shown ? undefined : me} />;
}
