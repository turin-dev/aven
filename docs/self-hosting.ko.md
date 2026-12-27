# Aven 셀프 호스팅

[문서 목록](overview.ko.md) · [English](self-hosting.md) · [Windows 네이티브 서버](windows-native.ko.md)

이 문서는 Linux 서버 한 대에 Aven을 설치하고, 처음 로그인해서 초기 설정 체크리스트를 마치는 과정을 안내합니다. 서버를 더 붙이는 방법은 마지막에 있습니다.

Aven은 Docker 옆에서 서버 프로세스 하나(`aven-server`)로 동작합니다. 80/443 포트를 맡는 reverse proxy 컨테이너(`aven-proxy`, Caddy)를 직접 띄워 TLS 인증서를 발급하고 서비스로 트래픽을 보냅니다. 이미지는 [Railpack](https://github.com/railwayapp/railpack)이나 Dockerfile로 빌드합니다.

> 설정 이름은 `AVEN_*`입니다(`/etc/aven/aven.env`, 데이터 `/var/lib/aven`, proxy `aven-proxy`). 기존 설치에 0.5.0을 적용하기 전에는 [Keel에서 이전](#upgrading-from-keel)을 확인하세요.

## 1. 준비물

처음 설치할 때 메모리, 남은 디스크 공간, Docker 엔진 버전을 점검합니다. 메인 서버에서는 프록시 포트도 점검합니다. 점검에 실패하면 기본적으로 호스트를 변경하기 전에 중단합니다. 터미널에서 계속 진행하도록 선택하거나 `--skip-checks`를 주면 실패해도 진행합니다. 무인 설치에서 `--yes`만 주면 실패한 점검에서 멈춥니다.

- Linux, amd64(`x86_64`) 또는 arm64(`aarch64`), systemd(`systemctl`과 `/run/systemd/system`). `curl`, `tar`, 그리고 `sha256sum` 또는 `openssl`.
- Docker: `docker` 명령이 있고, root로 `docker info`가 성공해야 합니다. `deploy/aven-server.service`에 `User=`가 없어서 `aven-server`는 root로 돕니다. 프록시 이미지는 `caddy:2-alpine`입니다. Docker가 없으면 설치 스크립트가 get.docker.com을 실행할 수 있습니다(`--install-docker`, 또는 물어볼 때 확인).
- 총 메모리가 512 MiB 미만이거나 `/var/lib` 또는 Docker 데이터 경로가 있는 파일시스템의 여유 공간이 2 GiB 미만이면 점검에 실패합니다. Docker 경로는 확인할 수 있을 때 검사합니다. 최솟값을 충족해도 메모리가 약 1 GiB 미만이거나 디스크 여유 공간이 10 GiB 미만이면 경고합니다. 빌드, 이미지, 데이터베이스 볼륨에 쓸 공간도 확보하세요. 제어 평면 파일(`aven.db`, `master.key`, `session.key`, `logs/`)은 `AVEN_DATA`에 있으며 새 설치의 기본값은 `/var/lib/aven`입니다.
- 프록시는 80/tcp, 443/tcp, 443/udp(HTTP/3)를 사용합니다. 메인 서버에서는 `ss`로 포트를 점검하며, 기존 `aven-proxy`가 사용 중인 것으로 확인된 포트는 허용합니다. `ss`가 없거나 Docker 버전이 오래됐거나 확인할 수 없으면 경고합니다. `AVEN_LISTEN`을 바꾸지 않으면 API의 수신 주소는 `127.0.0.1:7070`입니다.
- `aven-server`는 trace(OTLP)를 받으려고 `:4318`도 듣습니다. 앱은 Docker host gateway로, 리전 노드는 사설 주소로 여기에 닿습니다. 요청마다 환경의 trace 토큰이 있어야 하고, 공인 주소에서 온 연결은 거절합니다. 다른 서버의 앱이 공인 주소로 이 포트에 보내야 한다면 `AVEN_OTLP_ENDPOINT`를 그 주소로 정하거나(그러면 제한이 풀립니다) `AVEN_OTLP_ALLOW_PUBLIC=1`을 주세요. `AVEN_OTLP_LISTEN`으로 듣는 주소를 좁히거나 `off`로 끌 수 있습니다.
- 자동 TLS를 쓰려면 공인 IPv4 또는 IPv6와, 직접 관리하는 도메인이 필요합니다. [DNS](#2-dns)를 보세요. 도메인이 없으면 대시보드는 그 머신의 `http://localhost:7070`에 둘 수 있습니다.
- 소스에서 빌드하려면 Go 1.26 이상, Node.js 20.9 이상과 npm, `make`.
- Dockerfile 없이 서비스를 빌드하려면 서버에 [Railpack](https://github.com/railwayapp/railpack/releases)이 있어야 합니다. 설치 스크립트는 v0.42.0을 `/usr/local/bin/railpack`에 둘 수 있습니다. `aven-server`는 `AVEN_RAILPACK_BIN`이 있으면 그것을 쓰고, 없으면 `PATH`의 `railpack` 또는 `/usr/local/bin/railpack`을 찾습니다. 서버가 Railpack을 받아 오지는 않습니다. `aven-agent`는 설정이 `auto`일 때(agent 기본값) 지정된 릴리스를 처음 쓸 때 받습니다.

## 2. DNS

인증서가 필요한 첫 요청 전에 레코드를 만드세요. 첫 설치 뒤 설치 스크립트가 이름 해석과 HTTPS 응답을 최대 90초 확인하고 결과를 알려 줍니다. 이 확인 때문에 설치가 실패하지는 않습니다.

| 이름 | 종류 | 값 |
| --- | --- | --- |
| `aven.example.com` | A 그리고/또는 AAAA | 서버의 공인 IPv4 그리고/또는 IPv6 |
| `*.example.com` | A 그리고/또는 AAAA | 같은 주소 |

대시보드 주소는 아무 이름이나 써도 되며 `AVEN_PUBLIC_URL`과 같기만 하면 됩니다. 와일드카드는 `AVEN_BASE_DOMAIN`과 맞아야 합니다.

와일드카드 기본 도메인의 TLS는 요청이 올 때 발급합니다. Aven은 `*.example.com` 자체를 덮는 인증서를 Let's Encrypt에 요청하지 않습니다. 그건 DNS-01 챌린지인데, 이 트리는 그 챌린지를 하지 않습니다. `web-production.example.com` 같은 구체적 호스트 이름은 첫 TLS 핸드셰이크 때 HTTP-01 또는 TLS-ALPN으로 인증서를 받습니다. 그때 인터넷에서 80과 443에 닿아야 합니다. AAAA는 이 호스트가 그 IPv6 주소로 응답할 때만 의미가 있습니다. 호스트가 받지 않는 주소를 가리키면 IPv6를 선호하는 클라이언트만 실패하고 IPv4는 됩니다.

머신과 도메인 비용은 직접 냅니다. 이 저장소는 사용량 요금을 받지 않습니다.

## 스크립트로 설치

이 체크아웃의 0.5 코드를 설치하려면 [빌드 가이드](build-from-source.ko.md)에 따라 빌드하고 `install-server.sh`를 검토한 뒤 저장소 루트에서 `sh ./install-server.sh --from-dir "$PWD"`를 실행하세요. 공개 릴리스는 별도 디렉터리에 설치 스크립트를 받아 내용을 확인한 뒤 실행하세요.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh
sh install-server.sh --help
sh install-server.sh
```

스크립트가 디스크에 있으면 `sh install-server.sh --help`가 옵션 목록을 출력합니다. 파일 없이 `sh`로 파이프한 상태에서 `--help`를 주면, 셸이 본문을 보여 줄 파일이 없으므로 저장소 사본을 가리키는 한 줄만 출력합니다.

일반 사용자로 실행하면 스크립트가 `sudo`로 스스로를 다시 실행합니다. `sudo sh`로 파이프하면 sudo-rs(Ubuntu 25.10부터 기본 sudo)가 스크립트를 터미널의 백그라운드에 두어 질문을 할 수 없으므로, `--yes`가 없으면 안내를 출력하고 멈춥니다.

터미널에서 실행하면 영어 또는 한국어를 선택한 뒤 메인 서버와 리전 서버 중 하나를 고릅니다. `--lang en`이나 `--lang ko`로 언어를 미리 지정할 수 있습니다. 새 메인 서버라면 대시보드 주소를 입력하거나 Enter를 눌러 `http://localhost:7070`을 사용하세요. 공개 URL을 쓰면 서비스용 기본 도메인을 지정하고, 원할 경우 Let’s Encrypt 이메일을 입력합니다. `admin@local` 비밀번호를 직접 입력하거나 Enter를 눌러 생성하세요. 설치 스크립트는 Docker와 Railpack이 없으면 설치할지 묻고, 사전 점검을 거친 뒤 요약을 보여 주고 확인을 받습니다. 업그레이드는 한 번만 확인합니다. 무인 설치에서는 설정과 함께 `--yes`를 주세요. 로컬 빌드를 설치할 때는 `--from-dir "$PWD"`도 추가하세요.

```sh
sh install-server.sh --yes --public-url https://aven.example.com --acme-email you@example.com
```

릴리스에서 설치할 때는 GitHub Releases에서 아키텍처에 맞는 파일을 받아 `checksums.txt`의 SHA-256과 대조합니다. `aven-server`, CLI, 배포용 에이전트와 CLI 파일을 설치하고 선택에 따라 Railpack도 설치합니다. 처음 설치하면 관리자 비밀번호와 새로 생성한 웹훅 비밀값을 `/etc/aven/aven.env`에 저장합니다. systemd 서비스를 시작하고 로컬 API가 응답할 때까지 약 60초 기다린 뒤, 공개 URL이 있으면 DNS와 HTTPS를 점검합니다. 마지막에 대시보드 주소와 로그인 정보를 출력합니다. [켜졌는지 확인](#check-that-it-started)과 [첫 로그인](#7-첫-로그인과-온보딩)을 참고하세요.

| 옵션 | 뜻 |
| --- | --- |
| `--public-url URL` | 대시보드 주소, `https://`(생략하면 터미널에서 묻습니다). 도메인 없이 설치하면 대시보드는 서버 안의 `http://localhost:7070`이 되고, `ssh -L 7070:localhost:7070`으로 열 수 있습니다. 도메인은 나중에 붙이면 됩니다 |
| `--base-domain DOMAIN` | 서비스용 와일드카드 도메인(기본값: 공개 URL의 상위 도메인) |
| `--acme-email EMAIL` | Let's Encrypt 연락처(선택) |
| `--admin-password PW` | `admin@local` 비밀번호를 생성하지 않고 이 값 사용 |
| `--version TAG` | 최신 대신 특정 릴리스 설치 |
| `--from-dir DIR` | `make all`로 빌드한 로컬 체크아웃에서 설치 |
| `--install-docker` | Docker가 없으면 get.docker.com으로 설치 |
| `--no-railpack`, `--no-start`, `--yes` | 각각 Railpack 설치 건너뛰기, 서비스 시작 건너뛰기, 질문 생략 |
| `--lang en`, `--lang ko` | 설치 스크립트의 언어 선택 |
| `--skip-checks` | 사전 점검 결과를 표시하고 실패해도 계속 진행 |
| `--report`, `--no-report` | 실패 보고서를 묻지 않고 전송하거나 로컬에만 보관 |
| `--uninstall`, `--uninstall --purge` | [Aven 제거](#uninstall-and-roll-back). 메인 서버에서 `--purge`를 추가하면 조건에 맞는 데이터도 삭제 |

같은 명령을 다시 실행하면 **업그레이드**합니다. `/etc/aven/aven.env`는 그대로 두고, DB를 `AVEN_DATA` 아래 `backups/`(기본 경로 `/var/lib/aven/backups/`)에 복사하고, 이전 바이너리를 `/usr/local/bin/aven-server.prev`로 남긴 뒤 서버를 재시작합니다. 실행 중인 서비스는 계속 돌아갑니다. 복사 범위는 아래 표와 같습니다. `master.key`는 복사하지 않습니다.

직접 설치하려면 3~6단계를 따르세요.

<a id="installer-changes"></a>

### 설치 스크립트가 바꾸는 것

메인 서버, 첫 설치:

| 경로 | 내용 |
| --- | --- |
| `/usr/local/bin/aven-server` | 서버 바이너리 |
| `/usr/local/bin/aven` | CLI |
| `/usr/local/bin/railpack` | Railpack. 없었고 `--no-railpack`도 없을 때 |
| `/usr/local/lib/aven/` | 서버가 나눠 주는 `aven-agent`와 CLI 다운로드 |
| `/etc/systemd/system/aven-server.service` | systemd unit. `EnvironmentFile=/etc/aven/aven.env`. `KillMode=process`라서 서버를 멈춰도 컨테이너는 남습니다 |
| `/etc/aven/aven.env` | 설정, 모드 0600. 첫 설치에만 만들고, 업그레이드는 유지합니다 |
| `/etc/aven/aven.env.example` | 릴리스에 들어 있는 주석 달린 예시 |
| `/var/lib/aven/` | 서비스가 시작할 때 생깁니다(`StateDirectory=aven`과 `AVEN_DATA`). `aven.db`, `master.key`, `session.key`, `logs/` |

셸 스크립트가 아니라 첫 기동이 Docker 네트워크 `aven`과 컨테이너 `aven-proxy`(`caddy:2-alpine`, restart `unless-stopped`)를 만들고, 볼륨 `aven-caddy-data`, `aven-caddy-config`, `aven-proxy-wake`를 붙입니다.

업그레이드(`/etc/aven/aven.env`가 이미 있는 경우)는 그 env 파일을 유지하고 `aven-server`를 멈춘 뒤, 기존 `aven.db`와 옆에 있는 `-wal` / `-shm` 파일을 `$AVEN_DATA/backups/`에 복사합니다. 이전 바이너리는 `/usr/local/bin/aven-server.prev`로 둡니다. `master.key`는 복사하지 않습니다. unit의 `KillMode`가 `process`라서 앱 컨테이너는 계속 돕니다.

리전 서버(`--role region`, 또는 `--server` / `--token`)는 `aven-server`를 설치하지 않습니다. 메인 서버의 `install-agent.sh`를 받아 실행하고, 그 스크립트가 다음을 씁니다.

| 경로 | 내용 |
| --- | --- |
| `/usr/local/bin/aven-agent` | agent 바이너리 |
| `/etc/aven-agent/agent.env` | 모드 0600. `AVEN_SERVER_URL`. `AVEN_JOIN_TOKEN`은 등록이 끝날 때까지만. 추가 설정도 `AVEN_*`로 저장합니다 |
| `/var/lib/aven-agent/credentials.json` | 노드 키와 인증서, 모드 0600 |
| `/etc/systemd/system/aven-agent.service` | 리전 에이전트의 systemd 유닛 |

설치 스크립트는 바이너리를 교체하기 전에 같은 바이너리를 사용하는 systemd 유닛을 확인합니다. Aven-on-Aven 컨테이너가 데이터베이스를 사용하면 대시보드에서 업그레이드하세요. Keel 이름을 사용하는 서버는 [Keel에서 이전](#upgrading-from-keel) 절차를 따르세요.

<a id="check-that-it-started"></a>

### 켜졌는지 확인

```sh
systemctl is-active aven-server
curl -fsS -o /dev/null http://127.0.0.1:7070/api/cli/downloads
docker ps --filter name=aven-proxy --format '{{.Names}} {{.Status}}'
journalctl -u aven-server -n 50 --no-pager
```

`systemctl is-active`는 `active`를 출력합니다. `curl`은 설치 스크립트가 기다리는 요청과 같습니다. `docker ps`에는 `aven-proxy`가 `Up`으로 보여야 합니다. 그다음 로그인합니다.

<a id="3-build"></a>

## 3. 빌드

```sh
git clone https://github.com/turin-dev/aven.git
cd aven
make all        # 웹 UI, aven-server, aven-agent(amd64, arm64), 모든 플랫폼용 CLI
```

결과물은 `bin/`에 생깁니다.

## 4. 설치

```sh
sudo install -d -m 0755 /usr/local/lib/aven /etc/aven
sudo install -m 0755 bin/aven-server /usr/local/bin/aven-server
sudo install -m 0755 bin/aven-linux-amd64 /usr/local/bin/aven             # arm64면 aven-linux-arm64
# 새 노드 설치와 대시보드의 CLI 다운로드 화면이 이 파일들을 내려받습니다.
sudo install -m 0755 bin/aven-agent-linux-amd64 bin/aven-agent-linux-arm64 /usr/local/lib/aven/
sudo install -m 0755 bin/aven-linux-* bin/aven-darwin-* bin/aven-windows-*.exe /usr/local/lib/aven/
# Railpack(아키텍처에 맞는 최신 릴리스)
sudo install -m 0755 /path/to/railpack /usr/local/bin/railpack

sudo install -m 0644 deploy/aven-server.service /etc/systemd/system/aven-server.service
sudo install -m 0600 deploy/aven.env.example /etc/aven/aven.env
```

## 5. 설정

`/etc/aven/aven.env`(root, 0600)를 고칩니다. 최소 설정은 다음과 같습니다.

```sh
AVEN_DATA=/var/lib/aven
AVEN_LISTEN=127.0.0.1:7070
AVEN_PUBLIC_URL=https://aven.example.com
AVEN_BASE_DOMAIN=example.com
AVEN_ACME_EMAIL=you@example.com
# 기본 owner 계정 admin@local의 비밀번호. 8자 이상이며 기동할 때마다 필요합니다.
AVEN_ADMIN_PASSWORD=change-me-to-a-long-random-password
```

비밀번호는 `openssl rand -base64 24`로 만들면 됩니다.

`AVEN_PUBLIC_URL`이 `https://` 주소이면 proxy가 그 호스트를 `aven-server` 자신에게 보내므로 별도의 reverse proxy가 필요 없습니다. 이미 80/443을 쓰는 reverse proxy가 있다면 `AVEN_PROXY_BIND=127.0.0.1`로 두고 `AVEN_HTTP_PORT`/`AVEN_HTTPS_PORT`를 다른 포트로 옮긴 뒤 `AVEN_TLS=off`로 설정하고 그 포트로 전달하세요.

선택 설정입니다. 모두 초기 설정 체크리스트에도 나옵니다.

| 기능 | 변수 |
| --- | --- |
| GitHub 저장소 연결과 push 자동 배포 | `AVEN_GITHUB_CLIENT_ID`, `AVEN_GITHUB_CLIENT_SECRET`, `AVEN_GITHUB_WEBHOOK_SECRET` |
| 메일(초대, 비밀번호 재설정, 알림) | `AVEN_SMTP_HOST`, `AVEN_SMTP_PORT`, `AVEN_SMTP_USERNAME`, `AVEN_SMTP_PASSWORD`, `AVEN_SMTP_FROM`, `AVEN_SMTP_TLS` |
| 이메일로 지정하는 추가 서버 owner | `AVEN_SUPERADMINS` |
| 노드 간 사설망 | `AVEN_PRIVATE_ADDRESS`, `AVEN_MESH` |

GitHub은 *GitHub → Settings → Developer settings → OAuth Apps*에서 OAuth App을 만들고 다음처럼 입력합니다.

- Homepage URL: `https://aven.example.com`
- Authorization callback URL: `https://aven.example.com/api/github/oauth/callback`

웹훅 비밀값은 `openssl rand -hex 32`로 만듭니다. 저장소 웹훅 주소는 `https://aven.example.com/api/webhooks/github`이며, GitHub을 연결해 두면 웹훅을 관리할 수 있는 저장소로 서비스를 만들 때 Aven이 자동으로 추가합니다. GitLab, Gitea, Forgejo는 서버 설정 없이 대시보드에서 프로젝트마다 연결합니다. [Git push 배포](git-webhooks.ko.md)를 보세요.

## 6. 시작

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now aven-server
journalctl -u aven-server -f
```

서버는 시작할 때 Docker를 확인하고 네트워크를 만든 뒤 `aven-proxy`를 띄웁니다. 비밀번호가 없거나, Docker에 닿지 않거나, 80/443을 누군가 쓰고 있으면 journal에 오류를 남기고 종료합니다. 비밀번호 오류는 `AVEN_ADMIN_PASSWORD must be set to at least 8 characters`입니다. 프록시 오류에는 `start the proxy:`와 `ports AVEN_HTTP_PORT/AVEN_HTTPS_PORT, default 80/443, must be free`가 들어 있습니다. Docker 오류에는 `docker is not reachable`이 있고, 이 사용자가 소켓을 써도 되는지 묻습니다.

## 7. 첫 로그인과 온보딩

1. `https://aven.example.com`을 열고 **이메일** `admin@local`(또는 빈칸)과 `AVEN_ADMIN_PASSWORD`로 로그인합니다.
2. 필수 항목이 남아 있는 동안 서버 owner에게 **초기 설정** 안내가 뜹니다. 언제든 **어드민 → Owner · 초기 설정**(`/admin/?section=setup`)에서 다시 볼 수 있습니다. 각 항목은 서버 설정을 읽어 자동으로 체크됩니다.

   | 항목 | 필수 | 마치는 방법 |
   | --- | --- | --- |
   | 공개 URL | 예 | `AVEN_PUBLIC_URL`이 `https://` 주소 |
   | 기본 도메인 | 예 | `AVEN_BASE_DOMAIN`을 설정하고 와일드카드 DNS가 이 서버를 가리킴 |
   | 개인 owner 계정 | 예 | *어드민 → 사용자·초대*에서 나를 초대해 수락한 뒤 *어드민 → Owner · 권한*에서 owner로 지정 |
   | 2단계 인증 | 예 | *계정 → 보안*에서 OTP 앱이나 패스키 등록 |
   | 첫 프로젝트 배포 | 예 | 프로젝트를 만들고 서비스 배포 |
   | GitHub 연동 | 아니요 | OAuth App과 웹훅 비밀값(위 참고) |
   | 메일(SMTP) | 아니요 | `AVEN_SMTP_*` |
   | 백업 저장소 | 아니요 | 데이터베이스 서비스의 *설정 → DB 백업*에서 S3 호환 저장소 추가 |
   | 서버 노드 추가 | 아니요 | [서버 추가](#9-서버-추가) 참고 |

3. 개인 owner 계정이 생기면 평소에는 그 계정을 쓰고, `admin@local`은 긴 비밀번호를 둔 비상용 계정으로 남겨 두세요.

환경 변수로 정하는 설정은 `sudo systemctl restart aven-server` 뒤에 반영됩니다. 서버를 재시작해도 실행 중인 서비스는 계속 돌아갑니다.

<a id="8-backups-and-upgrades"></a>

## 8. 백업과 업그레이드

사용자, 프로젝트, 변수, 암호화된 비밀값처럼 Aven이 아는 것은 `AVEN_DATA`에 있습니다. 기본 경로는 `/var/lib/aven`입니다.

- `aven.db`에 SQLite 데이터베이스를 저장합니다.
- `master.key`: 그 DB의 변수와 비밀값을 암호화하는 키입니다. **같은 키가 없으면 DB 백업을 쓸 수 없습니다. 서버가 그 DB로 시작하지 않습니다.** 무엇을 암호화하는지는 [master.key가 보호하는 것](#what-masterkey-protects)에 있습니다.
- `agent-ca.key`, `agent-ca.crt`: 리전 노드 인증서에 서명하는 CA입니다. **두 파일이 없으면 모든 리전 노드가 새 토큰으로 다시 참여해야 합니다.**
- `session.key`, `logs/`, `backups/` 아래 파일

디렉터리 전체를 복사하세요. 백업을 쓰려면 `aven.db`와 그 DB의 `master.key`가 모두 있어야 합니다. 리전 노드를 쓰면 agent CA 파일도 필요합니다. DB와 키를 다 가진 사람은 모든 값을 읽을 수 있으므로 키 사본은 DB 사본과 다른 곳에 보관하세요. 대시보드에서 만든 DB 백업에는 키가 들어 있지 않습니다. *어드민 → Owner · DB 백업*은 서버가 도는 동안 SQLite `VACUUM INTO`로 일관된 사본을 만들고, 그것을 받을 수 있습니다. **돌고 있는** DB를 직접 복사할 때는 `cp`가 아니라 SQLite 백업 API를 쓰세요.

```sh
sudo mkdir -p /var/lib/aven/backups
sudo sqlite3 /var/lib/aven/aven.db ".backup '/var/lib/aven/backups/aven-$(date +%F).db'"
sudo cp -p /var/lib/aven/master.key /var/lib/aven/agent-ca.key /var/lib/aven/agent-ca.crt /var/lib/aven/session.key /안전한/위치/
```

`sqlite3`가 없으면 서버를 먼저 멈추세요. `sudo systemctl stop aven-server` 뒤에 `aven.db`(있으면 `aven.db-wal` / `aven.db-shm`도)와 `master.key`, `agent-ca.key`, `agent-ca.crt`, `session.key`를 복사하고 다시 시작합니다.

**원격 서버 백업.** *어드민 → Owner · DB 백업 → 원격 서버 백업*은 제어 평면을 암호화해 S3 백업 저장소에 정기적으로 올립니다. 인스턴스 owner가 켜기 전에는 돌지 않습니다.

- **들어가는 것**: `aven.db`, `agent-ca.key`, `agent-ca.crt`, `session.key`, Windows의 `wake.key`, 설정 파일(`/etc/aven/aven.env`). 읽지 못한 파일은 그 백업의 경고에 표시합니다.
- **들어가지 않는 것**: 서비스의 볼륨과 데이터베이스, `logs/`, 업로드한 소스, 로컬의 `backups/`와 `dbbackups/`, 프록시 인증서(다시 발급됩니다), 그리고 `AVEN_TLS_CERT`, `AVEN_TLS_KEY`, `AVEN_GATEWAY_SECRET_FILE`처럼 설정이 경로만 가리키는 파일입니다. 서비스 데이터는 아래의 데이터베이스 백업과 볼륨 백업으로 따로 보관하세요.
- **복구 암호**(기본): 복구 암호에서 만든 키(Argon2id, AES-256-GCM)로 백업 전체를 암호화하고 `master.key`도 그 안에 넣습니다. 서버에는 만들어진 키를 `master.key`로 암호화해 저장하며, 암호 자체는 저장하지 않습니다. 잊은 암호는 되찾을 수 없습니다. 암호를 바꿔도 이전 백업은 만들 때의 암호로만 열립니다.
- **master.key 따로 보관**: `master.key`에서 만든 키로 암호화하고 `master.key`는 넣지 않습니다. 대시보드가 이 파일을 서버 밖에 보관했는지 확인을 요청합니다. 그 사본이 없으면 백업을 열 수 없습니다.
- **일정과 보관**: UTC cron 식이며 가장 잦아도 한 시간에 한 번입니다. 서버가 꺼져 있어 놓친 백업은 다시 켜지면 시작합니다. 실패한 백업은 다음 예정 시각까지 다시 시도하지 않으니 원인을 고친 뒤 *지금 백업*을 누르세요. 성공한 백업을 최신 N개 남기고, 이 서버의 기록에 있는 객체만 지웁니다. 복원하면 그 백업 이후에 올린 객체는 기록에 없으므로 직접 지우세요.
- **확인**: 올리기 전에 SQLite 검사를 하고, 올린 뒤 저장소에서 다시 읽어 비교합니다. 그래서 백업할 때마다 파일을 한 번 내려받습니다.
- **경고**: `serverbackup.failed`와 `serverbackup.stale`은 구독한 인스턴스 owner의 알림함, 구독한 전체 알림 채널, 감사 기록에 남습니다. `serverbackup.stale`은 예정 시각에서 6시간이 지나도록 성공한 백업이 없다는 뜻입니다. owner에게는 대시보드 배너도 보입니다. 이벤트 목록을 직접 바꾼 채널과 사용자는 `serverbackup.*`를 추가해야 합니다.

서버를 잃으면 대시보드도 볼 수 없습니다. 복구 암호 또는 `master.key`, S3 엔드포인트와 리전, 버킷, 접두어, 그리고 버킷의 목록을 보고 읽을 수 있는 S3 키를 서버 밖에 보관하세요.

<a id="disaster-recovery"></a>

**새 서버에서 재해 복구.**

1. 백업을 만든 버전이나 그보다 새 버전의 Aven을 시작하지 않고 설치합니다: `sudo sh install-server.sh --no-start`. 더 오래된 `aven-server`는 `restore` 명령을 모르고 서버를 띄워 버립니다.
2. 최신 백업을 복원합니다. 내려받은 파일, 키, 데이터베이스, agent CA를 모두 확인하기 전에는 데이터 디렉터리를 바꾸지 않습니다.

   ```sh
   export AVEN_RESTORE_S3_ACCESS_KEY=... AVEN_RESTORE_S3_SECRET_KEY=...
   sudo -E aven-server restore --s3-endpoint https://s3.example.com --s3-region us-east-1 \
     --s3-bucket my-backups --s3-prefix my-prefix --passphrase-file passphrase.txt
   ```

   키를 따로 보관했다면 `--passphrase-file` 대신 `--master-key master.key`를 씁니다. `--list`는 버킷의 백업을 보여 주고, `--object KEY`는 하나를 고르며, `--file PATH`는 내려받은 `.avenbak` 파일을 읽습니다. 같은 접두어에 여러 서버의 백업이 있으면 `--object`가 필요합니다.
3. 예전 서버의 설정인 `/var/lib/aven/restored-aven.env`를 `/etc/aven/aven.env`와 비교해 필요한 값을 옮깁니다. `AVEN_PUBLIC_IPV4`, `AVEN_LISTEN`, `AVEN_PRIVATE_ADDRESS`처럼 예전 머신의 주소는 빼세요. 비밀번호가 들어 있으니 다 옮긴 뒤 이 파일을 지우세요.
4. 예전 서버가 꺼져 있는지 확인합니다. 대시보드와 서비스의 DNS 레코드를 새 서버로 바꾸고 `sudo systemctl enable --now aven-server`를 실행합니다.
5. agent CA를 복원했으므로 대시보드 주소가 응답하면 리전 노드는 기존 인증서로 다시 연결합니다. 계속 오프라인이면 데이터 디렉터리에 `agent-ca.key`와 `agent-ca.crt`가 있는지 확인하세요.
6. 예전 메인 서버에서 돌던 서비스를 다시 배포하고, 볼륨과 데이터베이스는 각각의 백업에서 복원합니다. `dbbackups/`의 로컬 덤프는 예전 디스크와 함께 사라졌습니다.
7. *어드민 → Owner · DB 백업*에서 설정을 확인하고 저장합니다. 복원한 서버의 정기 서버 백업은 그때까지 멈춰 있습니다. 시험 삼아 복원한 서버가 실제 서버의 백업을 지우지 않게 하려는 것입니다.

미리 같은 명령에 `--verify-only`를 붙여 실행해 보세요. 백업과 암호 또는 키를 확인할 뿐 아무것도 바꾸지 않으며, 실행 중인 서버 옆에서도 쓸 수 있습니다.

**기존 설치 위에 복원.** `sudo systemctl stop aven-server`로 서버를 멈추고 `--replace`를 붙입니다. 있던 파일은 데이터 디렉터리의 `pre-restore-<시각>/`으로 옮깁니다. `--replace`가 없으면 거부하고, `aven-server`가 DB를 열고 있으면 항상 거부합니다. 되돌리려면 서버를 멈추고 복원한 파일을 `aven.db-wal`, `aven.db-shm`까지 지운 뒤 옮겨 둔 파일을 제자리에 놓으세요.

**직접 복원.** *Aven DB 백업*이나 `sqlite3 .backup`으로 만든 사본에 쓰는 방법입니다. `aven-server`를 멈춥니다. `aven.db`를 백업으로 바꿉니다. `aven.db-wal`과 `aven.db-shm`은 지우세요. 다른 파일의 로그를 SQLite가 다시 적용하지 않게 하려는 것입니다. 그 백업에 속한 `master.key`, `agent-ca.key`, `agent-ca.crt`, `session.key`를 root 소유, 0600 권한으로 되돌려 놓고 `aven-server`를 시작합니다. `master.key`가 없거나 다른 키이면 서버는 아무것도 바꾸지 않고 그 파일을 가리키는 에러를 내며 시작을 멈춥니다. agent CA 파일이 둘 다 없으면 서버가 새 CA를 만들고 리전 노드는 다시 참여해야 합니다. 이 정지 동안 앱 컨테이너는 계속 돕니다(`KillMode=process`). 대시보드는 서버가 올라올 때까지 끊깁니다. 이렇게 하면 사용자, 프로젝트, 설정이 돌아옵니다. Postgres나 MySQL 볼륨 안의 바이트는 돌아오지 않습니다.

**데이터베이스 서비스 백업.** 데이터베이스 서비스는 논리 덤프를 로컬 파일이나, *설정 → DB 백업*에 추가한 S3 호환 저장소로 보낼 수 있습니다. 복원은 같은 프로젝트의 같은 엔진 서비스에 쓰며, 그 서비스의 현재 데이터를 바꿉니다. MySQL 백업은 MariaDB에도 복원할 수 있습니다. MySQL 8에만 있는 기능은 들어가지 않을 수 있으니 새 서비스에 먼저 복원하세요. 서버가 이것을 저절로 켜지는 않습니다.

**백업이 복원되는지 확인하기.** 데이터베이스 서비스의 *백업* 탭에 있는 *복원 검증*은 최근 백업을 네트워크가 없는 임시 데이터베이스에 넣고, 모든 테이블을 읽어 본 뒤 결과를 기록하고 임시 데이터베이스를 지웁니다. *지금 검증*으로 바로 실행하거나 일정을 정할 수 있습니다. 메인 서버의 디스크와 메모리를 쓰며, 백업 크기의 약 8~10배에 2 GiB를 더한 디스크 여유가 필요합니다. 여유가 모자라면 건너뜁니다. 원격 노드의 데이터베이스는 아직 지원하지 않습니다. *백업 누락 알림*은 정기 백업을 켠 데이터베이스에 정한 시간 동안 성공한 백업이 없으면 한 번 알리고, 백업이 다시 되면 해소를 알립니다. 기본 기준은 일정에 맞춰 정해집니다(매일 백업이면 26시간). *복원 기록*에는 서버 재시작으로 중단된 것을 포함해 지난 복원이 남습니다. 자세한 내용은 [docs/api-v1.md](api-v1.md#restore-verification-restore-history-and-missing-backup-alerts)에 있습니다.

**시점 복구.** `aven pitr`(그리고 Postgres 또는 MySQL 서비스의 *설정*)은 Postgres WAL 또는 MySQL binlog를 같은 종류의 백업 저장소로 보냅니다. 저장소를 정하지 않으면 로컬입니다. Postgres를 켜면 그 데이터베이스가 한 번 재시작될 수 있습니다. `aven pitr restore --at <시각>`은 `--in-place`가 없으면 `<이름>-restored-...`라는 새 서비스로 복원합니다. `--in-place`는 그 서비스를 덮어씁니다. 시각은 RFC3339, 로컬 `YYYY-MM-DD HH:MM[:SS]`, 또는 지난 시간(`30m`, `2h`, `1d`, `1w`)입니다. 명령 설명은 [docs/cli.md](cli.md)에 있습니다. MariaDB, Redis, MongoDB는 이 PITR 경로에 없습니다.

**설치 스크립트로 업그레이드.** `install-server.sh`를 다시 실행합니다. env 파일을 유지하고 `aven-server`를 멈춘 뒤, [설치 스크립트가 바꾸는 것](#installer-changes)에 적힌 대로 DB 파일을 복사하고 바이너리를 바꾼 다음 서버를 시작합니다. 마이그레이션은 시작할 때 실행됩니다. 먼저 릴리스 노트를 읽으세요. 시작하기 전에 `master.key`는 직접 복사하세요. 앱 컨테이너는 계속 돕니다. `aven-agent.service`로 실행 중인 에이전트는 자동으로 업데이트됩니다. 메인 서버가 재시작되면 각 에이전트는 다시 연결하기 전에 자기 바이너리를 서버의 `/downloads/aven-agent-v2-linux-<arch>.sha256`과 비교하고, 다르면 서버의 바이너리를 받아 SHA-256을 확인한 뒤 `/usr/local/bin/aven-agent`를 바꾸고 종료합니다. systemd가 새 바이너리로 다시 띄웁니다. 이전 바이너리는 새 바이너리가 연결될 때까지 `aven-agent.prev`로 남습니다. 새 바이너리가 5분 안에 연결하지 못하거나 계속 시작에 실패하면, unit이 네 번째 시작 때 이전 바이너리를 되돌려 놓습니다. 복구된 agent는 서버가 같은 체크섬의 바이너리를 제공하는 동안 해당 업데이트를 건너뜁니다. 업데이트 확인을 기다리는 동안에는 새 업데이트를 받지 않습니다. 3분 안에 받지 못한 다운로드는 건너뛰고 지금 바이너리로 다시 연결합니다. `keel-agent.service`를 쓰는 노드는 [Keel에서 이전](#upgrading-from-keel) 절차를 따르세요. 끄려면 `/etc/aven-agent/agent.env`에 `AVEN_AGENT_AUTO_UPDATE=off`를 넣고, 그때는 메인 서버의 `install-agent.sh`를 다시 실행해 올리세요. 노드가 이미 등록됐으면 토큰은 필요 없습니다.

**체크아웃에서 업그레이드.**

```sh
git pull && make all
sudo cp -p /usr/local/bin/aven-server /usr/local/bin/aven-server.prev
sudo systemctl stop aven-server
sudo mkdir -p /var/lib/aven/backups
sudo cp -p /var/lib/aven/aven.db "/var/lib/aven/backups/aven-pre-upgrade-$(date +%Y%m%d-%H%M%S).db"
sudo install -m 0755 bin/aven-server /usr/local/bin/aven-server
sudo install -m 0755 bin/aven-agent-linux-* bin/aven-linux-* bin/aven-darwin-* bin/aven-windows-*.exe /usr/local/lib/aven/
sudo systemctl start aven-server
```

`-wal`과 `-shm`이 있으면 함께 복사하세요.

**업그레이드 되돌리기.** `aven-server`를 멈춥니다. `/usr/local/bin/aven-server.prev`를 `/usr/local/bin/aven-server`로 되돌리고 `AVEN_AGENT_BIN_DIR`의 `aven-agent-linux-*` 파일도 같은 릴리스의 파일로 복원합니다. `pre-upgrade` 복사본에서 DB 파일을 복원하고, 그 복사본에 없던 `-wal` / `-shm`은 지웁니다. 서버를 시작합니다. 새 마이그레이션이 이미 DB를 고쳤다면 예전 바이너리가 그 DB를 거부할 수 있으므로, 바이너리와 DB를 함께 되돌리세요. 변수 암호화가 없는 버전으로 돌아가려면 업그레이드 전 DB 사본이 꼭 필요합니다(아래 참고).

<a id="what-masterkey-protects"></a>

### master.key가 보호하는 것

`aven.db` 안에서 AES-256-GCM으로 암호화하는 값은 다음과 같습니다.

- 서비스 변수, 공유 변수, 배포마다 저장하는 변수(롤백에 필요합니다)
- 스택과 함께 저장한 Compose 파일과 env 파일, 직접 만든 템플릿의 정의, 고가용성 DB를 되돌리려고 보관하는 변수
- Aven Agent의 대화, 답변, 승인 대기 중인 작업(변수 값이 들어갈 수 있습니다)
- 레지스트리 비밀번호, S3 비밀 키, deploy key, 연결한 GitHub·Cloudflare 토큰, 2단계 인증 비밀값, 알림 채널 설정

암호화하지 않는 것은 이벤트에 나오는 변수 **이름**, 서비스 설정(시작 명령, Compose 빌드 인자와 라벨, 도메인), 함수 소스 코드, 기능 플래그, 엣지 설정, Aven Agent 대화의 제목과 에러, 빌드·런타임 로그, 볼륨, 데이터베이스 덤프입니다. 이런 설정에는 비밀값을 직접 쓰지 말고 변수를 쓰세요. 실행 중인 컨테이너는 변수를 평문으로 받으므로 호스트에서 `docker inspect`로 볼 수 있습니다.

키는 `AVEN_DATA`에 DB와 나란히 있습니다. 암호화는 키 없이 서버 밖으로 나간 DB 파일이나 백업을 보호합니다. 서버의 root 권한을 가진 사람까지 막지는 못합니다.

키가 없으면 변수를 되살릴 방법이 없습니다. `master.key`를 잃어버렸다면 보관해 둔 사본에서 복원하세요.

### 변수 암호화 버전으로 업그레이드

먼저 `master.key`를 서버 밖에 복사하세요. 터미널에서 실행한 `install-server.sh`는 서버를 멈추기 전에 사본을 보관했는지 묻고, 그렇다고 답해야 계속합니다. `--yes`를 주거나 터미널이 없으면 경고만 출력하고 계속합니다. 대시보드에서 업그레이드할 때는 릴리스 노트 맨 위에 경고가 있습니다. 업그레이드한 뒤에는 서버 owner가 알림을 닫거나 평문 사본을 지울 때까지 대시보드에 알림이 보입니다.

이전 버전은 변수를 평문 JSON으로 저장했습니다. 변수 암호화가 들어간 버전을 처음 시작하면 다음 순서로 바꿉니다.

1. `AVEN_DATA`의 `backups/aven-pre-encryption-<시각>.db`에 DB 사본을 만듭니다. DB 크기만큼 디스크 여유 공간이 필요합니다. 사본을 만들지 못하면 DB를 그대로 두고 에러를 내며 시작을 멈춥니다.
2. 모든 행을 한 트랜잭션으로 암호화합니다. 실패하거나 중간에 끊기면 아무것도 바뀌지 않고, 다음에 시작할 때 다시 시도합니다.
3. 빈 페이지에 예전 평문이 남을 수 있으므로 `VACUUM`으로 DB 파일을 다시 쓰고 WAL을 비웁니다. 임시로 DB 크기의 두 배 정도까지 공간을 씁니다. 실패해도 서버는 시작하며, 경고를 남기고 다음에 시작할 때 다시 시도합니다.

512 MiB보다 큰 DB는 시작이 오래 걸리지 않도록 세 번째 단계를 건너뛰고, 시작할 때마다 경고를 남깁니다. 편한 시간에 직접 실행하세요.

```sh
sudo systemctl stop aven-server
sudo sqlite3 /var/lib/aven/aven.db "VACUUM; UPDATE variable_encryption SET scrub_pending=0; PRAGMA wal_checkpoint(TRUNCATE);"
sudo systemctl start aven-server
```

**평문 사본을 지우세요.** `aven-pre-encryption-*.db`, 설치 스크립트가 만든 `aven-pre-upgrade-*.db`, 그 전에 만든 백업에는 변수가 평문으로 들어 있습니다. 되돌아갈 일이 없다고 확신할 때까지 보관한 뒤, 이 서버와 복사해 둔 곳에서 모두 지우세요. *어드민 → Owner · DB 백업*은 `aven-pre-encryption-*` 사본을 표시해 줍니다. 파일을 지워도 디스크 블록의 내용까지 지워지지는 않습니다. 디스크 자체가 노출됐다면 해당 비밀값을 바꾸세요.

**이전 버전으로 돌아가기.** 변수 암호화가 없는 버전은 새 형식을 읽지 못합니다. 암호화된 DB로는 시작하지 않고 `variables are encrypted: this aven-server is too old for this database`라는 에러를 냅니다. 서버를 멈추고 업그레이드 전 사본을 이전 바이너리와 함께 되돌리세요.

```sh
sudo systemctl stop aven-server
sudo cp -p /usr/local/bin/aven-server.prev /usr/local/bin/aven-server
sudo rm -f /var/lib/aven/aven.db-wal /var/lib/aven/aven.db-shm
sudo cp -p /var/lib/aven/backups/aven-pre-encryption-<시각>.db /var/lib/aven/aven.db
sudo systemctl start aven-server
```

업그레이드한 뒤 Aven에서 바꾼 내용은 모두 사라집니다. 돌아가려면 업그레이드 직후에 하세요.

`aven-server`가 [Aven on Aven](aven-on-aven.ko.md)의 Docker 컨테이너이면(라벨 `aven.self=server`) 설치 스크립트는 진행을 거부합니다. `aven-server` 서비스를 배포해서 그 컨테이너를 올리세요. systemd unit과 그 컨테이너를 같은 데이터 디렉터리로 같이 돌리지 마세요.

<a id="upgrading-from-keel"></a>

### Keel에서 이전

Aven 0.5.0은 서버 데이터, 에이전트 유닛, Docker 리소스와 사설 DNS에 Aven 이름을 사용합니다. 이전 Aven 설치 스크립트로 설치한 리전 노드도 `keel-agent.service`를 사용하므로 각 노드를 확인하세요. 메인 서버를 먼저 올리면 이 에이전트들은 각 노드에서 이전을 마치고 새 설치 스크립트를 실행할 때까지 기존 바이너리를 유지합니다.

이전 Aven 설치 스크립트로 설치해 `keel-agent.service`로 실행 중인 리전 노드에서는 업그레이드한 메인 서버의 `install-agent.sh --server <url>`을 실행하거나 `install-server.sh`를 리전 서버로 실행하세요. 토큰 없이 설치 스크립트가 에이전트를 직접 옮깁니다. 새 바이너리를 받아 확인한 뒤 `keel-agent.service`를 멈추고, `/etc/keel-agent`, `/var/lib/keel-agent`와 유닛 drop-in을 Aven 경로로 옮깁니다. `agent.env`의 `KEEL_*` 설정은 `AVEN_*`로 바꾸고 같은 자격 증명으로 `aven-agent.service`를 시작합니다. 컨테이너와 프록시는 계속 돌고, 업데이트할 때처럼 에이전트만 다시 시작합니다. `aven-agent`가 안정적으로 뜨지 않으면 `keel-agent.service`, 파일과 이전 바이너리를 되돌립니다. 노드에 Keel 컨테이너, `keel-proxy`, `keel` 브리지 네트워크만 남아 있거나 Aven 에이전트 경로에 이미 파일이 있으면 옮기지 않습니다. 이런 노드와 메인 서버는 아래 1, 2단계를 따르세요.

1. 앱 데이터를 백업하세요. 기존 서버와 에이전트를 멈추고, 복사할 볼륨에 쓰는 서비스도 중지하세요. `master.key`, `session.key`와 에이전트 CA를 포함한 서버 데이터 디렉터리 전체를 백업하세요. DB가 `keel.db`이면 `aven.db`로 옮기고, 옆에 있는 `-wal`과 `-shm` 파일도 같은 기본 이름으로 바꾸세요. 기본 경로는 `/var/lib/aven`이며 다른 경로를 쓸 때는 `AVEN_DATA`를 지정합니다.
2. 서버 env 파일을 `/etc/aven/aven.env`로 옮기고 플랫폼 설정을 `KEEL_*`에서 `AVEN_*`로 바꾸세요. 예전 systemd 유닛을 비활성화하세요. 설치 스크립트가 옮기지 못하는 리전 노드에서는 `keel-agent.service`를 비활성화하고 `/etc/keel-agent`와 `/var/lib/keel-agent`를 각각 `/etc/aven-agent`와 `/var/lib/aven-agent`로 옮기세요. 자격 증명과 파일 권한을 보존하세요. `agent.env`에서도 `KEEL_*` 설정을 `AVEN_*`로 바꾸고 CA 파일 등 경로를 수정하세요.
3. 메인 서버와 각 리전 노드에서 `keel-proxy`가 실행 중이면 `docker stop keel-proxy`로 중지해 HTTP와 HTTPS 포트를 비우세요. 인증서 볼륨은 그대로 보관하세요. `keel-caddy-data`를 사용했다면 소유권과 권한을 유지한 채 내용을 `aven-caddy-data`로 복사하세요.
4. Keel 이름이나 Keel 라벨만 있는 Docker 리소스는 대응하는 Aven 리소스를 만드세요. 새 앱 볼륨은 같은 마운트 경로에 연결하고 서비스를 시작하기 전에 데이터를 복사하세요. 연결 문자열과 HA 멤버 설정의 `.keel.internal`을 `.aven.internal`로 바꾸세요. Redis HA는 저장된 Sentinel 설정과 서비스 시작 명령의 그룹 이름을 `aven`으로 바꾸세요. PostgreSQL PITR이 `keel-pitr/wal`에 기록한다면 남아 있는 WAL 파일을 옮기고 `archive_command`의 경로를 `aven-pitr/wal`로 바꾸세요.
5. 0.5.0 서버를 시작하세요. 이전을 마친 각 리전 노드에서 새 서버의 `install-agent.sh --server <URL>`을 한 번 실행하세요. 이 스크립트는 저장된 자격 증명을 사용하고 `aven-agent.service`를 시작합니다. 해당 서비스를 다시 배포하고 데이터, 연결, IPv6 송신 규칙을 확인하세요. 새 규칙이 적용된 뒤 예전 리소스와 `keel:egress6:` 규칙을 정리하세요.
6. 저장소의 빌드 설정 `keel.json`과 `keel.toml`을 각각 `aven.json`과 `aven.toml`로 바꾸세요. 프로젝트 IaC는 `.aven/aven.*`로 옮기고 TypeScript에서는 `./aven-iac.mjs`의 `defineAven`을 가져오세요. 다음 `aven up` 전에 `.keelignore`를 `.avenignore`로 바꾸세요. 예전 쿠키를 썼다면 다시 로그인하고 `keel_` 접두사의 범위 지정 토큰을 재발급하세요. 웹훅과 트레이싱 헤더는 `X-Aven-*`로 바꾸세요. `keel_client_` ID의 OAuth 앱은 같은 리디렉션 URI로 새로 등록하고, 자격 증명을 교체한 뒤 권한을 승인하세요. SAML 도메인이 검증 대기 중이면 도메인 목록을 다시 저장하고 `_aven-sso-verification.<도메인>`에 새 TXT 값을 게시하세요. 브랜치 보호에서 `keel/<서비스>-<환경>` 커밋 상태를 요구한다면 `aven/<서비스>-<환경>`으로 바꾸세요.

<a id="9-adding-servers"></a>

## 9. 서버 추가

다른 서버의 `aven-agent`는 HTTPS로 `aven-server`에 밖으로 접속합니다. agent는 대시보드 포트를 열지 않습니다. *어드민 → 서버 노드 → 노드 추가*에서 참여 토큰을 만든 뒤, Docker가 있는 새 서버에서 실행합니다.

```sh
curl -fsSL https://aven.example.com/install-agent.sh -o install-agent.sh
less install-agent.sh
sudo sh install-agent.sh --server https://aven.example.com
```

새 노드에서는 스크립트가 물어볼 때 참여 토큰을 입력하세요. 이미 등록한 노드를 이전한 뒤에는 같은 명령이 저장된 자격 증명을 사용합니다.

서버 설치 스크립트로도 됩니다. 새 서버에서 `install-server.sh`를 실행하고 "What is this server?"에서 **Region server**를 고르면 메인 서버 URL, 참여 토큰, 사설 주소(선택)를 묻고, 원하면 Docker를 설치한 뒤 메인 서버의 `install-agent.sh`를 실행합니다. 처음 무인 설치할 때는 자동화 환경에 `AVEN_JOIN_TOKEN`으로 참여 토큰을 설정하고 리전 호스트에서 저장해 둔 서버 설치 스크립트를 실행하세요.

```sh
sh install-server.sh --yes --server https://aven.example.com
```

Windows Server에서는 [Hyper-V 리전 안내](windows-hyperv-region.ko.md)에 따라 Linux VM을 만들 수 있습니다. Aven 서버 노드 화면에서 연결된 Hyper-V VM의 전원도 제어할 수 있습니다. 같은 안내에 인스턴스 관리자가 호스트 연결을 끊는 방법과 Windows에서 제어기를 제거하는 방법이 있습니다.

토큰은 한 번만 씁니다. 기본 수명은 1시간입니다. API는 `ttl_s`로 60에서 86400까지 받습니다. agent는 자기 키를 만들고 Aven 내부 CA에서 인증서를 받습니다. `credentials.json`이 생기면 `/etc/aven-agent/agent.env`에서 토큰 줄을 지웁니다. 설치 스크립트는 그 파일을 최대 60초 기다리고, `aven-agent`가 아직 활성이고 재시작하지 않았는지 확인합니다. 나중에 같은 명령을 다시 실행하면 바이너리를 올리고 자격 증명은 유지합니다. 다른 메인 서버에 붙이려면 `--reenroll`과 새 토큰으로 `install-agent.sh`를 실행하세요.

토큰을 만들기 전에 메인 서버의 `AVEN_PUBLIC_URL`은 `https://`여야 합니다. 아니면 API가 503을 주고 `AVEN_PUBLIC_URL`을 이름에 넣습니다. agent는 등록 중 HTTP 리다이렉트를 따라가지 않으므로, URL은 `/api/agent/enroll`을 직접 제공하는 주소여야 합니다.

서버들이 사설망(WireGuard, Tailscale)으로 이어져 있으면 각 서버의 그 주소를 `AVEN_PRIVATE_ADDRESS`로 두세요. 메인 서버는 `/etc/aven/aven.env`입니다. 리전 설치 스크립트는 주소를 받으면 `/etc/aven-agent/agent.env`에 `AVEN_PRIVATE_ADDRESS`를 씁니다. mesh 게이트웨이는 그 주소만 듣고, 포트는 7443입니다(`AVEN_MESH_PORT`).

<a id="gpu-nodes"></a>

### GPU 노드

서비스는 메인 서버와 리전 서버의 NVIDIA GPU를 쓸 수 있습니다. GPU 서버마다 다음을 하세요.

1. NVIDIA 드라이버와 [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html)을 설치하고, `sudo nvidia-ctk runtime configure --runtime=docker`를 실행한 뒤 Docker를 다시 시작합니다. Docker를 다시 시작하면 그 서버의 컨테이너가 잠시 멈춥니다.
2. Docker만으로 확인합니다: `docker run --rm --gpus all ubuntu nvidia-smi`.
3. 리전 서버면 `sudo systemctl restart aven-agent`를 실행합니다. agent는 연결할 때 GPU를 보고하므로 드라이버나 GPU를 바꿀 때마다 필요합니다.

그러면 노드 화면에 GPU가 나옵니다. *설정 → 레플리카 제한*에서 **GPU 추가**를 누르고 개수를 고르거나 API의 `gpu_count`로 정합니다.

- Docker는 GPU를 독점 배정하지 않습니다. 같은 노드의 컨테이너는 GPU를 나눠 쓰고, GPU를 하나씩 쓰는 두 서비스는 대개 같은 GPU를 받습니다.
- 롤링 배포는 이전 컨테이너가 GPU 메모리를 쓰는 동안 새 컨테이너를 띄웁니다. 모델이 두 번 올라갈 만큼 메모리가 없으면 배포하기 전에 서비스를 멈추세요.
- AMD·Intel GPU, ID로 GPU 고르기, GPU 사용량 지표는 지원하지 않습니다.

#### VRAM과 사용률 제한

**VRAM**과 **GPU 사용률** 슬라이더는 GPU 하나를 여러 서비스가 나눠 쓰게 합니다. [NVIDIA MPS](https://docs.nvidia.com/deploy/mps/index.html)로 제한하며 Volta 이후 GPU가 필요합니다. GPU 서버에 아래 유닛을 만들고 `sudo systemctl enable --now aven-nvidia-mps`를 실행하세요.

```ini
# /etc/systemd/system/aven-nvidia-mps.service
[Unit]
Description=NVIDIA MPS for Aven GPU limits
Before=docker.service

[Service]
Type=forking
RuntimeDirectory=nvidia-mps nvidia-mps/pipe nvidia-mps/shm
LogsDirectory=nvidia-mps
Environment=CUDA_MPS_PIPE_DIRECTORY=/run/nvidia-mps/pipe
Environment=CUDA_MPS_LOG_DIRECTORY=/var/log/nvidia-mps
BindPaths=/run/nvidia-mps/shm:/dev/shm
ExecStart=/usr/bin/nvidia-cuda-mps-control -d
ExecStop=/bin/sh -c 'echo quit | /usr/bin/nvidia-cuda-mps-control'

[Install]
WantedBy=multi-user.target
```

이 구성은 아직 실제 GPU에서 시험하지 않았습니다. 처음 배포한 뒤 앱이 GPU를 쓰는 동안 `echo get_server_list | sudo env CUDA_MPS_PIPE_DIRECTORY=/run/nvidia-mps/pipe nvidia-cuda-mps-control`을 실행하세요. 서버 PID가 나와야 하고, 아무것도 나오지 않으면 제한이 걸리지 않은 것입니다.

- 유닛이 멈춰 있으면 CUDA가 제한 없이 실행되므로, Aven은 제한이 있는 컨테이너를 시작하지 않습니다. 유닛을 다시 시작했으면 제한이 있는 서비스를 다시 배포해 연결하세요.
- MPS 서버는 같은 사용자만 받으므로 제한이 있는 컨테이너는 root로 실행해야 합니다.
- 제한이 있는 컨테이너는 `/dev/shm`을 함께 쓰고, 한 컨테이너의 치명적인 GPU 오류가 같은 GPU의 다른 컨테이너를 멈출 수 있습니다. 서로 믿지 못하는 서비스는 GPU를 따로 쓰세요.
- 제한이 없는 서비스는 MPS를 쓰지 않으며 여전히 GPU를 가득 채울 수 있습니다.

<a id="uninstall-and-roll-back"></a>

## 제거와 되돌리기

호스트에서 0.5 설치 스크립트로 `sh install-server.sh --uninstall`을 실행하면 설치된 서버나 에이전트를 감지해 systemd 유닛, 바이너리, `aven-proxy` 컨테이너를 제거합니다. 메인 서버의 설정, 데이터, 프록시 볼륨은 남깁니다. 에이전트는 일반 제거만 해도 환경 파일, CA 인증서 사본, 노드 자격 증명을 지우므로 다시 등록할 때 새 토큰이 필요합니다. 사용자 지정 다운로드 디렉터리에서는 설치 스크립트가 관리하는 바이너리만 지웁니다. 앱 컨테이너와 볼륨, Docker, Railpack은 일반 제거와 전체 삭제 모두에서 보존합니다.

메인 서버 데이터를 함께 지우려면 먼저 데이터 디렉터리 밖에 데이터베이스와 `master.key`를 백업하세요. `sh install-server.sh --uninstall --purge`는 Aven 설정 파일을 지우고 Docker에 프록시 볼륨과 `aven` 네트워크 제거를 요청합니다. 삭제 대상은 심볼릭 링크를 거치지 않는 `/var/lib/aven`뿐이며 그 안에 일반 파일인 `aven.db`(심볼릭 링크 제외)가 있어야 합니다. `aven.db`가 있어도 `keel.db`, `keel.db-wal`, `keel.db-shm` 중 하나라도 함께 있으면 이 디렉터리를 보존합니다. `/var/lib/keel`, 사용자 지정 경로와 심볼릭 링크 경로는 보존합니다.

컨테이너로 운영하는 메인 서버를 제거하려면 먼저 데이터를 백업하고, 중지된 컨테이너까지 포함해 Aven on Aven 서버 컨테이너를 제거하세요. `--purge`는 지울 설정이나 데이터 경로를 마운트한 채 중지된 Keel 서버 컨테이너도 확인합니다. [Aven on Aven 운영 절차](aven-on-aven.ko.md#운영)를 참고하세요.

터미널에서는 제거할지 확인하며, 메인 서버에서 `--purge`를 쓰면 `delete`도 직접 입력해야 합니다. 터미널 없이 제거하려면 `--yes`가 필요합니다. `--yes`를 주면 터미널에서도 두 확인 절차를 모두 건너뜁니다.

메인 서버의 유닛, 바이너리, 프록시를 직접 제거하려면 아래 명령을 실행하세요.

```sh
sudo systemctl disable --now aven-server
sudo docker rm -f aven-proxy
sudo rm -f /usr/local/bin/aven-server /usr/local/bin/aven-server.prev /usr/local/bin/aven /etc/systemd/system/aven-server.service
sudo systemctl daemon-reload
```

`/etc/aven/aven.env`에는 관리자 비밀번호와 GitHub 웹훅 비밀값이 있습니다. `/var/lib/aven`에는 `aven.db`와 `master.key`가 있습니다. 이 두 디렉터리는, 버려도 되는 복사본을 갖고 있거나 제어 평면을 되돌릴 생각이 없을 때만 지우세요. 프록시 볼륨 `aven-caddy-data`, `aven-caddy-config`, `aven-proxy-wake`에는 인증서와 프록시 소켓이 있습니다. 그 셋을 `docker volume rm`하면 인증서가 사라집니다. 그 위의 컨테이너가 없으면 Docker 네트워크 `aven`은 `docker network rm aven`으로 지울 수 있습니다. Aven 라벨이 붙은 앱 컨테이너와 볼륨은 위 명령으로 지워지지 않습니다.

리전 서버:

```sh
sudo systemctl disable --now aven-agent
sudo rm -f /usr/local/bin/aven-agent /etc/systemd/system/aven-agent.service
sudo rm -f /etc/aven-agent/agent.env /etc/aven-agent/ca.pem /var/lib/aven-agent/credentials.json
sudo systemctl daemon-reload
```

agent가 띄운 그 노드의 `aven-proxy`는 별도 컨테이너입니다. `docker rm -f aven-proxy`로 지웁니다. agent가 서비스용으로 띄운 컨테이너는 직접 지우기 전까지 남습니다.

제거하지 않고 업그레이드만 되돌리는 방법은 [업그레이드 되돌리기](#8-backups-and-upgrades)입니다.

## 10. Cloudflare(선택)

도메인이 Cloudflare에 있다면 Aven이 각 서비스가 도는 노드로 DNS를 맞춰 둡니다. *어드민 → Owner · Cloudflare*에서 API 토큰을 넣고 **연결 확인**을 누른 뒤 저장하고 연동을 켭니다.

- **토큰**: Cloudflare *My Profile → API Tokens*에서 *Zone · DNS · Edit* 권한으로 만듭니다. Load Balancing을 쓰려면 *Zone · Load Balancers · Edit*, *Account · Load Balancing: Monitors and Pools · Edit*도 넣습니다. 토큰은 서버 마스터 키로 암호화해 저장하고 다시 보여 주지 않습니다.
- **관리 대상**: 입력한 존 안의 서비스 도메인. 존이 하나 이상 있어야 연동을 켜고 동기화할 수 있으며, 빈 목록은 동기화하지 않습니다. 생성 도메인(서비스 기본 도메인 아래), 서버 자신의 공개 호스트, 또는 TXT 레코드·Cloudflare API 토큰·예전 legacy 확인으로 소유가 확인된 커스텀 도메인만 만듭니다. DNS나 HTTP 확인은 쓰지 않습니다. Aven이 만드는 A/AAAA 레코드만으로도 그 확인이 통과하기 때문입니다. 노드 하나에서 도는 호스트는 그 노드의 A/AAAA 레코드를 만듭니다. replica가 여러 노드에 있는 호스트는 노드마다 pool과 TCP 443 health monitor를 둔 Cloudflare 로드밸런서를 만듭니다. 모든 pool에 위치가 있으면 proximity steering(가까운 노드), 아니면 dynamic latency입니다. Load Balancing 구독이 없으면(방식 *자동*) 이런 호스트도 서비스하는 노드 전부의 A/AAAA 레코드로 만듭니다(round-robin). 와일드카드는 설정을 켜야 다루며, 그때도 위의 소유 조건을 만족하는 이름만 만듭니다. 연결이 끊긴 노드는 1분 안팎으로 레코드에서 빠지고, 로드밸런서는 monitor가 pool을 뺍니다.
- **노드 위치**: 노드 라벨 `geo=<위도>,<경도>`(예: `geo=37.57,126.98`)를 *어드민 → 서버 노드 → 라벨*에서 정합니다. pool 좌표로 쓰입니다.
- **프록시**: 기본으로 꺼집니다(주황 구름). 프록시할 존에서만 켜세요. 노드는 지금처럼 Let's Encrypt 인증서를 따로 받습니다. 끄면 DNS만 쓰고 TTL은 레코드 60초, 로드밸런서 30초입니다.
- **안전장치**: Aven은 자기가 만든 레코드, 로드밸런서, pool, monitor(comment나 description이 `aven:managed <id>`)만 바꿉니다. 이름에 Aven이 만들지 않은 A, AAAA, CNAME 레코드나 로드밸런서가 있으면 그 호스트는 건너뛰고 충돌로 보여 줍니다. Cloudflare 터널 노드와 공인 주소가 없는 노드는 넣지 않습니다. 프록시 라우트를 한 번이라도 만들기 전에는 동기화하지 않으므로, 시작에 실패해도 레코드를 지우지 않습니다. 한 동기화가 관리 항목을 10개보다 많이, 또는 5개 이상이면서 절반보다 많이 지워야 하면 그 삭제를 건너뛰고 경고를 로그와 동기화 상태에 남깁니다. *Aven이 만든 Cloudflare 항목 지우기*는 그대로 전부 지웁니다.
- **끄면** 동기화만 멈추고 Cloudflare의 내용은 그대로 둡니다. *Aven이 만든 Cloudflare 항목 지우기*로 Aven이 만든 것을 지웁니다.

여러 노드가 서비스하는 호스트는 노드끼리 80번 포트가 열려 있어야 합니다. 각 노드가 자기가 시작하지 않은 Let's Encrypt HTTP-01 확인 요청을 그 호스트를 서비스하는 다음 노드로 넘겨서, 노드마다 인증서를 받기 때문입니다.

<a id="troubleshooting"></a>

## 문제 해결

설치를 시작해 시스템을 변경하던 중 단계가 실패하면 로컬 로그에서 원인을 확인하고, 가능한 경우 `/var/log/aven-install-*.log`에 비공개 보고서를 저장합니다. 보고서에는 표준 버전 번호, 서버 역할, 첫 설치 또는 업그레이드, 실패 단계, CPU 아키텍처, 리눅스 배포판과 버전, 서버 점검 항목별 결과(예: `port-443-tcp=fail`), 로그에서 찾은 원인의 코드(예: `port-in-use`), 오류 메시지, 그리고 실패한 단계의 출력과 `docker info`, `aven-server` 또는 `aven-agent` 저널의 마지막 부분이 들어갑니다. 저장하기 전에 `/etc/aven/aven.env`와 에이전트 설정의 값, 호스트 이름, 그리고 비밀번호, 토큰, 키, 이메일 주소, IP 주소, 점이 두 개 이상인 호스트 이름처럼 보이는 문자열을 `[redacted]`, `[email]`, `[ip]`, `[host]`로 바꿉니다. 프록시 로그는 넣지 않습니다. 터미널에서는 *보고서 먼저 보기*로 내용을 확인하고 `report.aven.turin.my`로 보낼지 선택할 수 있습니다. `--report`를 주면 묻지 않고 전송하고 `--no-report`를 주면 로컬에만 보관합니다. 무인 실행의 기본값은 로컬 보관입니다.

- **80 또는 443 포트를 쓰는 중.** 사전 점검에서 가능한 경우 포트를 사용 중인 프로그램을 표시합니다. 포트를 비운 뒤 다시 시도하세요. 점검을 무시하고 진행해도 포트가 계속 사용 중이면 `journalctl -u aven-server`에 `start the proxy:`와 `ports AVEN_HTTP_PORT/AVEN_HTTPS_PORT, default 80/443, must be free`가 표시될 수 있습니다. TCP 리스너는 `ss -Htlnp`, UDP는 `ss -Hulnp`로 확인하세요. 다른 프록시가 80/443을 쓰면 `AVEN_HTTP_PORT`와 `AVEN_HTTPS_PORT`를 빈 포트로 두고 `AVEN_PROXY_BIND=127.0.0.1`로 설정하세요. 그 프록시가 TLS를 처리한다면 `AVEN_TLS=off`로 두고 선택한 포트로 전달하세요. `aven-server`를 재시작합니다.
- **DNS가 퍼지지 않았거나 인증서가 발급되지 않는 경우.** 공개 URL로 처음 설치하면 대시보드 이름과 서비스 기본 도메인 아래의 임의 이름으로 DNS를 조회합니다. 대시보드 이름이 해석되면 최대 90초 동안 HTTPS 요청을 보내 인증서 발급을 시작하고 결과를 확인합니다. 점검 결과는 경고로 표시하며 설치는 유지합니다. NAT에서 헤어핀 라우팅이 지원되지 않으면 서버 안에서만 점검에 실패할 수 있으므로 외부 브라우저에서도 확인하세요. `docker logs aven-proxy`에서 ACME 오류를 볼 수 있습니다. 인터넷에서 80번과 443번 포트에 닿아야 하며, A/AAAA 레코드가 실제로 응답하는 서버 주소를 가리켜야 합니다.
- **Docker 권한, 또는 데몬이 멈춤.** 설치 스크립트는 root로 `docker info`를 실행합니다. 권한 실패는 `cannot use its socket`이라고 하고 `docker info` 출력을 붙입니다. 데몬이 멈춘 경우는 `not running`이라고 하고 같은 출력을 붙입니다. `systemctl status docker`로 "inactive"와 소켓 오류를 구분합니다. unit은 `aven-server`를 root로 실행합니다. 다른 사용자로 바이너리를 직접 시작하면, 그 사용자가 Docker 소켓을 열 수 없을 때 `docker is not reachable`과 `may this user use its socket?`으로 실패합니다. unit 파일이 구성하는 방식은 rootless Docker가 아닙니다.
- **방화벽 또는 IPv6.** Docker로 포트를 publish해도 ufw의 INPUT 체인을 타지 않습니다. env 예시도 TCP 프록시 포트에 대해 같은 말을 합니다. 호스트 방화벽이 보게 하려면 `DOCKER-USER` 체인에 규칙을 넣어야 합니다. 머신 앞의 클라우드 보안 그룹은 별개이고 80/443을 막을 수 있습니다. 기본 publish는 `80:80`, `443:443`, `443/udp`이고 Docker가 바인드하는 모든 인터페이스입니다. 호스트에 동작하는 공인 IPv6가 없으면 그 주소의 AAAA를 알리지 마세요. 도메인별 IPv6 주소(`AVEN_IPV6_POOL`)는 선택이고, 첫 인증서에 필요하지 않습니다.
- **agent가 연결되지 않음.** 새 머신에서 `systemctl status aven-agent`와 `journalctl -u aven-agent`를 보세요. `/var/lib/aven-agent/credentials.json`이 생기지 않으면 설치 스크립트는 `the agent did not join within 60s`로 끝나고, 토큰이 잘못됐거나 만료됐을 수 있다고 합니다. agent 로그는 `enrollment HTTP 401`입니다. 그 상태의 API 본문은 `invalid join token`(토큰이 64자가 아님) 또는 `invalid or expired join token`입니다. agent는 그 본문이 아니라 상태 코드만 기록합니다. 토큰을 새로 만드세요. agent가 있는 머신에서 넘긴 `https://` URL의 메인 서버에 닿아야 합니다(`curl -fsSI https://aven.example.com/install-agent.sh`). 리다이렉트는 따라가지 않습니다. agent 머신의 Docker는 `docker info`에 응답해야 합니다. 등록 이후 연결이 끊기면 `disconnected from server; containers keep running`이라고 기록하고 agent가 다시 시도합니다. 그 WebSocket이 돌아올 때까지 노드는 오프라인으로 보입니다. 이 연결을 위해 agent 머신에 들어오는 포트는 필요 없습니다.
- **`AVEN_ADMIN_PASSWORD must be set to at least 8 characters`:** `/etc/aven/aven.env`에 넣고 재시작하세요. 설치 스크립트는 8자보다 짧은 비밀번호를 거부하고, env 파일에서 값이 한 줄이기 때문에 탭, 줄바꿈, 따옴표, 백슬래시, `$`, 백틱, 공백도 거부합니다.
- **빌드가 `railpack을 찾을 수 없습니다 (AVEN_RAILPACK_BIN)`로 실패:** Railpack을 `/usr/local/bin/railpack`에 설치하거나 `AVEN_RAILPACK_BIN`을 설정하세요.
- **basic auth를 건 도메인이 `503 authentication is misconfigured`로 응답함**(이전 버전 agent가 있는 노드에서는 모든 비밀번호를 거부함): 저장된 비밀번호가 없거나 읽을 수 없어서 Aven이 도메인을 막은 상태입니다. `journalctl -u aven-server`에 `basic auth has no usable password`와 호스트가 표시됩니다. 대시보드에서는 서비스의 네트워크 설정에 있는 도메인에 표시됩니다. basic auth 비밀번호를 다시 저장하거나, 공개해도 되는 도메인이면 basic auth를 해제하세요. 이전 버전은 이런 도메인을 비밀번호 없이 공개했으므로 업그레이드 전에 누가 접속할 수 있었는지 확인하세요.
- **LAN에서 일반 HTTP로 로그인**(평가용만): `AVEN_INSECURE_COOKIE=1`을 설정하세요. 세션 쿠키는 기본적으로 `Secure`입니다. 대시보드 URL이 `http://localhost`이면 설치 스크립트가 이 값을 직접 넣습니다.

## 알려진 한계

[기능 안정성](feature-stability.ko.md) 표와 코드에 맞춘 내용입니다.

- 제어 평면은 메인 서버의 SQLite 데이터베이스 하나입니다. 이 트리에는 두 번째 제어 평면 복제본이 없습니다.
- 이 트리에는 git receive-pack 서버가 없습니다. push 배포는 GitHub, GitLab, Gitea, Forgejo의 웹훅을 씁니다.
- 앱 sleep, cron 일정, 웹 대시보드, Cloudflare Tunnel 진입, AI 어시스턴트는 실험적입니다. 이유는 그 표에 있습니다. 대시보드는 설치하면 쓰는 UI입니다. `web/`에는 컴포넌트 테스트나 종단간 테스트가 없습니다.
- 인증서 알림(`domain.cert_expiring`, `domain.cert_invalid`)은 DNS가 노드를 바로 가리키는 사용자 지정 도메인과, 여러 노드에서 서비스하는 생성 도메인을 봅니다. Cloudflare 프록시나 터널 뒤의 도메인, 와일드카드 도메인, 노드 하나에서만 서비스하는 생성 도메인, TLS가 `off`나 `internal`인 도메인, 멈춘 서비스, 대시보드 자신의 주소는 보지 않습니다. 이런 도메인은 따로 모니터링하세요. 자세한 내용은 [API 문서](api-v1.md#notifications-metric-alerts-and-usage)에 있습니다.
- 원격 서버 백업은 제어 평면만 다루며, 인스턴스 owner가 켜기 전에는 돌지 않습니다.
- 논리 백업과 PITR은 켜기 전에는 돌지 않습니다. 여기서 PITR은 Postgres WAL과 MySQL binlog이며, 모든 데이터베이스가 아닙니다.
- 설치 스크립트는 DNS 이름이 해석되는 주소가 이 서버의 네트워크 인터페이스에 있는지만 봅니다. NAT나 클라우드 공인 IP 뒤에서는 확인할 수 없어서 안내만 합니다.
- 인증서는 호스트 이름마다 첫 핸드셰이크 때 발급되고, 80과 443이 닿을 때만 됩니다. 설치 스크립트는 대시보드 이름에 대해서만 첫 요청을 보냅니다.
- Aven 위의 `aven-server`(자기 업그레이드 컨테이너)는 특권 컨테이너이고 Docker 소켓을 마운트합니다. 그 경로는 [Aven on Aven](aven-on-aven.ko.md)에 있고, 선택입니다.
