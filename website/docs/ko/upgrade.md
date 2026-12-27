---
title: 업그레이드하기
description: 실행 중인 앱을 유지하면서 Aven을 새 버전으로 올립니다.
---

v0.5.0 서버를 v0.5.1로 올린 실제 녹화입니다. 업그레이드하는 동안 대시보드는 잠시 끊기지만 ==앱 컨테이너는 계속 돕니다==.

```video upgrade
# v0.5.0에서 v0.5.1로 올리기
0:01 암호화 키 복사
0:09 설치 스크립트 다시 실행
0:14 요약 확인 후 업그레이드
0:24 앱과 백업 확인
```

## 1. 준비하기

[변경 기록](https://github.com/turin-dev/aven/blob/main/CHANGELOG.md)에서 업그레이드 안내를 읽고 암호화 키를 복사해 둡니다. 설치 스크립트는 데이터베이스를 복사하지만 `master.key`는 복사하지 않습니다.

```sh
sudo -i
```

```sh
cp -p /var/lib/aven/master.key ~/master.key
```

복사한 키는 서버 밖에도 보관하세요.

## 2. 설치 스크립트 다시 실행하기

```sh
curl -fsSL https://install.aven.turin.my | sh
```

설정 파일은 그대로 유지됩니다. 데이터베이스는 `/var/lib/aven/backups`에, 이전 서버 파일은 `/usr/local/bin/aven-server.prev`에 남습니다.

추가한 노드의 에이전트는 메인 서버가 다시 시작되면 자동으로 업데이트됩니다.

> 0.5.0보다 오래된 버전에서 올린다면 먼저 [Keel 이전 절차](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.ko.md#upgrading-from-keel)를 확인하세요.

## 3. 확인하기

```sh
systemctl is-active aven-server
docker ps
```

## 되돌리기

==서버 파일과 데이터베이스를 함께 되돌려야 합니다==. 새 버전이 데이터베이스를 바꿨다면 이전 서버 파일만으로는 시작되지 않을 수 있습니다. 순서는 [백업과 업그레이드](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.ko.md#8-backups-and-upgrades)를 따르세요.

Aven을 캔버스의 서비스로 관리한다면 스크립트 대신 [aven-server 서비스를 배포](https://github.com/turin-dev/aven/blob/main/docs/aven-on-aven.ko.md)합니다.
