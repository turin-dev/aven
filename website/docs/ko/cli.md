---
title: CLI로 배포하기
description: 내 컴퓨터의 폴더를 Git 없이 바로 서버에 배포합니다.
---

aven 명령으로 로그인하고, 폴더를 올리고, 변수를 바꾸는 과정을 실제 서버에서 녹화했습니다. 한 번 빌드한 앱이라 빌드가 빠르게 끝나며, 기다리는 시간도 줄였습니다.

```video cli
# 폴더 하나를 aven up으로 배포하기
0:04 로그인
0:07 폴더를 서비스에 연결
0:10 배포
0:18 상태 확인
0:21 변수를 바꾸고 다시 배포
0:27 로그에서 바뀐 값 확인
```

## 1. 설치하고 로그인하기

대시보드의 **CLI** 화면에 내 서버에 맞는 설치 명령이 있습니다. Linux와 macOS에서는 다음과 같습니다. 주소는 내 대시보드 주소로 바꾸세요.

```sh
curl -fsSL https://aven.example.com/install.sh | sh -s -- --server https://aven.example.com
aven login --email you@example.com https://aven.example.com
```

Windows에서는 PowerShell에서 실행합니다.

```powershell
& ([scriptblock]::Create((irm https://aven.example.com/install.ps1))) -Server https://aven.example.com
aven login --email you@example.com https://aven.example.com
```

`--email`을 빼면 `admin@local` 계정으로 로그인합니다.

## 2. 서비스 만들고 연결하기

대시보드에서 프로젝트를 열고 **추가 → 빈 서비스**로 서비스를 만듭니다. 그다음 코드가 있는 폴더에서 연결합니다.

```sh
aven link -p hello -s web
```

> ==이미지로 만든 서비스 대신 빈 서비스를 쓰세요==. 이미지 서비스에 `aven up`을 하면, 나중에 `aven variables --deploy`가 올린 코드 대신 원래 이미지를 다시 배포합니다.

## 3. 배포하기

```sh
aven up
```

폴더를 올리고 빌드 로그를 보여 줍니다. `status: live`가 나오면 끝입니다. `.git`, `node_modules`, `.gitignore`에 적힌 파일은 올리지 않습니다.

## 자주 쓰는 명령

| 명령 | 하는 일 |
| --- | --- |
| `aven status` | 서비스와 최근 배포 상태 |
| `aven logs` | 실행 로그 이어 보기 |
| `aven logs --build` | 마지막 빌드 로그 |
| `aven variables --set KEY=값` | 변수 바꾸기 |
| `aven redeploy` | 같은 이미지에 바뀐 변수를 적용해 다시 배포 |
| `aven ssh` | 실행 중인 컨테이너에서 셸 열기 |

## CI에서 쓰기

토큰을 만들어 CI의 비밀값에 `AVEN_TOKEN`으로 저장하세요. `AVEN_URL`에는 대시보드 주소를 넣습니다.

```sh
aven tokens create --name ci --project hello --role member --expires-days 90
```

모든 명령은 [CLI 안내(영문)](https://github.com/turin-dev/aven/blob/main/docs/cli.md)에 있습니다.
