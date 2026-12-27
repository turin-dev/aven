---
title: 변수와 비밀값
description: 환경 변수를 추가하고 다른 서비스의 값을 참조합니다.
---

변수를 바꾸면 ==바로 적용되지 않고 변경사항으로 쌓입니다==. 여러 개를 고친 뒤 한 번에 배포할 수 있습니다.

```try /?project=prj_demo&env=env_prod&svc=svc_api
# 변수를 추가하고 배포하기
- **변수** 탭을 엽니다. => open tab=variables
- **새 변수**를 누르고 이름에 `FEATURE_X`, 값에 on을 넣은 뒤 **추가**를 누릅니다.
- 화면에 나타난 변경사항 막대에서 **배포**를 누릅니다. => call PATCH /instances/*?deploy=1
- 배포가 끝날 때까지 기다립니다. 이제 새 컨테이너가 이 값을 씁니다. => live
```

## 다른 서비스의 값 참조하기

값에 참조를 쓰면 배포할 때 실제 값으로 바뀝니다. 비밀번호를 복사해 둘 필요가 없습니다.

```
DATABASE_URL=${{postgres.DATABASE_URL}}
API_URL=http://${{api.AVEN_PRIVATE_DOMAIN}}:8080
```

값 칸에 여는 괄호 두 개까지 입력하면 고를 수 있는 변수가 나옵니다.

## 여러 개를 한 번에 넣기

**RAW 편집**을 열고 `.env` 파일의 내용을 붙여 넣으세요. CLI로도 할 수 있습니다.

```sh
aven variables --import .env
aven redeploy
```

## 비밀값 봉인하기

봉인한 변수는 배포할 때만 쓰이고 대시보드, API, CLI에 다시 표시되지 않습니다. ==봉인은 되돌릴 수 없습니다==. 값을 다시 보고 싶다면 변수를 지우고 새로 만들어야 합니다.

```sh
aven variables --seal SESSION_SECRET
```

여러 서비스가 같은 값을 쓴다면 **공유 변수**에 한 번만 저장하세요.
