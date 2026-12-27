---
title: 도메인과 HTTPS
description: 서비스에 자동 주소나 내 도메인을 붙입니다.
---

도메인을 붙이면 Aven의 프록시가 ==인증서를 발급하고 갱신합니다==. 웹 서버를 따로 설정할 필요가 없습니다.

```try /?project=prj_demo&env=env_prod&svc=svc_store
# 두 가지 도메인 붙이기
- **설정** 탭을 엽니다. => open tab=settings
- 공개 네트워킹에서 **도메인 생성**을 누르고, 열린 칸에서 한 번 더 누릅니다. => call POST /domains
- **사용자 지정 도메인**을 누르고 `shop.example.com`을 넣은 뒤 **도메인 추가**를 누릅니다. => call POST /domains
```

## 자동 주소

**도메인 생성**은 서버의 기본 도메인 아래에 주소를 만듭니다. 다음 두 가지가 준비되어 있어야 합니다.

- 서버 설정의 `AVEN_BASE_DOMAIN`
- 그 도메인의 와일드카드 DNS 레코드. 예를 들어 `*.example.com`이 서버를 가리켜야 합니다.

기본 도메인 없이 설치했다면 "`AVEN_BASE_DOMAIN` is not set" 오류가 나옵니다. 메인 서버의 `/etc/aven/aven.env`에 값을 넣고 재시작하세요.

```sh
sudo systemctl restart aven-server
```

## 내 도메인

1. **사용자 지정 도메인**에 주소를 넣습니다.
2. 화면에 나온 레코드를 DNS 제공자에 추가합니다.
3. DNS가 퍼지면 인증서가 발급되고 상태가 바뀝니다.

CLI로도 추가하고 상태를 확인할 수 있습니다.

```sh
aven domain shop.example.com
aven domain status shop.example.com
```

## 연결이 안 될 때

- 서버의 ==80번과 443번 포트가 인터넷에서 열려 있어야== 인증서를 받을 수 있습니다.
- 서버가 IPv6로 응답하지 않는다면 AAAA 레코드를 만들지 마세요. IPv6를 먼저 쓰는 방문자만 접속에 실패합니다.
- 502가 나오면 도메인의 포트와 앱이 실제로 쓰는 포트가 같은지 확인하세요.
