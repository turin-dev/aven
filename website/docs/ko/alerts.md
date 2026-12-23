---
title: 알림
description: 배포 실패나 높은 사용량을 Discord, Slack, 이메일로 받습니다.
---

알림은 두 부분으로 나뉩니다. 규칙은 언제 알릴지, 채널은 어디로 보낼지 정합니다.

```try /observability/
# CPU 알림 만들기
- 알림 규칙에서 **규칙 추가**를 누르고, 기본값 그대로 **저장**합니다. => call POST /alert-rules
- 왼쪽 아래 톱니바퀴를 누르고 **알림 채널**을 엽니다. => open section=notifications
```

## 채널 만들기

**설정 → 알림 채널 → 채널 추가**에서 종류를 고릅니다.

| 종류 | 필요한 것 |
| --- | --- |
| Discord, Slack | 채널에서 만든 웹훅 URL |
| Webhook | JSON을 받을 https 주소 |
| 이메일 | 서버에 설정된 SMTP와 받는 사람 |

만든 뒤 종이비행기 모양 버튼으로 시험 메시지를 보내 보세요.

## 추천하는 이벤트

처음에는 ==바로 대응해야 하는 것만 고르세요==. 너무 많이 받으면 중요한 알림을 놓치기 쉽습니다.

- 배포 실패와 크래시
- 백업 실패
- 노드 연결 끊김
- 볼륨 상한 초과
- 지표 알림

## 좋은 규칙 만들기

==지속 시간을 두면 잠깐 튄 값에는 울리지 않습니다==. CPU 80% 초과가 2분 넘게 이어질 때처럼 정하세요. 값이 돌아오면 해결됐다는 알림이 갑니다.

## 웹훅이 진짜인지 확인하기

서명 키를 정하면 요청에 `X-Aven-Signature` 헤더가 붙습니다. 받은 본문으로 같은 값을 계산해 비교하세요.

```js
const expected = 'sha256=' + createHmac('sha256', secret).update(rawBody).digest('hex')
const valid = signature.length === expected.length
  && timingSafeEqual(Buffer.from(signature), Buffer.from(expected))
```
