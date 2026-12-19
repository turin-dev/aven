#!/bin/sh
# aven-agent installer. Served by aven-server at GET /install-agent.sh.
#
#   curl -fsSL https://aven.example.com/install-agent.sh | sudo sh -s -- --server https://aven.example.com --token <TOKEN>
#
# Options:
#   --server URL        aven-server URL (https:// only)
#   --token TOKEN       one-time join token (or env AVEN_JOIN_TOKEN, or prompted)
#   --ca-file PATH      PEM CA certificate to trust for the server (private CA)
#   --env KEY=VALUE     extra AVEN_ agent setting. Repeatable.
#   --reenroll          forget the saved node credentials and join again with --token
#
# The join token is never put on the agent's command line or in the unit file: it goes into
# /etc/aven-agent/agent.env (root, 0600) and is removed from there once the agent has enrolled.
# Re-running the script upgrades the binary and rewrites the unit; saved credentials are kept. The agent generates its own
# private key at enrollment (credentials.json, root 0600) and gets an Aven CA certificate; a node enrolled by an older agent
# upgrades itself to a certificate on the agent's next start.
#
# Moves keel-agent.service to aven-agent.service: earlier Aven installers ran this binary as keel-agent.service with
# /etc/keel-agent and /var/lib/keel-agent. The new binary is downloaded and verified first. Then the old unit stops, its
# directories, drop-ins and credentials move to the Aven paths, KEEL_ settings become AVEN_ settings and aven-agent starts,
# so the node keeps its identity. Containers and the proxy keep running while the agent restarts. If aven-agent does not
# come up, the old unit, directories and binary are restored.
set -eu

BIN=/usr/local/bin/aven-agent
CONF_DIR=/etc/aven-agent
ENV_FILE=$CONF_DIR/agent.env
CA_DEST=$CONF_DIR/ca.pem
DATA_DIR=/var/lib/aven-agent
CRED=$DATA_DIR/credentials.json
UNIT=/etc/systemd/system/aven-agent.service
LEGACY_UNIT=keel-agent.service
LEGACY_UNIT_FILE=/etc/systemd/system/keel-agent.service
LEGACY_CONF_DIR=/etc/keel-agent
LEGACY_DATA_DIR=/var/lib/keel-agent

SERVER=""
TOKEN="${AVEN_JOIN_TOKEN:-}"
CA_FILE=""
REENROLL=0
EXTRA=""
NL='
'

say() { printf 'aven-agent: %s\n' "$*"; }
die() { printf 'aven-agent: error: %s\n' "$*" >&2; exit 1; }

add_env() {
	case "$1" in
		*"$NL"*) die "--env requires a single KEY=VALUE" ;;
		*=*) ;;
		*) die "--env needs KEY=VALUE" ;;
	esac
	key=${1%%=*}
	case "$key" in
		AVEN_SERVER_URL|AVEN_JOIN_TOKEN|AVEN_CA_FILE) die "--env cannot set $key" ;;
		AVEN_*) ;;
		*) die "--env key must start with AVEN_: $key" ;;
	esac
	case "$key" in *[!A-Z0-9_]*) die "invalid --env key: $key" ;; esac
	EXTRA="$EXTRA$1$NL"
}

while [ $# -gt 0 ]; do
	case "$1" in
		--server) [ $# -ge 2 ] || die "--server needs a value"; SERVER=$2; shift 2 ;;
		--server=*) SERVER=${1#*=}; shift ;;
		--token) [ $# -ge 2 ] || die "--token needs a value"; TOKEN=$2; shift 2 ;;
		--token=*) TOKEN=${1#*=}; shift ;;
		--ca-file) [ $# -ge 2 ] || die "--ca-file needs a value"; CA_FILE=$2; shift 2 ;;
		--ca-file=*) CA_FILE=${1#*=}; shift ;;
		--env) [ $# -ge 2 ] || die "--env needs KEY=VALUE"; add_env "$2"; shift 2 ;;
		--env=*) add_env "${1#*=}"; shift ;;
		--reenroll) REENROLL=1; shift ;;
		-h|--help) echo "usage: install-agent.sh --server https://... [--token TOKEN] [--ca-file PEM] [--env AVEN_X=V]... [--reenroll]"; exit 0 ;;
		*) die "unknown option: $1" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (pipe into 'sudo sh -s -- ...')"
[ "$(uname -s)" = Linux ] || die "only Linux is supported"
case "$(uname -m)" in
	x86_64|amd64) ARCH=amd64 ;;
	aarch64|arm64) ARCH=arm64 ;;
	*) die "unsupported architecture: $(uname -m) (amd64 and arm64 only)" ;;
esac

case "$SERVER" in
	https://?*) ;;
	"") die "--server is required" ;;
	*) die "--server must be an https:// URL" ;;
esac
SERVER=${SERVER%/}
case "$SERVER" in *[!]A-Za-z0-9.:/_[-]*) die "--server contains unexpected characters" ;; esac
case "$TOKEN" in *[!A-Za-z0-9]*) die "the join token has unexpected characters" ;; esac

command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] || die "systemd is required"
# Both units use the same binary. Check before writing files or reenrolling.
LEGACY_ACTIVE=0
LEGACY_ENABLED=0
systemctl is-active --quiet "$LEGACY_UNIT" 2>/dev/null && LEGACY_ACTIVE=1
case "$(systemctl is-enabled "$LEGACY_UNIT" 2>/dev/null || true)" in enabled|enabled-runtime) LEGACY_ENABLED=1 ;; esac
MIGRATE=0
# A stopped old unit still moves while its unit file and credentials are there and this node has no Aven credentials.
if [ "$LEGACY_ACTIVE$LEGACY_ENABLED" != 00 ] || { [ -f "$LEGACY_UNIT_FILE" ] && [ ! -e "$CRED" ] && [ -s "$LEGACY_DATA_DIR/credentials.json" ]; }; then
	for f in "$LEGACY_CONF_DIR/agent.env" "$LEGACY_DATA_DIR/credentials.json"; do
		[ -s "$f" ] || die "cannot move $LEGACY_UNIT to aven-agent.service: $f is missing. Run 'systemctl disable --now $LEGACY_UNIT', then install again with a join token."
	done
	for d in "$CONF_DIR" "$DATA_DIR" "$UNIT.d"; do
		[ -z "$(ls -A "$d" 2>/dev/null)" ] || die "cannot move $LEGACY_UNIT to aven-agent.service: $d already has files. Keep one node identity (credentials.json). To keep the one in $LEGACY_DATA_DIR, back up and remove $CONF_DIR, $DATA_DIR and $UNIT.d so $LEGACY_CONF_DIR and $LEGACY_DATA_DIR can move there. To keep the one in $DATA_DIR, run 'systemctl disable --now $LEGACY_UNIT'. Then retry."
	done
	[ ! -e "$UNIT" ] || die "cannot move $LEGACY_UNIT to aven-agent.service: $UNIT already exists, from an earlier aven-agent install. Keep one agent: remove $UNIT (after 'systemctl disable --now aven-agent') to move $LEGACY_UNIT, or run 'systemctl disable --now $LEGACY_UNIT' to keep aven-agent. Then retry."
	[ "$REENROLL" -eq 0 ] || die "--reenroll cannot be used while $LEGACY_UNIT is moved to aven-agent.service. Run without it first."
	MIGRATE=1
fi
command -v curl >/dev/null 2>&1 || die "curl is required"
command -v docker >/dev/null 2>&1 || die "Docker is required (for example: curl -fsSL https://get.docker.com | sh)"
docker info >/dev/null 2>&1 || die "Docker is installed but not running"
if [ "$MIGRATE" -eq 1 ]; then
	# aven-agent manages only Aven-named resources. Containers, the proxy or the bridge left from Keel would lose their agent.
	keel_only=$(docker ps -a --filter label=keel.managed=true --format '{{.Names}} {{.Label "aven.managed"}}') || die "could not list Docker containers"
	keel_only=$(printf '%s\n' "$keel_only" | awk 'NF && ($1 == "keel-proxy" || $2 != "true") { printf "%s ", $1 }')
	if docker network inspect keel >/dev/null 2>&1 && ! docker network inspect aven >/dev/null 2>&1; then
		keel_only="${keel_only}network keel "
	fi
	[ -z "$keel_only" ] || die "Docker resources from Keel are still on this node: ${keel_only% }. Move them to Aven resources first (docs/self-hosting.md#upgrading-from-keel). Nothing was changed."
fi

umask 077
TMP=$(mktemp -d)
MIGRATING=0
MOVED_DROPIN=0

restore_old_agent() {
	set +e
	say "restoring $LEGACY_UNIT"
	systemctl stop aven-agent 2>/dev/null
	systemctl disable aven-agent >/dev/null 2>&1
	rm -f "$UNIT"
	[ -e "$LEGACY_CONF_DIR" ] || mv "$CONF_DIR" "$LEGACY_CONF_DIR"
	[ -e "$LEGACY_DATA_DIR" ] || mv "$DATA_DIR" "$LEGACY_DATA_DIR"
	[ "$MOVED_DROPIN" -eq 0 ] || mv "$UNIT.d" "$LEGACY_UNIT_FILE.d"
	cp "$TMP/keel-agent.env" "$LEGACY_CONF_DIR/agent.env"
	if [ -f "$TMP/keel-agent.ca.pem" ]; then cp -p "$TMP/keel-agent.ca.pem" "$LEGACY_CONF_DIR/ca.pem"; else rm -f "$LEGACY_CONF_DIR/ca.pem"; fi
	[ ! -f "$TMP/keel-agent.bin" ] || { cp -p "$TMP/keel-agent.bin" "$BIN.new" && mv -f "$BIN.new" "$BIN"; }
	systemctl daemon-reload
	[ "$LEGACY_ENABLED" -eq 0 ] || systemctl enable "$LEGACY_UNIT" >/dev/null 2>&1
	[ "$LEGACY_ACTIVE" -eq 0 ] || systemctl start "$LEGACY_UNIT"
}
on_exit() {
	[ "$MIGRATING" -eq 0 ] || restore_old_agent
	rm -rf "$TMP"
}
trap on_exit EXIT
trap 'exit 1' INT TERM

if [ -n "$CA_FILE" ]; then
	[ -r "$CA_FILE" ] || die "cannot read --ca-file $CA_FILE"
	grep -q 'BEGIN CERTIFICATE' "$CA_FILE" || die "--ca-file is not a PEM certificate"
	cp "$CA_FILE" "$TMP/ca.pem"
	DOWNLOAD_CA=$TMP/ca.pem
elif [ "$MIGRATE" -eq 1 ] && grep -q -e '^AVEN_CA_FILE=' -e '^KEEL_CA_FILE=' "$LEGACY_CONF_DIR/agent.env" && [ -f "$LEGACY_CONF_DIR/ca.pem" ]; then
	DOWNLOAD_CA=$LEGACY_CONF_DIR/ca.pem
elif [ -f "$ENV_FILE" ] && grep -q '^AVEN_CA_FILE=' "$ENV_FILE" && [ -f "$CA_DEST" ]; then
	DOWNLOAD_CA=$CA_DEST
else
	DOWNLOAD_CA=""
fi
set -- --proto =https --tlsv1.2 -fsSL --retry 3
[ -n "$DOWNLOAD_CA" ] && set -- "$@" --cacert "$DOWNLOAD_CA"

if [ "$REENROLL" -eq 1 ]; then
	systemctl stop aven-agent 2>/dev/null || true
	rm -f "$CRED"
fi
if [ -f "$CRED" ] || [ "$MIGRATE" -eq 1 ]; then
	[ -n "$TOKEN" ] && say "already enrolled; the token is not used (pass --reenroll to join again)"
	TOKEN=""
elif [ -z "$TOKEN" ]; then
	# Only in the foreground of the terminal: piped into `sudo sh`, sudo-rs (Ubuntu 25.10+) keeps the
	# script in the background, where stty and read on /dev/tty stop it (SIGTTOU/SIGTTIN).
	fg_tty() { # stat after "comm) ": state ppid pgrp session tty_nr tpgid
		_st=$(cat /proc/$$/stat 2>/dev/null) || return 1
		set -- ${_st##*) }
		[ "${6:--1}" = "${3:-}" ]
	}
	if fg_tty && [ -r /dev/tty ] && [ -w /dev/tty ]; then
		printf 'Join token: ' >/dev/tty
		stty -echo </dev/tty 2>/dev/null || true
		read -r TOKEN </dev/tty || true
		stty echo </dev/tty 2>/dev/null || true
		printf '\n' >/dev/tty
		case "$TOKEN" in *[!A-Za-z0-9]*) die "the join token has unexpected characters" ;; esac
	fi
	[ -n "$TOKEN" ] || die "--token is required for the first install"
fi

URL="$SERVER/downloads/aven-agent-v2-linux-$ARCH"
say "downloading $URL"
curl "$@" -o "$TMP/aven-agent" "$URL" || die "download failed"
curl "$@" -o "$TMP/aven-agent.sha256" "$URL.sha256" || die "checksum download failed"
want=$(cut -d' ' -f1 "$TMP/aven-agent.sha256")
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$TMP/aven-agent" | cut -d' ' -f1)
elif command -v openssl >/dev/null 2>&1; then
	got=$(openssl dgst -sha256 -r "$TMP/aven-agent" | cut -d' ' -f1)
else
	die "sha256sum or openssl is required"
fi
[ -n "$want" ] && [ "$want" = "$got" ] || die "checksum mismatch for $URL"
chmod 755 "$TMP/aven-agent"

if [ "$MIGRATE" -eq 1 ]; then
	say "moving $LEGACY_UNIT to aven-agent.service; containers keep running"
	cp "$LEGACY_CONF_DIR/agent.env" "$TMP/keel-agent.env"
	[ ! -f "$LEGACY_CONF_DIR/ca.pem" ] || cp -p "$LEGACY_CONF_DIR/ca.pem" "$TMP/keel-agent.ca.pem"
	[ ! -f "$BIN" ] || cp -p "$BIN" "$TMP/keel-agent.bin"
	MIGRATING=1
	systemctl stop "$LEGACY_UNIT"
	for d in "$CONF_DIR" "$DATA_DIR" "$UNIT.d"; do
		[ ! -d "$d" ] || rmdir "$d"
	done
	mv "$LEGACY_CONF_DIR" "$CONF_DIR"
	mv "$LEGACY_DATA_DIR" "$DATA_DIR"
	if [ -d "$LEGACY_UNIT_FILE.d" ]; then
		mv "$LEGACY_UNIT_FILE.d" "$UNIT.d"
		MOVED_DROPIN=1
	fi
	# KEEL_X becomes AVEN_X unless AVEN_X is already set, as the old agent preferred AVEN_X. Paths follow the move.
	awk '
		NR == FNR { if ($0 ~ /^AVEN_[A-Z0-9_]*=/) { sub(/=.*/, ""); aven[$0] = 1 } next }
		/^KEEL_[A-Z0-9_]*=/ { key = "AVEN_" substr($0, 6); sub(/=.*/, "", key); if (key in aven) next; $0 = "AVEN_" substr($0, 6) }
		{ gsub("/etc/keel-agent", "/etc/aven-agent"); gsub("/var/lib/keel-agent", "/var/lib/aven-agent"); print }
	' "$ENV_FILE" "$ENV_FILE" > "$TMP/agent.env.moved"
	chmod 600 "$TMP/agent.env.moved"
	mv -f "$TMP/agent.env.moved" "$ENV_FILE"
fi

mkdir -p "$CONF_DIR" "$DATA_DIR"
chmod 700 "$CONF_DIR" "$DATA_DIR"
if [ -n "$CA_FILE" ]; then
	cp "$TMP/ca.pem" "$CA_DEST.tmp" && mv -f "$CA_DEST.tmp" "$CA_DEST"
	chmod 644 "$CA_DEST"
elif [ -f "$ENV_FILE" ] && grep -q '^AVEN_CA_FILE=' "$ENV_FILE" && [ -f "$CA_DEST" ]; then
	CA_FILE=$CA_DEST # keep the CA from an earlier run
fi

cp "$TMP/aven-agent" "$BIN.new"
chmod 755 "$BIN.new"
mv -f "$BIN.new" "$BIN"
say "installed $BIN"

# Env file: managed keys are rewritten, other lines (e.g. settings added by hand) are kept.
: > "$TMP/agent.env"
if [ -f "$ENV_FILE" ]; then
	grep -v -e '^AVEN_SERVER_URL=' -e '^AVEN_JOIN_TOKEN=' -e '^AVEN_CA_FILE=' "$ENV_FILE" >> "$TMP/agent.env" || true
fi
printf '%s' "$EXTRA" | while IFS= read -r kv; do
	[ -n "$kv" ] || continue
	key=${kv%%=*}
	grep -v "^${key}=" "$TMP/agent.env" > "$TMP/agent.env.2" || true
	mv -f "$TMP/agent.env.2" "$TMP/agent.env"
	printf '%s=%s\n' "$key" "${kv#*=}" >> "$TMP/agent.env"
done
{
	printf 'AVEN_SERVER_URL=%s\n' "$SERVER"
	[ -n "$CA_FILE" ] && printf 'AVEN_CA_FILE=%s\n' "$CA_DEST"
	[ -n "$TOKEN" ] && printf 'AVEN_JOIN_TOKEN=%s\n' "$TOKEN"
} >> "$TMP/agent.env"
chmod 600 "$TMP/agent.env"
chown root:root "$TMP/agent.env" 2>/dev/null || true
mv -f "$TMP/agent.env" "$ENV_FILE"

cat > "$UNIT.tmp" <<'EOF'
[Unit]
Description=aven agent
Documentation=https://github.com/turin-dev/aven
After=network-online.target docker.service
Wants=network-online.target docker.service

[Service]
Type=simple
EnvironmentFile=/etc/aven-agent/agent.env
# Auto-update rollback: aven-agent leaves aven-agent.prev and aven-agent.update-pending when it replaces itself and
# removes both once the new binary connects. On the fourth start, record the failed digest before restoring the old binary.
ExecStartPre=-/bin/sh -c 'umask 077; f=/usr/local/bin/aven-agent; m=$$f.update-pending; [ -f "$$m" ] || exit 0; { read -r n; read -r digest || :; } < "$$m"; case "$$n" in ""|*[!0-9]*) n=0;; esac; n=$$((n + 1)); if [ "$$n" -gt 3 ] && [ -f "$$f.prev" ]; then printf "%%s\n" "$$digest" > "$$f.update-rejected" && mv -f "$$f.prev" "$$f" && rm -f "$$m" && echo "aven-agent: the updated binary did not come up; restored the previous one" >&2; else printf "%%s\n%%s\n" "$$n" "$$digest" > "$$m"; fi'
ExecStart=/usr/local/bin/aven-agent
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
chmod 644 "$UNIT.tmp"
mv -f "$UNIT.tmp" "$UNIT"
systemctl daemon-reload
systemctl enable aven-agent >/dev/null 2>&1 || die "systemctl enable aven-agent failed"
systemctl restart aven-agent || die "aven-agent did not start (journalctl -u aven-agent)"

if [ -n "$TOKEN" ]; then
	say "waiting for the agent to join"
	i=0
	while [ ! -s "$CRED" ] && [ $i -lt 60 ]; do sleep 1; i=$((i + 1)); done
	# The token is single-use; drop it from the env file once it has been exchanged.
	grep -v '^AVEN_JOIN_TOKEN=' "$ENV_FILE" > "$ENV_FILE.tmp" || true
	chmod 600 "$ENV_FILE.tmp"
	mv -f "$ENV_FILE.tmp" "$ENV_FILE"
	[ -s "$CRED" ] || die "the agent did not join within 60s (journalctl -u aven-agent); the token may be invalid or expired"
	say "joined"
fi
# A crash right after start (e.g. Docker or aven-proxy problems) shows up as automatic restarts.
sleep 8
restarts=$(systemctl show -p NRestarts --value aven-agent 2>/dev/null || echo 0)
if ! systemctl is-active --quiet aven-agent || [ "${restarts:-0}" != 0 ]; then
	journalctl -u aven-agent -n 5 --no-pager 2>/dev/null || true
	die "aven-agent is not running steadily (journalctl -u aven-agent)"
fi
if [ "$MIGRATE" -eq 1 ]; then
	MIGRATING=0
	systemctl disable "$LEGACY_UNIT" >/dev/null 2>&1 || true
	rm -f "$LEGACY_UNIT_FILE"
	systemctl daemon-reload
	say "moved $LEGACY_UNIT to aven-agent.service"
fi
say "aven-agent is running"
