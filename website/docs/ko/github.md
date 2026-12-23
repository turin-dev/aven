---
title: GitHub 자동 배포
description: 저장소를 연결하고 푸시할 때마다 자동으로 배포합니다.
---

저장소를 연결하면 정해 둔 브랜치에 ==푸시할 때마다 새 배포가 시작됩니다==.

```try /?project=prj_demo&env=env_prod&svc=svc_api&tab=settings
# CI를 통과한 커밋만 배포하기
- 소스 항목에서 **CI 대기**를 켭니다.
- 화면에 나타난 변경사항 막대에서 **배포**를 누릅니다. => call PATCH /instances/*?deploy=1
- 배포가 끝날 때까지 기다립니다. => live
```

## 1. 서버에 GitHub 연결 준비하기

서버 관리자가 한 번만 하면 됩니다. GitHub의 **Settings → Developer settings → OAuth Apps**에서 앱을 만들고 콜백 주소에 다음을 넣습니다. 주소는 내 대시보드 주소로 바꾸세요.

```
https://aven.example.com/api/github/oauth/callback
```

발급받은 값을 메인 서버의 `/etc/aven/aven.env`에 넣고 서버를 재시작합니다. 웹훅 비밀값은 설치할 때 자동으로 만들어져 있습니다.

```
AVEN_GITHUB_CLIENT_ID=발급받은_ID
AVEN_GITHUB_CLIENT_SECRET=발급받은_비밀값
```

```sh
sudo systemctl restart aven-server
```

## 2. 저장소 배포하기

캔버스에서 **추가 → GitHub 저장소**를 누르고 저장소를 고릅니다. 그다음 서비스 설정의 **소스**에서 배포할 브랜치를 확인하세요.

## 자동 배포 조절하기

| 설정 | 하는 일 |
| --- | --- |
| CI 대기 | GitHub CI를 통과한 커밋만 배포합니다. |
| 루트 디렉터리 | 모노레포에서 이 서비스의 폴더를 정합니다. |
| 감시 경로 | 푸시가 이 경로를 건드릴 때만 배포합니다. |

모노레포라면 ==루트 디렉터리와 감시 경로를 함께 정하세요==. 다른 서비스만 고친 푸시로 다시 배포되는 일을 막을 수 있습니다.

## 푸시해도 배포되지 않을 때

- 푸시한 브랜치가 서비스에 연결된 브랜치와 같은지 확인하세요.
- GitHub 저장소의 **Settings → Webhooks**에서 최근 전송이 성공했는지 보세요.
- 감시 경로를 정했다면 바꾼 파일이 그 안에 있는지 확인하세요.

PR마다 미리보기를 띄우려면 [환경과 PR 미리보기](environments.md)를 보세요.
