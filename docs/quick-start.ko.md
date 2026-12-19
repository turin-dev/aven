# 빠른 시작

[문서 목록](overview.ko.md) · [English](quick-start.md)

Linux 설치 스크립트는 [`install-server.sh`](../install-server.sh)입니다. 명령은 하나지만, 직접 운영하는 머신과 Docker가 필요하고, 자동 TLS를 쓰려면 내가 관리하는 도메인의 DNS도 필요합니다. 서버와 도메인 비용은 따로 냅니다. 이 저장소는 사용량 요금을 받지 않습니다.

Windows 10/11에서 네이티브 Windows 서비스로 실행하는 길은 다릅니다. [Windows 가이드](windows-native.ko.md)를 보세요. Windows Server 에디션은 Docker Desktop 지원 대상이 아닙니다. 아래는 Linux 경로입니다.

Windows Server를 리전 호스트로 쓰려면 Hyper-V Ubuntu VM을 만들고 [Windows Server 리전 설치 안내](windows-hyperv-region.ko.md)를 따르세요.

### 필요한 것

처음 설치할 때 사전 점검에 실패하면 기본적으로 설치를 중단합니다. 터미널에서는 결과를 보고 계속 진행할 수 있습니다. 무인 설치에서는 `--skip-checks`를 주면 점검 결과를 출력하고 실패해도 계속합니다. `--yes`만 주면 실패한 점검에서 멈춥니다.

- **머신.** Linux, amd64(`x86_64`) 또는 arm64(`aarch64`), systemd(`systemctl`과 `/run/systemd/system`). `curl`, `tar`, 그리고 `sha256sum` 또는 `openssl`.
- **Docker.** root로 `docker info`를 실행했을 때 데몬이 응답해야 합니다. systemd 유닛은 `aven-server`를 root로 실행합니다. Docker가 없으면 설치 질문에 동의하거나 `--install-docker`를 주어 get.docker.com에서 설치할 수 있습니다. Docker 엔진 버전을 확인할 수 없거나 20.10 이전 버전으로 판별되면 경고를 표시합니다.
- **메모리와 디스크.** 총 메모리가 512 MiB 미만이거나 `/var/lib` 또는 Docker 데이터 디렉터리가 있는 파일시스템의 여유 공간이 2 GiB 미만이면 점검에 실패합니다. Docker 데이터 경로는 확인할 수 있을 때 검사합니다. 최솟값을 충족해도 메모리가 약 1 GiB 미만이거나 디스크 여유 공간이 10 GiB 미만이면 경고합니다. 앱 이미지, 빌드, 데이터베이스 볼륨에 쓸 공간도 확보하세요.
- **메인 서버 포트.** `caddy:2-alpine` 프록시는 80/tcp, 443/tcp, 443/udp(HTTP/3)를 사용합니다. `ss`로 확인했을 때 기존 `aven-proxy` 이외의 프로그램이 이 포트를 사용하면 점검에 실패합니다. `ss`가 없으면 포트를 확인할 수 없다는 경고를 표시합니다. 대시보드 API의 기본 수신 주소는 `127.0.0.1:7070`입니다.
- **자동 TLS를 위한 이름과 DNS.** 대시보드용 `https://` 이름(예: `aven.example.com`). 서비스 호스트 이름을 자동으로 만들려면 `apps.example.com` 같은 기본 도메인. 인증서가 필요한 첫 요청 전에 이 서버를 가리키게 합니다.

  | 이름 | 종류 | 값 |
  | --- | --- | --- |
  | `aven.example.com` | A 그리고/또는 AAAA | 이 서버의 공인 주소 |
  | `*.apps.example.com` | A 그리고/또는 AAAA | 같은 주소 |

  인증서는 호스트 이름마다 첫 TLS 핸드셰이크 때 받습니다(HTTP-01 또는 TLS-ALPN). 와일드카드 이름 자체에 인증서 하나를 요청하지는 않습니다. 인터넷에서 80과 443에 닿아야 합니다. 입력한 기본 도메인이 `AVEN_BASE_DOMAIN`이 됩니다.

  도메인이 없으면 대시보드는 그 머신의 `http://localhost:7070`에만 열립니다.

서버를 더 두는 것은 선택입니다. 추가 머신에는 Docker가 있어야 하고, 메인 서버에 HTTPS로 닿아야 합니다. 서로 다른 머신의 서비스가 통신할 때는 mesh가 각 노드에 설정한 사설 주소의 7443번 포트(기본값)를 사용합니다. Tailscale이나 WireGuard 주소를 쓸 수 있습니다.

0.5.0으로 올리기 전에 메인 서버와 각 리전 노드에서 [Keel 이전 절차](self-hosting.ko.md#upgrading-from-keel)를 따르세요. `keel-proxy`가 실행 중인 호스트에서는 새 서버나 에이전트를 시작하기 전에 `docker stop keel-proxy`를 실행하세요. 인증서 볼륨은 보존하고, `keel-caddy-data`를 사용했다면 소유권과 권한을 유지한 채 내용을 `aven-caddy-data`로 복사하세요.

### 스크립트를 읽고 실행

이 체크아웃을 메인 서버에 설치하려면 [`make all`로 빌드](build-from-source.ko.md)하고 `install-server.sh`를 검토한 뒤 저장소 루트에서 `sh ./install-server.sh --from-dir "$PWD"`를 실행하세요. 공개 릴리스를 설치하려면 별도 디렉터리에서 아래 명령을 실행하세요.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh          # 또는: sh install-server.sh --help
sh install-server.sh
```

일반 사용자로 실행합니다. 스크립트가 `sudo`로 스스로를 다시 실행합니다. `sudo sh`로 파이프하면 sudo-rs(Ubuntu 25.10부터 기본 sudo)가 스크립트를 터미널의 백그라운드에 두어 질문을 할 수 없으므로, `--yes`가 없으면 멈추고 그 이유를 출력합니다.

터미널에서는 먼저 영어 또는 한국어를 선택합니다. `--lang en`이나 `--lang ko`로 미리 지정할 수도 있습니다. 이어서 메인 서버(대시보드와 API) 또는 리전 서버를 선택합니다. 메인 서버에서는 대시보드 주소를 입력하세요. 비워 두면 localhost를 사용합니다. 공개 URL을 쓰면 서비스용 기본 도메인을 정하고 원할 경우 Let’s Encrypt 이메일을 입력합니다. `admin@local` 비밀번호를 직접 입력하거나 Enter를 눌러 생성하세요. 점검 결과와 설치 요약을 확인하고 동의하면 아래 파일을 설치합니다. 릴리스에서 다운로드하는 경우 설치 전에 체크섬을 검증합니다.

메인 서버를 무인 설치할 때도 같은 스크립트를 사용하세요. 로컬 빌드를 설치할 때는 `--from-dir "$PWD"`를 추가하세요.

```sh
sudo sh install-server.sh --yes \
  --public-url https://aven.example.com \
  --base-domain apps.example.com \
  --acme-email you@example.com
```

### 메인 서버 설치가 바꾸는 것

- `/usr/local/bin/aven-server`와 `/usr/local/bin/aven`
- `/usr/local/bin/railpack`. `--no-railpack`을 주거나 `railpack`이 이미 `PATH`에 있으면 건너뜁니다(스크립트가 받는 Railpack 릴리스 기본값은 v0.42.0)
- `/usr/local/lib/aven/`의 agent와 CLI 다운로드
- `/etc/systemd/system/aven-server.service`
- `/etc/aven/aven.env`(모드 0600)와 `/etc/aven/aven.env.example`
- 첫 기동 때 `/var/lib/aven`(`aven.db`, `master.key`, `session.key`, `logs/`), 이름이 `aven`인 Docker 네트워크, 볼륨 `aven-caddy-data`, `aven-caddy-config`, `aven-proxy-wake`를 가진 `aven-proxy` 컨테이너

새 리전 서버에서는 메인 서버의 HTTPS URL, 일회용 참여 토큰, 사설 주소(선택)를 입력합니다. 메모리, 디스크, Docker를 점검한 뒤 메인 서버의 `install-agent.sh`를 실행합니다. 이 스크립트가 `/usr/local/bin/aven-agent`를 설치하고 `/etc/aven-agent/agent.env`에 `AVEN_*` 설정을 기록한 뒤 `aven-agent.service`를 활성화합니다. 노드 자격 증명은 `/var/lib/aven-agent/credentials.json`에 저장합니다.

메인 서버를 먼저 업그레이드해도 `keel-agent.service`로 실행 중인 노드는 기존 바이너리를 유지합니다. 해당 노드의 유닛, 설정, CA 인증서와 자격 증명을 이전한 뒤, 업그레이드한 메인 서버에서 `install-agent.sh`를 받아 `sudo sh ./install-agent.sh --server https://aven.example.com`을 한 번 실행하세요. 저장된 자격 증명으로 `aven-agent.service`를 시작합니다.

### 켜졌는지 확인

```sh
systemctl is-active aven-server
curl -fsS -o /dev/null http://127.0.0.1:7070/api/cli/downloads
docker ps --filter name=aven-proxy --format '{{.Names}} {{.Status}}'
```

설치 스크립트는 그 URL이 응답할 때까지 기다린 뒤 대시보드 주소를 출력하고, 비밀번호를 새로 만들었으면 그것도 보여 줍니다. `admin@local`로 로그인합니다. 한국어 UI 이름은 **어드민 → Owner · 초기 설정**(`/admin/?section=setup`)입니다. 영어 UI 이름은 **Admin → Owner · Setup**입니다.

프로젝트를 열고 캔버스에서 **추가**를 눌러 서비스를 배포합니다. 설치 옵션 전체, 직접 설치, 백업과 복원(PITR 포함), 업그레이드, 제거, 아래 실패 상황의 긴 설명은 [셀프 호스팅 가이드](self-hosting.ko.md)에 있습니다.

### 안 올라오면

- **80 또는 443 포트를 이미 사용 중인 경우.** 메인 서버의 사전 점검에서 가능한 경우 포트를 사용 중인 프로그램을 표시합니다. 포트를 비운 뒤 다시 시도하세요. 점검을 무시하고 진행해도 포트가 계속 사용 중이면 프록시가 시작되지 않을 수 있습니다. `journalctl -u aven-server`로 오류를 확인하세요.
- **DNS 또는 TLS 경고.** 공개 URL로 처음 설치하면 대시보드 이름과 기본 도메인 아래의 임의 이름으로 DNS를 조회합니다. 대시보드 이름이 해석되면 최대 90초 동안 HTTPS 요청을 보내 인증서 발급을 시작하고 결과를 확인합니다. 이 점검에 실패해도 설치는 유지됩니다. DNS와 인바운드 포트, `docker logs aven-proxy`를 확인하세요.
- **Docker.** root로 `docker info`가 되어야 합니다. "not running"과 "cannot use its socket"은 다른 오류입니다. 뒤의 것은 권한 문제입니다.
- **방화벽 또는 IPv6.** Docker가 publish한 포트는 ufw의 INPUT 체인을 타지 않습니다. 호스트 앞의 클라우드 방화벽은 그대로 적용됩니다. 이 호스트가 응답하지 않는 주소로 AAAA를 만들면 IPv6를 선호하는 클라이언트만 실패하고 IPv4는 됩니다.
- **agent가 붙지 않음.** `journalctl -u aven-agent`. 참여 토큰은 한 번만 쓸 수 있습니다. 기본 수명은 1시간입니다(API는 60초에서 24시간까지 받습니다). 메인 서버의 `AVEN_PUBLIC_URL`은 `https://` 주소여야 합니다.

설치를 시작해 시스템을 변경하던 중 단계가 실패하면 로컬 로그에서 원인을 찾아보고, 가능한 경우 `/var/log/aven-install-*.log`에 비공개 오류 보고서를 저장합니다. 보고서에는 버전, 서버 역할, 실패 단계, 점검 결과, 오류 메시지와 로그 마지막 부분이 들어가며, 비밀번호, 토큰, 키, 이메일과 IP 주소, 호스트 이름은 지웁니다. 터미널에서는 보고서를 열어 보고 `report.aven.turin.my`로 보낼지 정할 수 있습니다. `--report`를 주면 묻지 않고 보내고, `--no-report`를 주면 로컬에만 보관합니다. 무인 실행의 기본값은 로컬 보관입니다. [문제 해결](self-hosting.ko.md#troubleshooting)을 참고하세요.

### 직접 설치하거나 제거

직접 설치하려면 [셀프 호스팅 가이드 3–6단계](self-hosting.ko.md#3-build)를 따르세요. 0.5 서버나 에이전트를 제거하려면 해당 호스트에서 0.5 설치 스크립트로 `sh install-server.sh --uninstall`을 실행하세요. 서비스, 바이너리와 `aven-proxy`를 제거하고 메인 서버의 설정, 데이터, 프록시 볼륨은 남깁니다. 리전 서버에서는 에이전트 자격 증명도 지우므로 노드를 다시 등록해야 합니다. 앱 컨테이너와 볼륨, Docker, Railpack은 일반 제거와 전체 삭제 모두에서 보존합니다.

메인 서버 데이터를 함께 지우려면 먼저 데이터 디렉터리 밖에 데이터베이스와 `master.key`를 백업하세요. `sh install-server.sh --uninstall --purge`는 Aven 설정을 지우고 Docker에 프록시 볼륨과 `aven` 네트워크 제거를 요청합니다. 삭제 대상은 심볼릭 링크를 거치지 않는 `/var/lib/aven`뿐이며 그 안에 일반 파일인 `aven.db`(심볼릭 링크 제외)가 있어야 합니다. `keel.db`, `keel.db-wal`, `keel.db-shm` 중 하나라도 있으면 이 디렉터리를 보존합니다. `/var/lib/keel`, 사용자 지정 데이터 경로와 심볼릭 링크 경로는 보존합니다. 사용자 지정 다운로드 디렉터리에서는 설치 스크립트가 관리하는 바이너리만 삭제합니다.

터미널에서는 제거할지 확인하며, 메인 서버에서 `--purge`를 쓰면 `delete`도 직접 입력해야 합니다. 터미널 없이 제거하려면 `--yes`가 필요합니다. `--yes`를 주면 터미널에서도 두 확인 절차를 모두 건너뜁니다. 업그레이드를 되돌릴 때 같은 시점의 데이터베이스, 서버 바이너리와 에이전트 배포 파일을 복원하는 순서는 [백업과 업그레이드](self-hosting.ko.md#8-백업과-업그레이드)를 보세요.
