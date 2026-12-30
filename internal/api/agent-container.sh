#!/bin/sh
# Runs aven-agent in a container, for computers with Docker but without systemd (Docker Desktop on Windows).
# install-agent.ps1 starts it in the docker:cli image as the container "aven-agent". Served at GET /agent-container.sh.
#
# The agent binary comes from the Aven server and stays in the aven-agent volume next to the node's credentials.
# The agent updates that file itself and exits. The container's restart policy then starts the new binary.
set -eu

DATA=/var/lib/aven-agent
BIN=$DATA/bin/aven-agent

say() { printf 'aven-agent: %s\n' "$*" >&2; }

# railpack needs bash. The files stay in the container, so this runs once per container.
if ! command -v bash >/dev/null 2>&1 || ! command -v curl >/dev/null 2>&1; then apk add --no-cache bash curl >&2; fi

case "$(uname -m)" in
	x86_64|amd64) ARCH=amd64 ;;
	aarch64|arm64) ARCH=arm64 ;;
	*) say "unsupported architecture: $(uname -m)"; exit 1 ;;
esac

umask 077
mkdir -p "$DATA/bin"
if [ ! -x "$BIN" ]; then
	url=${AVEN_SERVER_URL%/}/downloads/aven-agent-v2-linux-$ARCH
	set -- --proto =https --tlsv1.2 -fsSL --retry 3
	[ -z "${AVEN_CA_FILE:-}" ] || set -- "$@" --cacert "$AVEN_CA_FILE"
	say "downloading $url"
	curl "$@" -o "$BIN.new" "$url"
	want=$(curl "$@" "$url.sha256" | cut -d' ' -f1)
	got=$(sha256sum "$BIN.new" | cut -d' ' -f1)
	if [ -z "$want" ] || [ "$want" != "$got" ]; then say "checksum mismatch for $url"; rm -f "$BIN.new"; exit 1; fi
	chmod 755 "$BIN.new"
	mv -f "$BIN.new" "$BIN"
fi

# The same rollback as ExecStartPre in install-agent.sh: on the fourth start without a connection, an updated
# binary is recorded as rejected and the previous one comes back.
if [ -f "$BIN.update-pending" ]; then
	{ read -r n; read -r digest || :; } < "$BIN.update-pending"
	case "$n" in ''|*[!0-9]*) n=0 ;; esac
	n=$((n + 1))
	if [ "$n" -gt 3 ] && [ -f "$BIN.prev" ]; then
		printf '%s\n' "$digest" > "$BIN.update-rejected"
		mv -f "$BIN.prev" "$BIN"
		rm -f "$BIN.update-pending"
		say "the updated binary did not come up; restored the previous one"
	else
		printf '%s\n%s\n' "$n" "$digest" > "$BIN.update-pending"
	fi
fi

# The agent updates itself only when something restarts it, which it recognizes by this variable.
export INVOCATION_ID=container
exec "$BIN"
