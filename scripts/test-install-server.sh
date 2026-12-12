#!/bin/sh
# Exercise the real installer entry points in a disposable Linux filesystem.
set -eu
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
exec docker run --rm -i --network none --entrypoint /bin/sh --tmpfs /usr/local:exec \
	--mount "type=bind,src=$repo,dst=/src,readonly" "${1:-debian:bookworm-slim}" -eu <<'TEST'
mkdir -p /tmp/mock /run/systemd/system /etc/systemd/system /var/lib /usr/local/bin /tmp/release
export PATH=/tmp/mock:/usr/bin:/bin TERM=dumb LC_ALL=C
cat >/tmp/mock/systemctl <<'EOF'
#!/bin/sh
for arg do unit=${arg%.service}; done
case "$1" in
	is-active) test -f "/run/$unit.active" ;;
	is-enabled) cat "/run/$unit.enabled" 2>/dev/null ;;
	*) echo "$*" >>/run/systemctl-changes ;;
esac
EOF
cat >/tmp/mock/docker <<'EOF'
#!/bin/sh
case "$1" in
	info) test ! -f /run/docker-offline ;;
	version) echo 29.0.0 ;;
	ps)
		all=0 volume=''
		for arg do
			case "$arg" in -a) all=1 ;; label=*) label=${arg#label=} ;; volume=*) volume=${arg#volume=} ;; esac
		done
		if [ -f "/run/$label.running" ]; then echo server
		elif [ "$all" = 1 ] && [ -f "/run/$label.stopped" ] && { [ -z "$volume" ] || grep -Fxq "$volume" "/run/$label.stopped"; }; then echo stopped-server; fi ;;
	*) echo "$*" >>/run/docker-changes ;;
esac
EOF
cat >/tmp/mock/curl <<'EOF'
#!/bin/sh
while [ "$#" -gt 0 ]; do
	case "$1" in -o) output=$2; shift 2 ;; *) url=$1; shift ;; esac
done
cp "/tmp/release/${url##*/}" "$output"
EOF
chmod +x /tmp/mock/*
case "$(uname -m)" in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; *) exit 1 ;; esac
name=aven_v1.0.0_linux_$arch
cd /tmp/release
mkdir -p "$name/lib"
cp /src/deploy/aven.env.example /src/deploy/aven-server.service "$name/"
printf 'server\n' >"$name/aven-server"
printf 'cli\n' >"$name/aven"
cp "$name/aven" "$name/lib/aven-linux-$arch"
ln -s "aven-linux-$arch" "$name/lib/keel-linux-$arch"
touch "$name/lib/keel-agent-linux-$arch"
tar -czf "$name.tar.gz" "$name"
sha256sum "$name.tar.gz" >checksums.txt
installer() { sh /src/install-server.sh --yes --no-report --no-railpack --skip-checks "$@"; }
main_install() { installer --role main --version v1.0.0 --no-start; }
refuses() {
	message=$1; shift
	if "$@" >/tmp/refusal 2>&1; then echo "Expected refusal containing '$message'" >&2; exit 1; fi
	grep -Fq "$message" /tmp/refusal || { cat /tmp/refusal >&2; exit 1; }
}

# Even a release bundle containing old aliases and binaries only installs Aven downloads.
export KEEL_ADMIN_PASSWORD=oldpassword
main_install
conf=/etc/aven/aven.env
data=/var/lib/aven
lib=/usr/local/lib/aven
test -f "$lib/aven-linux-$arch"
test "$(ls -A "$lib" | wc -l)" -eq 1
grep -Eq '^AVEN_ADMIN_PASSWORD=[a-f0-9]{32}$' "$conf"
mkdir -p "$data" /var/lib/keel /etc/keel
printf 'backup\n' >/etc/keel/keel.env
printf 'legacy\n' >/var/lib/keel/keel.db
refuses 'migrate' main_install
test ! -e "$data/aven.db"
printf 'AVEN_DATA=/tmp/custom-data\n' >>"$conf"
main_install

# Canonical settings win with old keys and backup directories present. A custom data
# path with an Aven database remains eligible for upgrade, even under the previous name.
printf 'AVEN_DATA=/var/lib/keel\nKEEL_DATA=/ignore\nKEEL_AGENT_BIN_DIR=/ignore\n' >>"$conf"
printf 'canonical\n' >/var/lib/keel/aven.db
printf 'wal\n' >/var/lib/keel/aven.db-wal
printf 'shm\n' >/var/lib/keel/aven.db-shm
main_install
set -- /var/lib/keel/backups/*.db
test "$#" -eq 1
for suffix in '' -shm -wal; do cmp "/var/lib/keel/aven.db$suffix" "$1$suffix"; done
installer --uninstall --purge
test -f /var/lib/keel/aven.db
test -f /var/lib/keel/keel.db
test -f /etc/keel/keel.env

# With no canonical DB, refuse a new install against old data yet allow safe removal.
mkdir -p /etc/aven
touch "$conf" "$data/keel.db"
refuses "$data/keel.db" main_install
installer --uninstall --purge
test -f "$data/keel.db"
mkdir -p /etc/aven
touch "$conf"
touch "$data/aven.db"
printf '%s\n' "$data" >/run/keel.self.stopped
installer --uninstall --purge
test -f "$data/aven.db"
test -f "$data/keel.db"
rm "$data/keel.db"
mkdir -p /etc/aven
touch "$conf"

# A double-labelled 0.4 server gets the dashboard guidance. Stopped Keel-only
# containers block purge if they still mount its target, but backups elsewhere do not.
touch /run/aven.self.running /run/keel.self.running
refuses dashboard main_install
rm /run/aven.self.running
refuses migrate main_install
rm /run/keel.self.running
printf '%s\n' "$data" >/run/keel.self.stopped
installer --uninstall
test -f "$conf"
refuses migrate installer --uninstall --purge
test -f "$data/aven.db"
printf '%s\n' /var/lib/keel >/run/keel.self.stopped
# A binary shared with an old agent is insufficient proof that Aven owns it.
touch /usr/local/bin/aven-agent
installer --uninstall --purge
test ! -e "$data"
test -f /usr/local/bin/aven-agent

# Both installer entry points must refuse a competing unit before changing the
# shared agent binary or credentials, for a running unit and one enabled on boot.
mkdir -p /etc/aven-agent /var/lib/aven-agent /etc/keel-agent /var/lib/keel-agent
printf 'AVEN_SERVER_URL=https://main.example\nKEEL_SERVER_URL=https://ignore.example\n' >/etc/aven-agent/agent.env
printf 'saved\n' >/var/lib/aven-agent/credentials.json
printf 'backup\n' >/var/lib/keel-agent/credentials.json
touch /etc/keel-agent/agent.env /etc/systemd/system/keel-agent.service
for state in active enabled; do
	echo enabled >"/run/keel-agent.$state"
	refuses keel-agent installer --role region
	refuses keel-agent sh /src/internal/api/install-agent.sh --server https://main.example --reenroll --token token
	test ! -s /usr/local/bin/aven-agent
	grep -qx saved /var/lib/aven-agent/credentials.json
	rm "/run/keel-agent.$state"
done
cat >/tmp/release/install-agent.sh <<'EOF'
#!/bin/sh
# agent installer fixture
set -eu
test "$1" = --server
test "$2" = https://main.example
test -z "${AVEN_JOIN_TOKEN:-}"
EOF
installer >/tmp/region
grep -Fq aven-agent.service /tmp/region
grep -Fq /etc/aven-agent/agent.env /tmp/region
touch /run/docker-offline /etc/systemd/system/aven-agent.service /etc/aven-agent/ca.pem /var/lib/aven-agent/unrelated
installer --uninstall --purge
test ! -e /etc/systemd/system/aven-agent.service
test ! -e /usr/local/bin/aven-agent
test ! -e /etc/aven-agent
test ! -e /var/lib/aven-agent/credentials.json
test -f /var/lib/aven-agent/unrelated
test -f /etc/systemd/system/keel-agent.service
grep -qx backup /var/lib/keel-agent/credentials.json
if grep -i keel /run/systemctl-changes /run/docker-changes; then exit 1; fi
echo 'Installer ownership and migration checks passed.'
TEST
