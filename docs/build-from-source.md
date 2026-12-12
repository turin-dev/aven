# Build from source

[Documentation index](overview.md) · [한국어](build-from-source.ko.md)

Requirements: Go 1.26+, Node.js 20.9+ with npm, and Docker for running the server.

```sh
make all        # web UI, aven-server, agents and CLI binaries in ./bin
```

Run a local instance for evaluation:

```sh
mkdir -p ./data
AVEN_ADMIN_PASSWORD='replace-with-a-long-password' \
AVEN_HTTP_PORT=18080 AVEN_HTTPS_PORT=18443 AVEN_PROXY_BIND=127.0.0.1 \
./bin/aven-server -listen 127.0.0.1:7070 -data ./data
```

Sign in at `http://127.0.0.1:7070` as `admin@local`. The server starts its proxy container through Docker; change the ports and bind address before running it on a network. For production, use [`deploy/aven.env.example`](../deploy/aven.env.example) and [`deploy/aven-server.service`](../deploy/aven-server.service), or `docker build -t aven-server .` for the container image.
