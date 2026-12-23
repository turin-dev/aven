---
title: Aven 둘러보기
description: Aven이 하는 일과 대시보드의 기본 구조를 5분 안에 익힙니다.
---

Aven은 내 서버에 설치하는 배포 플랫폼입니다. 앱과 데이터베이스를 Docker 컨테이너로 실행하고, 도메인과 HTTPS 인증서, 로그, 백업을 한 대시보드에서 관리합니다. ==서버 비용 말고는 사용료가 없습니다==.

```try /?project=prj_demo&env=env_prod
# 예시 프로젝트 둘러보기
- 캔버스에서 **api** 카드를 누릅니다. 서비스 패널이 열립니다. => open svc=svc_api
- 패널 위쪽의 **변수** 탭을 엽니다. `DATABASE_URL`이 postgres를 참조합니다. => open tab=variables
- **지표** 탭에서 CPU와 메모리를 봅니다. => open tab=metrics
- 왼쪽 메뉴에서 서버 모양 아이콘을 눌러 **노드** 화면으로 갑니다. => open /nodes/
```

## 알아 둘 이름

| 이름 | 뜻 |
| --- | --- |
| 프로젝트 | 함께 움직이는 서비스 묶음입니다. 예시의 acme-shop이 프로젝트입니다. |
| 환경 | 프로젝트 안의 독립된 공간입니다. 운영용 production과 시험용 환경을 나눌 수 있습니다. |
| 서비스 | 앱이나 데이터베이스 하나입니다. 캔버스의 카드 하나에 해당합니다. |
| 배포 | 서비스의 한 버전을 빌드하고 실행한 기록입니다. |
| 노드 | 컨테이너가 실제로 도는 서버입니다. |

카드 사이의 점선은 변수 참조를 나타냅니다. api가 postgres의 접속 주소를 참조하면 두 카드가 이어집니다.

## 다음 순서

1. [서버에 설치](install.md)합니다.
2. [첫 서비스를 배포](first-service.md)합니다.
3. [변수](variables.md)와 [데이터베이스](databases.md)를 연결합니다.

기능별 완성도는 [기능 안정성 표](https://github.com/turin-dev/aven/blob/main/docs/feature-stability.ko.md)에서 확인하세요.
