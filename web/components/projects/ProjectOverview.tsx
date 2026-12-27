import { useState } from "react";
import Link from "next/link";
import { ArrowUpRight, GitBranch } from "lucide-react";
import { relTime } from "@/components/InboxMenu";
import { ServiceIcon } from "@/components/ServiceIcon";
import { STATUS_LABEL, statusTone } from "@/components/StatusBadge";
import { dateLocale, t } from "@/lib/i18n";
import { withCtx } from "@/lib/nav";
import type { projectOverview, ServiceTarget } from "@/lib/projectOverview";

type Overview = ReturnType<typeof projectOverview>;

export function ProjectSummary({ overview, count, favorites, attention, onAttention }: {
  overview: Overview;
  count: number;
  favorites: number;
  attention: boolean;
  onAttention: () => void;
}) {
  const { pending, error, buckets, total, online, healthy, failed } = overview;
  const unknown = pending || error;
  const metrics: [string, number, string][] = [
    [t("프로젝트|plural"), count, t("즐겨찾기 {count}개", { count: favorites })],
    [t("서비스"), total, t("버킷 {count}개", { count: buckets })],
    [t("온라인"), online, t("슬립 또는 예약 {count}개", { count: healthy - online })],
    [t("확인 필요"), failed, t("실패 · 크래시")],
  ];
  return (
    <dl className="project-metrics">
      {metrics.map(([label, value, hint], i) => (
        <div key={label}>
          <dt>
            {i === 3 && (attention || (failed > 0 && !unknown)) ? (
              <button type="button" onClick={onAttention} aria-pressed={attention}
                className="inline-flex cursor-pointer items-center gap-1 hover:underline aria-pressed:text-pink-600">
                {label}<ArrowUpRight size={14} aria-hidden />
              </button>
            ) : label}
          </dt>
          <dd className={i === 3 && failed && !unknown ? "text-red-600" : undefined}>{i > 0 && unknown ? "—" : value}</dd>
          <dd>{i > 0 && unknown ? (error ? t("상태를 불러오지 못했습니다") : t("불러오는 중")) : hint}</dd>
        </div>
      ))}
    </dl>
  );
}

export function RecentDeployments({ overview }: { overview: Overview }) {
  if (!overview.recent.length) return null;
  return (
    <section className="recent-deployments">
      <h2>{t("서비스별 최근 배포")}</h2>
      <div className="deploy-line console-columns" aria-hidden>
        <span>{t("서비스")}</span><span>{t("배포 상태")}</span><span>{t("소스")}</span><span>{t("배포 시각")}</span>
      </div>
      {overview.recent.map(({ project, service }) => {
        const d = service.latest_deployment;
        if (!d) return null;
        const source = d.commit_message || d.image || d.branch || d.trigger;
        return (
          <Link key={d.id} className="deploy-line console-record" prefetch={false}
            href={withCtx("/", { project: project.id, env: project.default_environment_id }, { svc: service.id })}>
            <span className="flex min-w-0 items-center gap-3">
              <ServiceIcon service={service} className="size-5 shrink-0" />
              <span className="min-w-0"><strong className="block truncate">{service.name}</strong><small className="block truncate">{project.name}</small></span>
            </span>
            <span className="console-status" data-tone={statusTone(d.status)}>{STATUS_LABEL[d.status]}</span>
            <span className="min-w-0 truncate" title={source}>
              {d.branch && d.branch !== source && <span className="mr-2 inline-flex items-center gap-1 text-gray-600"><GitBranch size={13} />{d.branch}</span>}
              {source}
            </span>
            <time dateTime={d.created_at} title={new Date(d.created_at).toLocaleString(dateLocale())}>{relTime(d.created_at)}</time>
            <ArrowUpRight className="size-4 text-gray-500" aria-hidden />
          </Link>
        );
      })}
    </section>
  );
}

export function ServiceMatches({ matches }: { matches: ServiceTarget[] }) {
  const [limit, setLimit] = useState(12);
  return (
    <section className="mb-5">
      <h2 className="mb-2 text-sm font-semibold">{t("일치하는 서비스")} <span className="ml-1 text-gray-600">{matches.length}</span></h2>
      <ul className="max-h-64 divide-y divide-gray-200 overflow-y-auto border-y border-gray-200">
        {matches.slice(0, limit).map(({ project, service, environment }) => (
          <li key={service.id}>
            <Link prefetch={false} className="flex min-h-14 items-center gap-3 px-3 py-2 hover:bg-gray-50 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-pink-600"
              href={withCtx("/", { project: project.id, env: project.default_environment_id }, { svc: service.id })}>
              <ServiceIcon service={service} className="size-5 shrink-0" />
              <span className="min-w-0 flex-1">
                <strong className="block truncate text-sm">{service.name}</strong>
                <span className="block truncate text-xs text-gray-600">{project.name} · {environment}</span>
              </span>
              <span className="console-status shrink-0" data-tone={statusTone(service.instance.status)}>{STATUS_LABEL[service.instance.status]}</span>
              <ArrowUpRight className="size-4 text-gray-500" aria-hidden />
            </Link>
          </li>
        ))}
        {matches.length > limit && (
          <li>
            <button className="w-full cursor-pointer py-2 text-sm text-pink-600 hover:bg-gray-50" type="button" onClick={() => setLimit(n => n + 12)}>
              {t("더 보기")} · {limit} / {matches.length}
            </button>
          </li>
        )}
      </ul>
    </section>
  );
}
