---
title: 트레이스
description: 느린 요청이 어디에서 시간을 썼는지 봅니다.
---

트레이스는 요청 하나가 거쳐 간 단계를 시간순으로 보여 줍니다. 로그로는 알기 어려운 느린 데이터베이스 쿼리나 외부 호출을 찾을 수 있습니다.

```try /traces/
# 결제 요청 들여다보기
- **오류만**을 눌러 실패한 요청을 남깁니다.
- **POST /api/checkout** 줄을 누릅니다. 단계별 시간이 막대로 나옵니다. => call GET /traces/*
```

==막대가 가장 긴 단계부터 보세요==. 이 예시에서는 데이터베이스의 `SELECT orders`가 큰 부분을 차지합니다.

## 켜기

**트레이스** 화면의 **트레이싱 설정**에서 서비스를 켭니다. 공개 도메인으로 오는 요청은 바로 기록됩니다.

앱 안의 단계까지 보려면 앱에 OpenTelemetry를 붙이고 다시 배포하세요. 접속 주소는 Aven이 변수로 넣어 줍니다. Node.js라면 다음 패키지로 시작할 수 있습니다.

```sh
npm install @opentelemetry/api @opentelemetry/auto-instrumentations-node
```

시작 명령은 이렇게 바꿉니다.

```
node --require @opentelemetry/auto-instrumentations-node/register server.js
```

## 필터

| 필터 | 찾는 것 |
| --- | --- |
| `@status:error` | 실패한 요청 |
| `@http.route:/api` | 특정 경로의 요청 |
| `@duration:>500` | 500ms보다 오래 걸린 요청 |

Trace ID를 알고 있다면 왼쪽 위 칸에 붙여 넣어 바로 열 수 있습니다. 앱 로그에 Trace ID를 함께 남겨 두면 로그에서 트레이스로 쉽게 넘어갑니다.
