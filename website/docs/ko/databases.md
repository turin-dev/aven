---
title: 데이터베이스
description: 데이터베이스를 추가해 앱에 연결하고 대시보드에서 조회합니다.
---

PostgreSQL, MySQL, Redis, MongoDB를 클릭으로 추가합니다. 데이터를 담을 볼륨, 비밀번호, 접속 변수가 함께 만들어집니다.

```try /?project=prj_demo&env=env_prod
# 데이터베이스를 만들고 SQL 실행하기
- **추가**를 누르고 **데이터베이스**를 고릅니다. => open new=database
- **PostgreSQL**을 고릅니다. 새 데이터베이스가 배포됩니다. => call POST /projects/*/services
- 새 패널을 닫고, 캔버스에 원래 있던 **postgres** 카드를 엽니다. => open svc=svc_pg
- **데이터베이스** 탭에서 **orders** 표를 엽니다. => call GET /data/tables/orders
- 쿼리 칸에 `SELECT * FROM customers LIMIT 5` 를 넣고 Enter를 누릅니다. => call POST /data/query
```

## 앱에 연결하기

앱 서비스의 변수에 참조를 추가하고 배포합니다.

```
DATABASE_URL=${{postgres.DATABASE_URL}}
REDIS_URL=${{redis.REDIS_URL}}
```

postgres와 redis는 서비스 이름입니다. 두 서비스는 비공개 네트워크로 통신하므로 ==데이터베이스를 인터넷에 열 필요가 없습니다==.

## 내 컴퓨터에서 접속하기

CLI가 psql, mysql, redis-cli, mongosh 중 알맞은 도구를 열어 줍니다. 해당 도구가 내 컴퓨터에 있어야 합니다.

```sh
aven connect postgres
```

## 조심할 점

- 대시보드의 쿼리는 관리자 권한으로 바로 실행되고 활동 기록에 남습니다. UPDATE와 DELETE는 ==먼저 SELECT로 대상을 확인하세요==.
- 실제 데이터를 넣기 전에 [백업](backups.md)을 켜세요.
