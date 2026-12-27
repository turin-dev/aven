<picture>
  <source media="(prefers-color-scheme: dark)" srcset="website/public/img/logo-dark.svg">
  <img src="website/public/img/logo.svg" alt="Aven" height="48">
</picture>

# Aven

[English](README.md) · [한국어](README.ko.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [日本語](README.ja.md)

내 서버에 앱과 데이터베이스를 배포하고, 하나의 화면에서 관리하세요. Docker로 실행하며 Kubernetes는 필요 없습니다.

![Aven 데모: 환경 변수 추가부터 새 배포가 활성화되기까지](docs/assets/demo.gif)

[빠른 시작](#빠른-시작) · [대시보드 체험](https://aven.turin.my) · [문서](docs/overview.ko.md)

- **배포:** Git 저장소, Docker 이미지, Compose 또는 로컬 디렉터리에서 시작하세요.
- **연결:** 같은 화면에서 Postgres나 Redis를 추가하고 도메인에 HTTPS를 설정하세요.
- **복구:** 배포 로그를 확인하고 필요하면 이전 버전으로 되돌리세요.

## 빠른 시작

Linux 설치에는 systemd와 Docker를 사용할 수 있는 amd64 또는 arm64 서버가 필요합니다. 도메인 없이 설치하면 서버에서 `http://localhost:7070`으로 접속할 수 있습니다. 공개 HTTPS를 쓰려면 DNS가 서버를 가리키게 하고 80번과 443번 포트를 여세요.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh   # 먼저 내용을 확인하세요
sh install-server.sh
```

일반 사용자로 실행하세요. 필요한 `sudo` 권한은 스크립트가 요청하고, 설치하기 전에 요약을 보여 주며 확인을 받습니다.

메인 서버를 처음 설치할 때 [설치 스크립트](install-server.sh)가 프록시 포트, 메모리, 남은 디스크 공간과 Docker 버전을 점검합니다. 필요한 권한, 스크립트가 바꾸는 파일, `--uninstall`로 제거할 때 보존되는 메인 서버의 설정과 데이터는 [설치 가이드](docs/self-hosting.ko.md)에서 확인하세요.

[Linux 설치 절차](docs/quick-start.ko.md) · [Windows 호스트](docs/windows-native.ko.md) · [CLI 사용법](docs/cli.md)

## 문서

- [비교](#비교) · [기능 안정성](#기능-안정성) · [자주 묻는 질문](docs/faq.ko.md)
- [HTTP API](docs/api-v1.md) · [GraphQL](docs/graphql.md) · [avenQL](docs/avenql.ko.md) · [권한](docs/permissions.md)
- [Aven on Aven](docs/aven-on-aven.ko.md) · [Kubernetes 지원 안내](docs/kubernetes-support.md) · [변경 기록과 업그레이드 안내](CHANGELOG.md)

### 비교

[Railway·Coolify·Dokploy 비교표](docs/comparison.ko.md). Aven은 독립 프로젝트로 Railway와 제휴하지 않았으며 Railway 소스 코드를 포함하지 않습니다. [Railway와의 관계](docs/comparison.ko.md#railway와의-관계)

### 기능 안정성

아직 초기 버전입니다. 운영에 쓰기 전에 [기능별 검증 범위](docs/feature-stability.ko.md)를 확인하고, 업그레이드 전에 [데이터와 암호화 키를 백업](docs/self-hosting.ko.md#8-백업과-업그레이드)하세요. 0.5.0으로 올리기 전에 메인 서버와 각 리전 노드에서 [Keel 이전 절차](docs/self-hosting.ko.md#upgrading-from-keel)를 확인하세요.

[기여](CONTRIBUTING.md) · [보안 신고](SECURITY.md) · [AGPL-3.0-only](LICENSE)
