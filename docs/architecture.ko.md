# 구조

[문서 목록](overview.ko.md) · [English](architecture.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.ko.svg">
  <img alt="Aven 구조: 인터넷은 각 서버의 aven-proxy로 들어오고, 첫 서버의 aven-server가 프록시를 설정하고 Docker API로 서비스를 돌립니다. 추가 서버의 aven-agent는 mTLS로 서버에 연결하고, 서비스끼리는 사설 mesh로 통신합니다" src="assets/architecture-light.ko.svg" width="900">
</picture>

- `aven-server`는 대시보드가 들어 있는 Go 바이너리 하나입니다. 상태는 SQLite(`/var/lib/aven`)에 두고, Docker와 Railpack으로 이미지를 빌드하고, Docker API로 컨테이너를 돌립니다.
- `aven-proxy`는 Aven이 설정하는 Caddy 컨테이너입니다. TLS를 끝내고 도메인을 자기 노드의 replica로 보내며 엣지 기능을 처리합니다.
- `aven-agent`는 추가 서버에서 돌며 인증서로 서버에 연결해 그 서버의 Docker 작업을 맡습니다. 다른 노드의 서비스끼리는 지정한 사설 주소 위의 mTLS mesh로 통신합니다.

## 주요 기능

**배포**
- GitHub 저장소(Dockerfile 또는 Dockerfile 없이 [Railpack](https://github.com/railwayapp/railpack)), Docker 이미지, Docker Compose 파일, 템플릿, 단일 파일 function, 로컬 디렉터리(`aven up`)로 서비스를 만듭니다.
- push 자동 배포, watch paths, CI 대기, 커밋 상태 표시, PR 미리보기 환경. 미리보기 환경의 상태와 주소를 PR 댓글로 남길 수도 있습니다.
- 환경별 [배포 보호](deploy-protection.ko.md): 승인과 매주 반복하는 배포 정지 시간.
- 변수 참조(`${{ db.DATABASE_URL }}`), 공유·봉인 변수, raw 편집기, config as code(`railway.json`, `aven.json`)를 갖춘 환경.
- pre-deploy 명령, 헬스체크, 무중단 교체, 롤백, 이미지 자동 업데이트. cron 일정과 앱 sleep은 구현되어 있고, [기능 안정성 표](feature-stability.ko.md)에서 실험 기능으로 표시합니다.

**데이터**
- 클릭 한 번으로 PostgreSQL, MySQL, MariaDB, Redis, MongoDB, S3 호환 버킷. 볼륨, 데이터 브라우저, S3로 보내는 논리 백업.
- PostgreSQL의 시점 복구(PITR), PgBouncer 연결 풀링, 메이저 버전 업그레이드, 고가용성 클러스터.

**네트워크**
- 관리형 Caddy 프록시로 생성 도메인과 커스텀 도메인에 TLS 자동 발급. 경로 규칙, 리디렉션, basic auth, [Aven 로그인](app-login.ko.md), 와일드카드 도메인.
- IPv6 우선: 도메인별 공개 IPv6 주소(선택), 아웃바운드 IPv6 제어, 데이터베이스 같은 TCP 서비스를 위한 TCP 프록시(프록시별 접속 허용 IP 지정 가능).
- 서비스 사이 사설 DNS 이름. 암호화된 mesh(Tailscale 또는 WireGuard 주소)로 서버를 넘어서도 이어집니다.
- 엣지 캐싱, WAF 규칙, Cloudflare Tunnel 진입.

**여러 서버**
- 한 줄 agent 설치로 서버를 추가합니다. 서비스를 노드에 배치하고, replica를 여러 노드에 나누고, CPU·메모리·초당 요청 수로 자동 확장하고, 볼륨과 함께 서비스를 옮깁니다.

**관측**
- 빌드·배포·런타임 로그, HTTP와 네트워크 흐름 로그, 지표, OpenTelemetry 트레이싱, 대시보드, 지표 알림과 알림 채널(webhook, Slack, Discord, Telegram, 이메일).

**팀과 보안**
- 역할이 있는 작업 공간·프로젝트·환경, 접근 그룹, 제한된 환경, 허용 소스를 정하는 guardrail.
- 패스키, TOTP, 2단계 인증 강제, SAML SSO, OAuth 2.0 / OpenID Connect 제공자("Aven으로 로그인"), API 토큰, 감사 기록, 사용량·자원 한도.

**자동화**
- `aven` CLI, REST·GraphQL API, AI 도구를 위한 MCP 서버, 선택형 AI 어시스턴트(모델은 직접 연결), 프로젝트 전체를 다루는 IaC, 샌드박스, feature flags SDK.
- `aven import dokploy`로 기존 Dokploy 설치를 옮깁니다.

**Aven on Aven**
- 서버가 자기 자신을 관리합니다. `aven-server`가 서버 owner의 캔버스에 나타나 저장소의 업데이트를 확인하고, 배포 한 번으로 스스로 업그레이드하며, 새 버전이 정상이 아니면 자동으로 되돌립니다. 서버 설정도 같은 패널에서 고칩니다. [Aven on Aven](aven-on-aven.ko.md)을 보세요.

## 어떻게 만들어졌나

Aven은 Keel이라는 이전 프로젝트를 잇습니다. 이 공개 저장소는 첫 Aven 릴리스(`755a737`, 2026-10-25)에서 시작하며 Keel의 기록은 들어 있지 않습니다.

Aven 0.5.0에서 Keel 설정, 리소스 이름과 사설 DNS 별칭 지원이 종료됐습니다. 현재는 `AVEN_*` 설정과 `aven.*` Docker 라벨을 사용합니다. 사설 DNS 이름은 `<service>.<env>.aven.internal`입니다. 기존 설치를 업그레이드하기 전에 메인 서버와 각 리전 노드에서 [Keel 이전 절차](self-hosting.ko.md#upgrading-from-keel)를 따르세요.

개발에 AI 코딩 에이전트를 상당히 썼습니다. 변경은 사람이 리뷰하고 테스트했습니다.
