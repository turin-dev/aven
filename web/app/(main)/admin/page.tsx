"use client";

import Link from "next/link";
import dynamic from "next/dynamic";
import { Suspense, useEffect, useRef } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { AppWindow, Bell, Cloud, Building2, Crown, DatabaseBackup, Gauge, KeyRound, LayoutDashboard, Rocket, MonitorSmartphone, ScrollText, Server, ShieldCheck, SlidersHorizontal, Sparkles, UserCog, Users } from "lucide-react";
import type { AdminCapID, Me } from "@/lib/api";
import { useMe } from "@/lib/queries";
import { useCtxHref } from "@/lib/nav";
import { GuardrailsSettings } from "@/components/AccessControlsSettings";
import { WorkspaceTwoFactorSetting } from "@/components/WorkspaceTwoFactorSetting";
import { AdminOverview, AdminWorkspaces, type AdminSectionHref } from "@/components/AdminOverview";
import { SetupChecklist } from "@/components/SetupChecklist";
import { SettingsNav, focusHeading, type NavItem, type SearchEntry } from "@/components/SettingsNav";
import { Card, CenterSpinner, ErrorBox, PageBody, PageShell, Spinner } from "@/components/ui";
import { t } from "@/lib/i18n";

// Infrequently opened tools load when their section is selected.
const InstanceUsers = dynamic(() => import("@/components/MembersSettings").then(m => m.InstanceUsers), { loading: CenterSpinner });
const AuditLog = dynamic(() => import("@/components/MembersSettings").then(m => m.AuditLog), { loading: CenterSpinner });
const SAMLSettings = dynamic(() => import("@/components/SAMLSettings").then(m => m.SAMLSettings), { loading: CenterSpinner });
const OAuthAppsSection = dynamic(() => import("@/components/OAuthSettings").then(m => m.OAuthAppsSection), { loading: CenterSpinner });
const NotificationChannels = dynamic(() => import("@/components/NotificationSettings").then(m => m.NotificationChannels), { loading: CenterSpinner });
const SmtpStatus = dynamic(() => import("@/components/NotificationSettings").then(m => m.SmtpStatus), { loading: CenterSpinner });
const NodesView = dynamic(() => import("@/components/nodes/NodesView").then(m => m.NodesView), { loading: CenterSpinner });
const AgentSettings = dynamic(() => import("@/components/AgentSettings").then(m => m.AgentSettings), { loading: CenterSpinner });
const SystemStatus = dynamic(() => import("@/components/SystemStatus").then(m => m.SystemStatus), { loading: CenterSpinner });
const ResourceLimitsSettings = dynamic(() => import("@/components/ResourceLimitsSettings").then(m => m.ResourceLimitsSettings), { loading: CenterSpinner });
const CloudflareSettings = dynamic(() => import("@/components/CloudflareSettings").then(m => m.CloudflareSettings), { loading: CenterSpinner });
const OwnerAccess = dynamic(() => import("@/components/OwnerSettings").then(m => m.OwnerAccess), { loading: CenterSpinner });
const OwnerBackups = dynamic(() => import("@/components/OwnerSettings").then(m => m.OwnerBackups), { loading: CenterSpinner });
const OwnerControl = dynamic(() => import("@/components/OwnerSettings").then(m => m.OwnerControl), { loading: CenterSpinner });
const OwnerSessions = dynamic(() => import("@/components/OwnerSettings").then(m => m.OwnerSessions), { loading: CenterSpinner });

type AdminGroup = { label: string | null; owner?: true; items: (NavItem<string> & { cap?: AdminCapID })[] };
const GROUPS: AdminGroup[] = [
  { label: null, items: [{ id: "overview", label: t("전체 현황"), icon: <LayoutDashboard /> }] },
  { label: t("계정·접근"), items: [
    { id: "users", label: t("사용자·초대"), icon: <Users />, cap: "users" },
    { id: "workspaces", label: t("작업 공간|plural"), icon: <Building2 /> },
    { id: "security", label: t("보안"), icon: <ShieldCheck />, cap: "security" },
    { id: "sso", label: "SAML SSO", icon: <KeyRound />, cap: "sso" },
    { id: "oauth-apps", label: t("OAuth 앱"), icon: <AppWindow />, cap: "oauth_apps" },
  ] },
  { label: t("인프라"), items: [
    { id: "system", label: t("시스템 상태"), icon: <Gauge /> },
    { id: "nodes", label: t("서버 노드"), icon: <Server />, cap: "nodes" },
    { id: "resources", label: t("자원 제한"), icon: <SlidersHorizontal />, cap: "resources" },
  ] },
  { label: t("운영"), items: [
    { id: "notifications", label: t("전체 알림"), icon: <Bell />, cap: "notifications" },
    { id: "audit", label: t("감사 기록"), icon: <ScrollText />, cap: "audit" },
    { id: "agent", label: "Aven Agent", icon: <Sparkles />, cap: "agent" },
  ] },
  { label: t("서버 owner"), owner: true, items: [
    { id: "setup", label: t("초기 설정"), icon: <Rocket /> },
    { id: "owner", label: t("점검·제어"), icon: <Crown /> },
    { id: "owner-access", label: t("권한"), icon: <UserCog /> },
    { id: "owner-sessions", label: t("세션·토큰"), icon: <MonitorSmartphone /> },
    { id: "owner-backups", label: t("DB 백업"), icon: <DatabaseBackup /> },
    { id: "owner-cloudflare", label: "Cloudflare", icon: <Cloud /> },
  ] },
];

// Bookmarkable card IDs stay the same when the interface language changes.
const SEARCH: (SearchEntry<string> & { key: string })[] = [
  { section: "overview", key: "attention", title: t("확인이 필요한 항목"), keywords: "errors failures" },
  { section: "overview", key: "health", title: t("서버 상태"), keywords: "docker proxy disk" },
  { section: "overview", key: "node-usage", title: t("노드 사용량"), keywords: "cpu memory disk" },
  { section: "users", key: "invites", title: t("대기 중인 초대"), keywords: "invitations" },
  { section: "workspaces", key: "inventory", title: t("전체 작업 공간"), keywords: "workspace inventory projects" },
  { section: "resources", key: "limits", title: t("자원 제한"), keywords: "quota cpu memory volume" },
  { section: "security", key: "mfa", title: t("2FA 요구"), keywords: t("2단계 인증") + " mfa totp passkeys" },
  { section: "security", key: "guardrails", title: t("가드레일"), keywords: "policies domains tcp proxy" },
  { section: "security", key: "sources", title: t("승인된 출처"), keywords: "github organizations" },
  { section: "sso", key: "provider", title: "Identity Provider", keywords: "idp metadata xml" },
  { section: "sso", key: "domains", title: t("검증된 이메일 도메인"), keywords: "sso dns txt" },
  { section: "oauth-apps", key: "clients", title: t("등록한 앱"), keywords: "client id secret" },
  { section: "notifications", key: "smtp", title: t("메일 (SMTP)"), keywords: "email delivery" },
  { section: "agent", key: "model", title: t("모델 제공자"), keywords: "llm endpoint api key" },
  { section: "setup", key: "required", title: t("필수"), keywords: "owner setup checklist" },
  { section: "owner", key: "maintenance", title: t("점검 모드"), keywords: "owner maintenance" },
  { section: "owner-access", key: "permissions", title: t("서버 관리자 권한 범위"), keywords: "owner permissions capabilities" },
  { section: "owner-sessions", key: "tokens", title: t("전체 세션·API 토큰"), keywords: "owner login sessions tokens" },
  { section: "owner-backups", key: "server-backups", title: t("원격 서버 백업"), keywords: "s3 offsite disaster recovery schedule passphrase" },
  { section: "owner-backups", key: "backups", title: t("백업 목록"), keywords: "owner database backup" },
  { section: "owner-cloudflare", key: "sync", title: t("동기화 상태"), keywords: "owner cloudflare dns" },
];

function AdminSections({ me }: { me: Me }) {
  const params = useSearchParams();
  const router = useRouter();
  const href = useCtxHref();
  const content = useRef<HTMLDivElement>(null);
  const groups = GROUPS.filter((g) => !g.owner || me.instance_owner === true)
    .map((g) => ({ label: g.label, items: g.items.filter((n) => !n.cap || !me.admin_caps || me.admin_caps.includes(n.cap)) }))
    .filter((g) => g.items.length > 0);
  const visible = new Set(groups.flatMap((g) => g.items.map((n) => n.id)));
  const index = SEARCH.filter((entry) => visible.has(entry.section));
  const requested = params.get("section") ?? "overview";
  const section = visible.has(requested) ? requested : "overview";
  const focusKey = params.get("focus");
  const target = index.find((entry) => entry.section === requested && entry.key === focusKey);
  const pickerTarget = useRef<typeof target>(undefined);

  const sectionHref: AdminSectionHref = (id, extra) => {
    if (!visible.has(id)) return undefined;
    return href("/admin/", {
      ...(id === requested ? Object.fromEntries(params) : {}),
      section: id === "overview" ? null : id,
      focus: null,
      ...extra,
    });
  };

  const navigate = (id: string, title?: string) => {
    const hit = index.find((entry) => entry.section === id && entry.title === title);
    if (id === requested && (hit?.key ?? null) === focusKey) return;
    const next = sectionHref(id, { focus: hit?.key });
    if (next) {
      pickerTarget.current = hit;
      router.push(next, { scroll: false });
    }
  };

  useEffect(() => {
    const root = content.current;
    // The picker focuses its own choices. Direct links, reloads and history also need to reach the card.
    const fromPicker = target === pickerTarget.current;
    pickerTarget.current = undefined;
    if (!root || !target || fromPicker || focusHeading(root, target.title)) return;
    const observer = new MutationObserver(() => {
      if (focusHeading(root, target.title)) observer.disconnect();
    });
    const stop = () => observer.disconnect();
    root.addEventListener("focusin", stop, { once: true });
    observer.observe(root, { childList: true, subtree: true, characterData: true });
    return () => {
      observer.disconnect();
      root.removeEventListener("focusin", stop);
    };
  }, [target]);

  return (
    <SettingsNav label={t("어드민 메뉴")} searchLabel={t("어드민 검색")} groups={groups} index={index} value={section} onChange={navigate}>
      <div ref={content}>
        {section === "overview" ? <AdminOverview sectionHref={sectionHref} />
          : section === "users" ? <InstanceUsers />
          : section === "workspaces" ? <AdminWorkspaces sectionHref={sectionHref} />
          : section === "resources" ? <ResourceLimitsSettings />
          : section === "nodes" ? <NodesView />
          : section === "security" ? (
            <div className="space-y-8">
              <div role="group" aria-label={t("2FA 요구")} data-settings-target={t("2FA 요구")}><WorkspaceTwoFactorSetting /></div>
              <GuardrailsSettings />
            </div>
          )
          : section === "sso" ? <SAMLSettings />
          : section === "oauth-apps" ? <OAuthAppsSection />
          : section === "notifications" ? (
            <><NotificationChannels pid={null} canEdit title={t("서버 전체 알림")} /><SmtpStatus /></>
          )
          : section === "audit" ? <AuditLog />
          : section === "agent" ? <AgentSettings />
          : section === "setup" ? <SetupChecklist />
          : section === "owner" ? <OwnerControl />
          : section === "owner-access" ? <OwnerAccess />
          : section === "owner-sessions" ? <OwnerSessions />
          : section === "owner-backups" ? <OwnerBackups />
          : section === "owner-cloudflare" ? <CloudflareSettings />
          : <SystemStatus />}
      </div>
    </SettingsNav>
  );
}

function AdminInner() {
  const me = useMe();
  const href = useCtxHref();
  const projectsHref = href("/projects/");

  useEffect(() => {
    document.title = t("어드민") + " · aven";
    return () => { document.title = "aven"; };
  }, []);

  // Do not mount management components or fetch their data before authorization.
  if (me.isPending) return <PageShell title={t("어드민")}><PageBody><Spinner /></PageBody></PageShell>;
  if (me.error) return <PageShell title={t("어드민")}><PageBody><ErrorBox error={me.error} /></PageBody></PageShell>;
  if (!me.data?.instance_admin) {
    return (
      <PageShell title={t("어드민")}>
        <PageBody>
          <Card title={t("서버 관리자만 접근할 수 있습니다")}>
            <Link href={projectsHref} className="text-sm text-pink-600 hover:underline">{t("프로젝트로 돌아가기")}</Link>
          </Card>
        </PageBody>
      </PageShell>
    );
  }

  return (
    <div className="flex min-h-full min-w-0 flex-col bg-background">
      <AdminSections me={me.data} />
    </div>
  );
}

export default function AdminPage() {
  return <Suspense fallback={<Spinner />}><AdminInner /></Suspense>;
}
