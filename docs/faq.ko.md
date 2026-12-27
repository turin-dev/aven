# 자주 묻는 질문

[문서 목록](overview.ko.md) · [English](faq.md)

## Kubernetes가 필요한가요?

아니요. Docker가 기본이며 클러스터 없이도 Aven을 쓸 수 있습니다. Kubernetes는 선택적으로 연결하는 대상입니다. 클러스터에 Aven 서비스와 데이터베이스를 배포할 수 있고, 클러스터 리소스, Helm 릴리스, CRD도 관리할 수 있습니다. 노드 간 사설 네트워크와 샌드박스 같은 일부 기능은 아직 클러스터에서 쓸 수 없습니다. 자세한 내용은 [Kubernetes 지원 안내](kubernetes-support.md)를 보세요.

## 운영 환경에 써도 되나요?

만든 사람들이 실제 서비스에 쓰고 있지만 아직 젊은 프로젝트입니다. 부족한 부분이 있을 수 있으니 업그레이드 전에 릴리스 노트를 읽어 주세요. DB와 변수·비밀값 암호화 키가 있는 데이터 디렉터리(`AVEN_DATA`, 기본값 `/var/lib/aven`)는 꼭 백업하세요. 이 트리의 테스트가 덮는 범위는 [기능 안정성](feature-stability.ko.md)을 보세요.

## GitHub가 꼭 필요한가요?

아니요. Docker 이미지, Compose 파일, 템플릿, 로컬 디렉터리(`aven up`)로도 배포할 수 있습니다. push 자동 배포는 GitHub, GitLab, Gitea, Forgejo에서 됩니다([설정 방법](git-webhooks.ko.md)). 미리보기 환경에는 GitHub가 필요합니다.

## 어떻게 업그레이드하나요?

0.5.0으로 올리기 전에 메인 서버와 각 리전 노드에서 [Keel 이전 절차](self-hosting.ko.md#upgrading-from-keel)를 확인하세요. systemd로 설치했다면 설치 스크립트를 다시 실행하세요. `/etc/aven/aven.env`는 유지하고, 서버를 멈춘 뒤 `aven.db`와 그 옆에 있는 `-wal`, `-shm` 파일을 `AVEN_DATA` 아래 `backups/`에 복사합니다. 이전 바이너리는 `/usr/local/bin/aven-server.prev`에 남습니다. `master.key`는 따로 백업하세요. 이 키가 없으면 DB의 변수와 비밀값을 읽을 수 없습니다. 되돌릴 때는 같은 시점의 데이터베이스, 서버 바이너리와 `AVEN_AGENT_BIN_DIR`에 있는 해당 릴리스의 에이전트 배포 파일을 복원하세요. 서버가 자기 캔버스에서 실행 중이면 [Aven on Aven](aven-on-aven.ko.md) 안내에 따라 `aven-server` 서비스를 배포하세요. 에이전트 자동 업데이트와 복원 절차는 [백업과 업그레이드](self-hosting.ko.md#8-백업과-업그레이드)를 보세요.

## Railway나 Dokploy에서 옮겨 올 수 있나요?

Aven은 `railway.json` / `railway.toml`을 읽고 Railway 형태의 GraphQL 질의에 답합니다. `aven import dokploy`는 Dokploy 설치의 서비스, 변수, 도메인, 볼륨을 다시 만듭니다. 데이터는 옮기지 않으니 DB 내용은 평소 쓰는 덤프·복원 도구로 옮기세요.

## 왜 AGPL인가요?

누군가 Aven을 고쳐 호스팅 서비스로 제공할 때 그 개선이 공개되도록 하기 위해서입니다. 내 앱을 위해 Aven을 돌리는 데는 규모와 상관없이 추가 의무가 없습니다. 수정한 Aven을 네트워크로 다른 사람에게 제공할 때만 그 수정 내용을 공개해야 합니다.
