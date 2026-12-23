---
title: API 토큰과 자동화
description: CI와 스크립트에서 Aven을 안전하게 사용합니다.
---

API 토큰은 비밀번호 대신 쓰는 열쇠입니다. 접근할 범위와 역할, 만료일을 정할 수 있어서 자동화에 알맞습니다.

```try /account/?section=tokens
# CI용 토큰 만들기
- 이름에 ci를 넣고, 역할을 **Member**로 바꿉니다.
- **토큰 만들기**를 누릅니다. 토큰은 이때 한 번만 보입니다. => call POST /tokens
```

## GitHub Actions에서 배포하기

토큰을 저장소의 비밀값 `AVEN_TOKEN`으로 저장하고 워크플로를 만드세요. 주소와 이름은 내 것으로 바꿉니다.

```yaml
name: deploy
on:
  push:
    branches: [main]
jobs:
  deploy:
    runs-on: ubuntu-latest
    env:
      AVEN_URL: https://aven.example.com
      AVEN_TOKEN: ${{ secrets.AVEN_TOKEN }}
    steps:
      - uses: actions/checkout@v4
      - run: curl -fsSL $AVEN_URL/install.sh | sh -s -- --server $AVEN_URL
      - run: ~/.local/bin/aven link -p hello -e production -s web
      - run: ~/.local/bin/aven up
```

푸시할 때 배포만 하면 된다면 [GitHub 자동 배포](github.md)가 더 간단합니다. 이 방법은 테스트나 빌드를 먼저 돌려야 할 때 쓰세요.

## 범위 고르기

| 범위 | 접근할 수 있는 곳 |
| --- | --- |
| 환경 | 환경 하나. CI에 권합니다. |
| 프로젝트 | 프로젝트 하나의 모든 환경 |
| 작업 공간 | 작업 공간에서 내가 볼 수 있는 프로젝트 |
| 인스턴스 | 서버 운영 기능. 프로젝트에는 접근하지 못합니다. |

==토큰은 만든 사람의 권한을 넘지 못합니다==. 만든 사람이 프로젝트에서 빠지면 토큰도 그 프로젝트를 쓸 수 없습니다.

## API 직접 부르기

```sh
curl -H "Authorization: Bearer $AVEN_TOKEN" https://aven.example.com/api/projects
```

모든 요청은 [HTTP API(영문)](https://github.com/turin-dev/aven/blob/main/docs/api-v1.md)와 [GraphQL(영문)](https://github.com/turin-dev/aven/blob/main/docs/graphql.md)에 있습니다.

## 안전하게 쓰기

- ==만료일을 정하고 용도마다 토큰을 따로 만드세요==.
- 노출됐다면 같은 화면에서 바로 **폐기**하세요.
- 토큰을 저장소에 커밋하지 마세요.
