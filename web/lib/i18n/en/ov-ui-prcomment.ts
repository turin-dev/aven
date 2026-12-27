// PR 미리보기 댓글 설정: app/(main)/settings/page.tsx의 PR 환경.
const en: Record<string, string> = {
  "PR에 댓글 남기기": "Comment on the pull request",
  "서비스별 배포 상태, 미리보기 주소, 로그 링크를 PR 댓글 하나에 적고 계속 고칩니다.":
    "Posts one pull request comment with each service's deployment status, preview URL and log link, and keeps it up to date.",
  "댓글은 이 프로젝트에 연결된 GitHub 계정(@{login}) 이름으로 올라갑니다.": "Comments are posted as the GitHub account connected to this project (@{login}).",
  "댓글은 {token}의 계정 이름으로 올라갑니다.": "Comments are posted as the account that owns {token}.",
  "공개 저장소에서는 누구나 서비스 이름, 미리보기 주소, 대시보드 주소를 볼 수 있습니다. 토큰에 Issues 또는 Pull requests 쓰기 권한이 필요합니다.":
    "On a public repository, anyone can see the service names, preview URLs and dashboard address. The token needs write permission for Issues or Pull requests.",
};
export default en;
