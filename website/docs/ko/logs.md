---
title: 로그와 지표
description: 문제가 생긴 요청을 찾고 서비스의 자원 사용량을 봅니다.
---

앱이 표준 출력과 표준 오류에 쓴 내용이 로그에 모입니다. ==환경의 모든 서비스를 한 화면에서 검색할 수 있습니다==.

```try /logs/
# 결제 요청 찾아보기
- 로그 필터에 checkout을 입력합니다. api의 결제 요청만 남습니다. => call GET /environments/*/logs?q=checkout
- 왼쪽 메뉴 맨 위 아이콘을 눌러 캔버스로 돌아가 **api** 카드를 엽니다. => open svc=svc_api
- **지표** 탭에서 같은 시간의 CPU와 메모리를 봅니다. => open tab=metrics
```

## 필터 쓰는 법

| 입력 | 찾는 것 |
| --- | --- |
| `checkout` | 그 단어가 있는 줄 |
| `"payment failed"` | 구절이 그대로 있는 줄 |
| `checkout -200` | checkout은 있고 200은 없는 줄 |

CLI에서도 같은 문법을 씁니다.

```sh
aven logs --filter 'checkout -200'
aven logs --errors
```

## 어디부터 볼까요

- **배포가 실패했을 때.** 해당 배포의 [빌드 로그와 배포 로그](deployments.md)를 봅니다.
- **느릴 때.** 지표에서 CPU가 한도에 닿는지 봅니다. 그렇다면 [레플리카를 늘리세요](scaling.md).
- **가끔 재시작될 때.** 지표에서 메모리가 한도까지 오르는지 확인합니다.

여러 조건을 묶어 집계하려면 **쿼리** 화면에서 [avenQL](https://github.com/turin-dev/aven/blob/main/docs/avenql.ko.md)을 쓰세요.
