import type { ReleaseChannel, SelfUpdate, SelfUpdateRelease, SelfUpdateTarget } from "./api";
import { t } from "@/lib/i18n";

export function channelLabel(channel: ReleaseChannel): string {
  return channel === "prerelease" ? t("프리릴리스") : t("정식 릴리스");
}

export function selfUpdateLabel(u?: SelfUpdate): string {
  switch (u?.status) {
    case "available": return t("배포할 릴리스가 있습니다");
    case "current": return t("이 채널의 릴리스를 사용 중입니다");
    case "empty": return t("이 채널에 게시된 릴리스가 없습니다");
    case "error": return u.error ? t("업데이트를 확인하지 못했습니다: {error}", { error: u.error }) : t("업데이트를 확인하지 못했습니다");
    default: return t("아직 업데이트를 확인하지 않았습니다");
  }
}

export type ReviewedRelease = {
  target: SelfUpdateTarget;
  release: SelfUpdateRelease;
  repo: string;
  version: string;
  currentSha?: string;
};

/** Capture exactly what the owner is reviewing, independently of subsequent query results. */
export function reviewSelfUpdate(u: SelfUpdate | undefined, version: string, panelInstanceId?: string): ReviewedRelease | null {
  if (u?.status !== "available" || !u.release?.tag || !u.latest?.sha || !u.repo || !u.instance_id) return null;
  if (u.channel !== "stable" && u.channel !== "prerelease") return null;
  if (panelInstanceId !== undefined && panelInstanceId !== u.instance_id) return null;
  return {
    target: { instance_id: u.instance_id, channel: u.channel, tag: u.release.tag, sha: u.latest.sha },
    release: { ...u.release }, repo: u.repo, version: u.current_tag || version,
    ...(u.current_sha !== undefined && { currentSha: u.current_sha }),
  };
}

export function releasePageUrl(raw: string): string | undefined {
  try {
    const url = new URL(raw);
    if (url.origin === "https://github.com" && !url.username && !url.password) return url.href;
  } catch { /* A release without a usable page can still be reviewed here. */ }
  return undefined;
}
