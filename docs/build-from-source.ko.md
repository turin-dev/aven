# 소스에서 빌드

[문서 목록](overview.ko.md) · [English](build-from-source.md)

Go 1.26 이상, Node.js 20.9 이상과 npm, 서버 실행용 Docker가 필요합니다.

```sh
make all        # ./bin에 웹 UI, aven-server, agent, CLI 바이너리
```

로컬에서 시험해 보려면 다음을 실행합니다.

```sh
mkdir -p ./data
AVEN_ADMIN_PASSWORD='replace-with-a-long-password' \
AVEN_HTTP_PORT=18080 AVEN_HTTPS_PORT=18443 AVEN_PROXY_BIND=127.0.0.1 \
./bin/aven-server -listen 127.0.0.1:7070 -data ./data
```

`http://127.0.0.1:7070`에서 `admin@local`로 로그인합니다. 서버는 Docker로 프록시 컨테이너를 띄우므로, 네트워크에서 돌리기 전에 포트와 bind 주소를 바꾸세요. 운영에는 [`deploy/aven.env.example`](../deploy/aven.env.example)과 [`deploy/aven-server.service`](../deploy/aven-server.service)를 쓰거나, 컨테이너 이미지는 `docker build -t aven-server .`로 만듭니다.
