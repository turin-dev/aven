---
title: 서비스끼리 통신하기
description: 서비스를 인터넷에 열지 않고 서로 연결합니다.
---

같은 환경의 서비스는 비공개 네트워크로 이어져 있습니다. ==서비스 이름이 곧 주소입니다==.

```try /?project=prj_demo&env=env_prod&svc=svc_store
# storefront가 api를 부르는 방법 보기
- storefront의 **변수** 탭을 엽니다. `API_URL`의 눈 모양 아이콘을 누르면 api를 참조하는 값이 보입니다. => open tab=variables
- 패널을 닫고 **api** 카드를 엽니다. => open svc=svc_api
- **설정** 탭의 비공개 네트워킹에서 **연결 예시**를 펼쳐 봅니다. => open tab=settings
```

## 주소 쓰는 법

| 주소 | 쓰는 곳 |
| --- | --- |
| `http://api:8080` | 같은 환경의 서비스 |
| `http://api.production.aven.internal:8080` | 전체 이름이 필요할 때 |
| 변수 참조 | 이름이나 포트가 바뀌어도 따라가야 할 때 |

==변수로 참조하는 방법을 권합니다==. 이름을 바꾸면 다음 배포에서 자동으로 반영됩니다.

```
API_URL=http://${{api.AVEN_PRIVATE_DOMAIN}}:8080
```

비공개 네트워크 안에서는 https 대신 http를 씁니다.

## 연결이 안 될 때

앱은 `localhost` 대신 `0.0.0.0`이나 ::에서 요청을 받아야 합니다. `localhost`에서만 받으면 다른 컨테이너가 접속할 수 없습니다.

실행 중인 컨테이너 안에서 이름과 포트를 확인할 수 있습니다.

```sh
aven netdiag api 8080
```

환경이 다르면 비공개 주소로 연결되지 않습니다. staging의 서비스는 production의 서비스를 이름으로 부를 수 없습니다.

## 외부에서 TCP로 접속하기

웹이 아닌 프로토콜을 밖에 열어야 한다면 TCP 프록시를 켭니다. 서비스가 도는 노드에 공인 IP가 있어야 합니다.

```sh
aven tcp-proxy enable --port 5432
```

> 데이터베이스를 인터넷에 여는 일은 꼭 필요할 때만 하고, 끝나면 `aven tcp-proxy disable`로 닫으세요.
