# Windows PC를 노드로 연결

[문서 목록](overview.ko.md) · [English](windows-node.md)

Windows 10·11 PC를 기존 Aven 서버에 노드로 연결할 수 있습니다. 에이전트, 프록시, 앱은 Docker Desktop 안에서 Linux 컨테이너로 실행됩니다. Docker Desktop이 지원하지 않는 Windows Server는 [Hyper-V 안내](windows-hyperv-region.ko.md)를 보세요. 메인 Aven 서버 자체를 Windows에서 실행하려면 [Windows 네이티브 서버](windows-native.ko.md)를 보세요.

## 연결하기

1. [Docker Desktop](https://docs.docker.com/desktop/setup/install/windows-install/)을 설치합니다. `winget install Docker.DockerDesktop`으로도 설치할 수 있습니다. 실행한 뒤 Linux 컨테이너 모드를 유지하세요.
2. **어드민 → 서버 노드 → 노드 추가**에서 **Windows (Docker Desktop)**을 고르고 명령을 만듭니다.
3. PC의 PowerShell에서 명령을 실행합니다. 관리자 권한은 필요 없습니다.
4. Docker Desktop 설정에서 로그인할 때 시작하도록 켜고, Windows의 자동 절전을 끕니다.

PC에서 Aven 서버로 HTTPS 연결이 되어야 합니다. 노드의 프록시는 80과 443 포트를 씁니다. 앱을 인터넷에 공개하려면 공유기에서 TCP 80·443과 HTTP/3용 UDP 443을 PC로 전달하고, Windows 방화벽이 물으면 허용하세요.

## 실행 구조

`aven-agent` 컨테이너는 Docker 소켓과 Docker Desktop Linux VM의 호스트 네트워크·PID 네임스페이스를 쓰고 특권 모드로 실행됩니다. 따라서 Docker Desktop 안의 모든 것을 제어할 수 있습니다. 노드 인증 정보와 에이전트 실행 파일은 `aven-agent` 볼륨에 있습니다. Aven 서버가 업데이트되면 에이전트도 스스로 업데이트하고, 새 버전이 연결하지 못하면 이전 버전으로 돌아갑니다.

- 로그는 `docker logs aven-agent`로 봅니다.
- 컨테이너를 고치거나 다시 만들려면 **노드 추가**에서 새 명령을 만들어 실행하세요. 노드 인증 정보는 유지되고 새 토큰은 쓰지 않습니다.
- 제거하려면 Aven에서 노드를 제거한 뒤 `docker rm -f aven-agent aven-proxy`와 `docker volume rm aven-agent`를 실행합니다.

## 제한

- PC가 꺼져 있거나 절전 중이면 노드가 오프라인입니다. Docker Desktop은 로그인할 때 시작하므로, 재부팅 후 아무도 로그인하지 않은 동안에도 오프라인입니다.
- CPU, 메모리, 디스크 수치는 Docker Desktop의 Linux VM 기준입니다. 한도는 Docker Desktop 설정에서, WSL 2 백엔드라면 `.wslconfig`에서 바꿉니다.
- 도메인별 IPv6 주소는 쓸 수 없습니다.
