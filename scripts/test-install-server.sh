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
	*)
		echo "$*" >>/run/systemctl-changes
		case "$1" in
			start|restart) test ! -f "/run/$unit.broken" && touch "/run/$unit.active" ;;
			stop) rm -f "/run/$unit.active" ;;
		esac ;;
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
cacert=''
while [ "$#" -gt 0 ]; do
	case "$1" in -o) output=$2; shift 2 ;; --cacert) cacert=$2; shift 2 ;; *) url=$1; shift ;; esac
done
# With /run/private-ca the main server is trusted only through that CA certificate.
if [ -f /run/private-ca ] && ! cmp -s "$cacert" /run/private-ca; then exit 60; fi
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

# A release that encrypts variables warns before it touches a database that is still in plain text, and only then.
mark='variables are encrypted: this aven-server is too old'
new=aven_v1.1.0_linux_$arch
cp -R "$name" "$new"
printf 'server %s\n' "$mark" >"$new/aven-server"
tar -czf "$new.tar.gz" "$new"
sha256sum "$new.tar.gz" >>checksums.txt
encrypting_install() { installer --role main --version v1.1.0 --no-start "$@"; }
main_install >/tmp/upgrade 2>&1
if grep -F master.key /tmp/upgrade; then exit 1; fi
encrypting_install >/tmp/upgrade 2>&1
grep -Fq 'with /var/lib/keel/master.key' /tmp/upgrade
encrypting_install --lang ko >/tmp/upgrade 2>&1
grep -Fq '키를 잃으면 복구할 수 없습니다' /tmp/upgrade
# Refusing on a terminal, which is the default answer, leaves the server alone.
printf 'old server\n' >/usr/local/bin/aven-server
: >/run/systemctl-changes
{ sleep 3; printf '1\n'; sleep 3; printf '\n'; sleep 1; } |
	script -qec "sh /src/install-server.sh --lang en --no-report --no-railpack --skip-checks --role main --version v1.1.0 --no-start" /dev/null >/tmp/upgrade 2>&1
grep -Fq 'aven-server was not changed' /tmp/upgrade || { cat /tmp/upgrade >&2; exit 1; }
grep -qx 'old server' /usr/local/bin/aven-server
test ! -s /run/systemctl-changes
for suffix in '' -wal; do
	cp "/var/lib/keel/aven.db$suffix" /tmp/plain
	printf '42 (%s)\n' "$mark" >>"/var/lib/keel/aven.db$suffix"
	encrypting_install >/tmp/upgrade 2>&1
	if grep -F master.key /tmp/upgrade; then exit 1; fi
	cp /tmp/plain "/var/lib/keel/aven.db$suffix"
done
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

# An agent from an earlier Aven installer moves to aven-agent.service with its credentials.
# Keel-only Docker resources stop the move first, and a failed start restores keel-agent.service.
rm -rf /run/docker-offline /etc/aven-agent /var/lib/aven-agent
printf 'agent v2\n' >"/tmp/release/aven-agent-v2-linux-$arch"
(cd /tmp/release && sha256sum "aven-agent-v2-linux-$arch" >"aven-agent-v2-linux-$arch.sha256")
printf 'agent v1\n' >/usr/local/bin/aven-agent
mkdir -p /etc/systemd/system/keel-agent.service.d
touch /etc/systemd/system/keel-agent.service.d/override.conf
printf 'KEEL_SERVER_URL=https://main.example\nKEEL_CA_FILE=/etc/keel-agent/ca.pem\nKEEL_PRIVATE_ADDRESS=10.0.0.2\nAVEN_TLS=internal\nKEEL_TLS=off\n' >/etc/keel-agent/agent.env
cp /etc/keel-agent/agent.env /tmp/keel-agent.env
printf -- '-----BEGIN CERTIFICATE-----\n' >/etc/keel-agent/ca.pem
touch /run/keel-agent.active
echo enabled >/run/keel-agent.enabled
agent_install() { sh /src/internal/api/install-agent.sh --server https://main.example; }

refuses 'cannot move keel-agent.service' installer --role region
touch '/run/keel.managed=true.running'
refuses 'Docker resources from Keel' agent_install
rm '/run/keel.managed=true.running'
touch /run/aven-agent.broken
printf -- '-----BEGIN CERTIFICATE-----\nnew\n' >/tmp/new-ca.pem
refuses 'did not start' sh /src/internal/api/install-agent.sh --server https://main.example --ca-file /tmp/new-ca.pem
rm /run/aven-agent.broken
test -f /run/keel-agent.active
cmp /tmp/keel-agent.env /etc/keel-agent/agent.env
printf -- '-----BEGIN CERTIFICATE-----\n' | cmp - /etc/keel-agent/ca.pem
grep -qx backup /var/lib/keel-agent/credentials.json
grep -qx 'agent v1' /usr/local/bin/aven-agent
test -f /etc/systemd/system/keel-agent.service.d/override.conf
test ! -e /etc/aven-agent
test ! -e /etc/systemd/system/aven-agent.service
touch /etc/systemd/system/aven-agent.service
refuses 'aven-agent.service already exists' agent_install
rm /etc/systemd/system/aven-agent.service

# The old agent's CA is the only one that trusts the main server.
cp /etc/keel-agent/ca.pem /run/private-ca
agent_install
test -f /run/aven-agent.active
test ! -f /run/keel-agent.active
test ! -e /etc/keel-agent
test ! -e /var/lib/keel-agent
test ! -e /etc/systemd/system/keel-agent.service
grep -qx backup /var/lib/aven-agent/credentials.json
grep -qx 'agent v2' /usr/local/bin/aven-agent
test -f /etc/systemd/system/aven-agent.service.d/override.conf
test -f /etc/aven-agent/ca.pem
for line in AVEN_SERVER_URL=https://main.example AVEN_CA_FILE=/etc/aven-agent/ca.pem AVEN_PRIVATE_ADDRESS=10.0.0.2 AVEN_TLS=internal; do
	grep -qx "$line" /etc/aven-agent/agent.env
done
if grep -e KEEL_ -e keel-agent /etc/aven-agent/agent.env; then exit 1; fi

# install-server.sh hands a keel-agent node to an install-agent.sh that can move it.
rm -rf /etc/aven-agent /var/lib/aven-agent /etc/systemd/system/aven-agent.service /run/aven-agent.active
mkdir -p /etc/keel-agent /var/lib/keel-agent
cp /tmp/keel-agent.env /etc/keel-agent/agent.env
printf 'backup\n' >/var/lib/keel-agent/credentials.json
cp /run/private-ca /etc/keel-agent/ca.pem
touch /etc/systemd/system/keel-agent.service /run/keel-agent.active
printf '# Moves keel-agent.service to aven-agent.service\n' >>/tmp/release/install-agent.sh
installer >/tmp/region
grep -Fq 'keel-agent moved to aven-agent' /tmp/region
echo 'Installer ownership and migration checks passed.'
TEST
