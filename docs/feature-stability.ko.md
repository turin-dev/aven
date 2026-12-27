# 기능 안정성

[문서 목록](overview.ko.md) · [English](feature-stability.md)

**Stable**은 이 저장소에서 운영자에게 설명되어 있고, 여기 전용 테스트가 있다는 뜻입니다. **Experimental**은 그 기준에 못 미친다는 뜻입니다. 이유는 마지막 칸에 있습니다. 어느 등급이든 바뀔 수 있고, Stable도 릴리스 사이에 움직일 수 있습니다.

| 기능 | 등급 | 근거 |
| --- | --- | --- |
| 단일 서버 설치 (`aven-server`, Docker, Caddy 프록시) | Stable | [`install-server.sh`](../install-server.sh), [docs/self-hosting.md](self-hosting.md), `internal/selfhost/*_test.go` |
| 추가 서버 (`aven-agent`)와 사설 mesh | Stable | 셀프 호스팅 가이드의 “Adding servers”, `internal/agent/*_test.go`, `internal/deploy/mesh_test.go` |
| GitHub push 배포와 pull request 미리보기 | Stable | `internal/api/github_preview_test.go`, `internal/watch/watch_test.go` |
| GitLab·Gitea·Forgejo push 배포, 배포 웹훅 | Experimental | 핸들러, 정책, 커밋 고정은 `internal/api/gitforges_test.go`와 `internal/deploy/gitpush_test.go`에서 만든 payload로 테스트합니다. 실제 Git 서버로 하는 테스트는 없습니다. |
| Dockerfile과 Railpack 빌드 | Stable | `internal/node/railpack_test.go`, `internal/config/config_test.go` |
| 이미지 서비스, Compose, 템플릿, function, `aven up` | Stable | `internal/compose/compose_test.go`, `internal/api/templates_test.go`, `internal/api/functions_test.go`, `internal/agent/extra_test.go` (`TestSourceUploadExtractsSafely`) |
| 환경, 변수 참조, 봉인 변수, config as code | Stable | `internal/vars/vars_test.go`, `internal/api/sealed_test.go`, `internal/config/config_test.go` |
| 클릭 한 번의 Postgres, MySQL, MariaDB, Redis, MongoDB, S3 호환 버킷 | Stable | `internal/catalog/catalog.go`와 그 테스트, `internal/api/bucket_test.go` |
| 데이터 브라우저 | Stable | `internal/api/dbdata_test.go`, `internal/api/dbdata_edit_test.go` |
| 논리 백업의 복원 검증 (메인 서버만) | Experimental | [docs/api-v1.md](api-v1.md#restore-verification-restore-history-and-missing-backup-alerts), `internal/deploy/dbverify_test.go` |
| 원격 서버 백업과 오프라인 복원 | Experimental | `internal/serverbackup/serverbackup_test.go`, `internal/api/serverbackups_test.go`, `cmd/aven-server/restore_test.go`가 가짜 S3로 백업, 복원, 실패를 확인합니다. 실제 S3 서비스나 서버 전체를 잃는 상황을 다루는 테스트는 없습니다. |
| 논리 백업과 PITR (Postgres WAL, MySQL binlog) | Stable | [docs/cli.md](cli.md)의 `aven pitr`, `internal/agent/dbbackup_test.go`, `internal/api/dbpitr_test.go` |
| PgBouncer, Postgres 메이저 업그레이드, 데이터베이스 HA | Stable | `internal/api/postgres_test.go`, `internal/catalog/ha_test.go`, `cmd/aven/ha_test.go` |
| 도메인, 자동 TLS, 경로 규칙, 리디렉션, basic auth, 와일드카드 | Stable | `internal/proxy/caddy_test.go` (`TestPathRulesOrdering`, `TestRedirectAndAuthAndTrust`, `TestBuildWildcardAutoTLS`) |
| [도메인 앞의 Aven 로그인](app-login.ko.md) | Experimental | `internal/applogin/gate_test.go`, `internal/api/applogin_test.go`, `internal/proxy/applogin_test.go`. 실행 중인 Caddy를 쓰는 테스트에는 `AVEN_CADDY_BIN`이 필요합니다. |
| 도메인별 IPv6와 TCP 프록시 | Stable | `internal/deploy/ipv6addr_test.go`, `internal/deploy/ports_test.go` |
| 서비스 사이 사설 DNS | Stable | `internal/deploy/privatedns_test.go` |
| 엣지 캐시와 WAF 규칙 | Stable | `internal/api/edge_test.go`, `internal/proxy/edge_test.go` |
| Cloudflare Tunnel 진입 | Experimental | `internal/api/domainstate_test.go`가 ingress 모드를 저장하고 검증합니다. 터널을 실제로 띄우는 테스트는 없습니다. |
| replica, 자동 확장, 롤백, 배포 overlap | Stable | `internal/deploy/scale_test.go`, `internal/api/batch2_test.go`의 overlap 설정 |
| 서비스에서 NVIDIA GPU 쓰기 (`gpu_count`, `gpu_memory_mb`, `gpu_percent`) | Experimental | `internal/deploy/gpu_test.go`, `internal/compose/gpu_test.go`. 실제 GPU에서 컨테이너를 띄우는 테스트는 없습니다. |
| 실행 중인 replica의 지속적 헬스체크 | Experimental | `internal/deploy/liveness_test.go`가 가짜 노드로 감지, 회복, 재시작 한도를 검증합니다. 실제 컨테이너로 도는 테스트는 없습니다. |
| 볼륨을 다른 노드로 옮기기 | Stable | `internal/deploy/remote_test.go` (`TestCopyVolumesCopiesDataAndReportsOldLocation`) |
| 앱 sleep (다음 요청에 깨움) | Experimental | `internal/deploy/sleep.go`에 구현되어 있습니다. 설정 파싱은 테스트됩니다. 유휴 sleep과 wake 경로를 다루는 테스트는 없습니다. |
| cron 일정 | Experimental | 식은 파싱해 저장합니다 (`internal/cronx/cron_test.go`, API 테스트). 예약된 실행을 실제로 발생시키는 테스트는 찾지 못했습니다. |
| 이미지 자동 업데이트 | Stable | `internal/deploy/imageupdates_test.go` |
| 로그, 지표, 트레이싱, 알림 | Stable | `internal/tracing/tracing_test.go`, `internal/alerts/alerts_test.go`, `internal/metrics/` |
| 작업 공간, 역할, 접근 그룹, 감사 기록 | Stable | [docs/permissions.md](permissions.md), `internal/store/permissions_test.go`, `internal/api/access_controls_test.go` |
| 패스키, TOTP, 2단계 인증 강제 | Stable | `internal/api/mfa_test.go`, `internal/store/mfa_test.go` |
| SAML SSO | Stable | `internal/api/saml_test.go` |
| OAuth 2.0 / OpenID Connect 제공자 | Stable | [docs/api-v1.md](api-v1.md), `internal/store/oauth_test.go`, `internal/api/oauth_test.go` |
| CLI, HTTP API, GraphQL, MCP | Stable | [docs/cli.md](cli.md), [docs/api-v1.md](api-v1.md), `internal/api/graphql_test.go`, `cmd/aven/mcp_test.go` |
| Infrastructure as code | Stable | `internal/deploy/configapply_test.go`, `internal/iac/` |
| feature flags | Stable | `internal/api/featureflags_test.go`, `sdk/index.test.ts` |
| 샌드박스 | Stable | `internal/api/sandboxes_test.go` |
| Dokploy 가져오기 | Stable | `cmd/aven/importdokploy_test.go` |
| Aven on Aven (자기 업그레이드) | Stable | [docs/aven-on-aven.ko.md](aven-on-aven.ko.md), `internal/deploy/selfhost_test.go`, `internal/api/selfservice_test.go` |
| AI 어시스턴트 (모델은 직접 연결) | Experimental | 설정과 도구 호출은 [docs/api-v1.md](api-v1.md)에 있습니다. 그 페이지는 한계도 적습니다. 모델에 보내는 로그와 글에서 비밀을 가리지만 최선 노력이라 일부는 그대로 나갈 수 있습니다. 서비스 생성은 없습니다. |
| 웹 대시보드 | Experimental | 영어·한국어 UI 소스와 [스크린샷](screenshots.ko.md)이 트리에 있습니다. `web/`에는 컴포넌트 테스트나 end-to-end 테스트가 없습니다. |
