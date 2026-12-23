---
title: 첫 서비스 배포하기
description: Docker 이미지 하나를 배포하고 접속 주소를 붙입니다.
---

서비스를 만들면 Aven이 ==바로 첫 배포를 시작합니다==. nginx 이미지로 전체 과정을 해 보세요.

```try /?project=prj_demo&env=env_prod
# nginx를 배포하고 주소 붙이기
- 캔버스 오른쪽 위의 **추가**를 누릅니다. => open new=1
- **Docker 이미지**를 고릅니다. => open new=image
- 목록에서 **nginx:alpine**을 고릅니다. => call POST /projects/*/services
- 배포가 **활성**이 될 때까지 몇 초 기다립니다. => live
- **설정** 탭으로 갑니다. => open tab=settings
- 공개 네트워킹에서 **도메인 생성**을 누르고, 열린 칸에서 한 번 더 누릅니다. => call POST /domains
```

## 내 코드를 배포하려면

**추가** 메뉴에서 소스를 고릅니다.

| 소스 | 이럴 때 고릅니다 |
| --- | --- |
| GitHub 저장소 | 푸시할 때마다 자동으로 배포하고 싶을 때 |
| Docker 이미지 | 이미 만들어 둔 이미지가 있을 때 |
| Docker Compose | compose 파일의 서비스를 한 번에 가져올 때 |
| 템플릿 | 널리 쓰는 앱을 바로 띄울 때. [템플릿](templates.md)을 보세요. |
| 빈 서비스 | 내 컴퓨터의 폴더를 올릴 때. [CLI](cli.md)를 보세요. |

GitHub 저장소를 고르면 Dockerfile이 있을 때 그 파일로 빌드합니다. 없으면 Railpack이 언어를 감지해 빌드합니다.

## 앱이 지켜야 할 것

앱은 `PORT` ==환경 변수의 포트에서 요청을 받아야 합니다==. 기본값은 8080입니다. 다른 포트를 쓴다면 서비스의 **설정 → 네트워킹 → 포트**에 적어 주세요.

```js
http.createServer(handler).listen(process.env.PORT)
```
