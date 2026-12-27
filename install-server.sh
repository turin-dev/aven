#!/bin/sh
# Aven server installer and upgrader.
#
#   curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh | sh
#   ... | sudo sh -s -- --yes --public-url https://aven.example.com     (unattended)
#   ... | sudo sh -s -- --yes --server https://aven.example.com --token <TOKEN>   (region server)
#
# Pipe it into plain `sh`: run as a normal user, it runs itself again with sudo, with the terminal as input.
# Piped into `sudo sh`, sudo-rs (the default sudo since Ubuntu 25.10) keeps the script in the background
# of the terminal, where it cannot ask questions; there it stops and says so unless --yes is given.
#
# On a terminal the first question is the role of this machine: the main server (dashboard and API) or a
# region server that joins an existing main server as an extra node. A region server gets aven-agent,
# installed by the main server's /install-agent.sh; everything below about aven-server is the main role.
#
# First run: installs aven-server, the CLI, agent/CLI downloads and Railpack, writes /etc/aven/aven.env
# with a generated admin password, installs the systemd unit and starts it.
# Later runs: upgrade in place. The env file is kept, the database is copied to $DATA/backups first,
# and the previous binary is kept as /usr/local/bin/aven-server.prev. Running containers keep running.
#
# Options:
#   --public-url URL       dashboard URL, https:// (first install; prompted on a terminal). Without one
#                          the dashboard is http://localhost:7070, reachable from this server only
#   --base-domain DOMAIN   wildcard domain for service hostnames (default: parent of the public URL host)
#   --acme-email EMAIL     contact email for Let's Encrypt (optional)
#   --admin-password PW    password for admin@local (or env AVEN_ADMIN_PASSWORD; generated if unset)
#   --version TAG          release to install, e.g. v0.1.0 (default: latest)
#   --from-dir DIR         install from a local checkout built with 'make all' instead of a release
#   --railpack-version V   Railpack release to install if railpack is missing (default: v0.42.0)
#   --no-railpack          do not install Railpack
#   --install-docker       install Docker with get.docker.com if it is missing
#   --no-start             install only; do not enable or start aven-server
#   --role main|region     main: run aven-server here (the default without a terminal). region: join an
#                          existing main server as a node. --server or --token imply region
#   --server URL           region: https:// URL of the main server
#   --token TOKEN          region: join token from Admin > Server nodes > Add node on the main server
#                          (or env AVEN_JOIN_TOKEN). Not needed once the node has joined
#   --private-address IP   region: this node's Tailscale/WireGuard address for the private mesh (optional)
#   --skip-checks          continue when a preflight check fails (port 80/443 in use, too little memory
#                          or disk, an old Docker). The checks still print what they found
#   --report               on failure, send the error report to report.aven.turin.my without asking
#   --no-report            on failure, never send the error report (the default without a terminal)
#   --uninstall            remove aven-server (or aven-agent on a region server). Data is kept
#   --purge                with --uninstall: also delete Aven settings, verified data in /var/lib/aven,
#                          and proxy certificate volumes. Custom data paths are preserved
#   --lang en|ko           language of the messages (or env AVEN_INSTALL_LANG). Default: Korean for a ko_*
#                          locale, else English; on a terminal the installer asks first
#   -y, --yes              never prompt
#
# If a step fails, a report with standard versions, the role, the failed step, the check results, the
# error and the last lines of the logs is saved to /var/log/aven-install-*.log. Passwords, tokens, keys,
# e-mail and IP addresses and host names are removed first. The installer asks before sending the
# report to report.aven.turin.my (AVEN_REPORT_URL).
#
# On a terminal the script asks for every first-install setting it was not given, shows a summary and
# asks before changing anything. Upgrades ask once for confirmation. With -y or without a terminal it
# never asks. NO_COLOR turns colors off; TERM=dumb gives plain output.
#
# Environment: GITHUB_TOKEN, when set, is sent with GitHub requests (API rate limits). AVEN_REPO overrides the
# owner/repo to download releases from (forks).
set -eu

REPO=${AVEN_REPO:-turin-dev/aven}
CONF_DIR=/etc/aven
ENV_FILE=$CONF_DIR/aven.env
BIN_DIR=/usr/local/bin
LIB_DIR=/usr/local/lib/aven
UNIT=/etc/systemd/system/aven-server.service
AGENT_CONF_DIR=/etc/aven-agent
AGENT_DATA_DIR=/var/lib/aven-agent
AGENT_ENV=$AGENT_CONF_DIR/agent.env
AGENT_CRED=$AGENT_DATA_DIR/credentials.json
AGENT_UNIT=/etc/systemd/system/aven-agent.service

# ---- terminal UI ----

ESC=$(printf '\033')
TAB=$(printf '\t')
NL='
'
CR=$(printf '\r')
FANCY=0 # glyphs, colors and spinners on stdout
[ -t 1 ] && [ "${TERM:-dumb}" != dumb ] && FANCY=1
ACC="" BOLD="" DIM="" RED="" GRN="" YEL="" RST=""
if [ "${TERM:-dumb}" != dumb ] && [ -z "${NO_COLOR:-}" ]; then
	case "${COLORTERM:-}" in
		truecolor|24bit) ACC="$ESC[38;2;96;132;38m" ;;
		*) ACC="$ESC[38;5;64m" ;;
	esac
	BOLD="$ESC[1m" DIM="$ESC[2m" RED="$ESC[31m" GRN="$ESC[32m" YEL="$ESC[33m" RST="$ESC[0m"
fi
case "${LC_ALL:-${LC_CTYPE:-${LANG:-}}}" in
	*[Uu][Tt][Ff]-8*|*[Uu][Tt][Ff]8*)
		G_DOT='●' G_ELB='⎿' G_PTR='❯' G_STAR='✻' G_WARN='⚠' G_ERR='✗' G_MASK='•' G_ELL='…' G_OK='✓' G_INFO='·'
		LOGO='▄▀█ █░█ █▀▀ █▄░█
█▀█ ▀▄▀ ██▄ █░▀█'
		B_TL='╭' B_TR='╮' B_BL='╰' B_BR='╯' B_H='─' B_V='│'
		SPIN='· ✢ ✳ ✶ ✻ ✽ ✻ ✶ ✳ ✢' KEYS='Enter to select · ↑/↓ to move · Ctrl+C to cancel' ;;
	*)
		G_DOT='*' G_ELB='\_' G_PTR='>' G_STAR='*' G_WARN='!' G_ERR='x' G_MASK='*' G_ELL='...' G_OK='+' G_INFO='-'
		LOGO=''
		B_TL='+' B_TR='+' B_BL='+' B_BR='+' B_H='-' B_V='|'
		SPIN='- \ | /' KEYS='Enter to select, up/down to move, Ctrl+C to cancel' ;;
esac

# ---- language ----
# --lang, then AVEN_INSTALL_LANG, then the locale. --help and error reports are English only.
UI_LANG="" LANG_GIVEN=0
case "${AVEN_INSTALL_LANG:-}" in ko*|KO*) UI_LANG=ko LANG_GIVEN=1 ;; en*|EN*) UI_LANG=en LANG_GIVEN=1 ;; esac
if [ -z "$UI_LANG" ]; then
	case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in ko*) UI_LANG=ko ;; *) UI_LANG=en ;; esac
fi
m() { if [ "$UI_LANG" = ko ]; then printf '%s' "$2"; else printf '%s' "$1"; fi; } # m en ko
set_keys() {
	if [ "$G_OK" = '✓' ]; then KEYS=$(m 'Enter to select · ↑/↓ to move · Ctrl+C to cancel' 'Enter 선택 · ↑/↓ 이동 · Ctrl+C 취소')
	else KEYS=$(m 'Enter to select, up/down to move, Ctrl+C to cancel' 'Enter: select, up/down: move, Ctrl+C: cancel'); fi
}
set_keys
# display width: dash's ${#} counts bytes, and Hangul is two columns wide
dw() {
	case "$1" in *[!\ -~]*) ;; *) printf '%s' "${#1}"; return ;; esac
	_db=$(printf '%s' "$1" | LC_ALL=C wc -c)
	_dc=$(printf '%s' "$1" | LC_ALL=C tr -cd '\200-\277' | LC_ALL=C wc -c)
	_dh=$(printf '%s' "$1" | LC_ALL=C tr -cd '\352-\355' | LC_ALL=C wc -c)
	printf '%s' $((_db - _dc + _dh))
}

say() {
	if [ "$FANCY" -eq 1 ]; then printf '%s%s%s %s\n' "$ACC" "$G_DOT" "$RST" "$*"
	else printf 'aven: %s\n' "$*"; fi
}
detail() {
	if [ "$FANCY" -eq 1 ]; then printf '  %s%s  %s%s\n' "$DIM" "$G_ELB" "$*" "$RST"
	else printf 'aven:   %s\n' "$*"; fi
}
warn() {
	if [ "$FANCY" -eq 1 ] && [ -t 2 ]; then printf '%s%s %s%s\n\n' "$YEL" "$G_WARN" "$*" "$RST" >&2
	else printf 'aven: warning: %s\n' "$*" >&2; fi
}
die() {
	if [ "$FANCY" -eq 1 ] && [ -t 2 ]; then printf '%s%s %s %s%s\n' "$RED" "$G_ERR" "$(m Error: 오류:)" "$*" "$RST" >&2
	else printf 'aven: error: %s\n' "$*" >&2; fi
	# only once, and only after we started changing things
	if [ -n "${STAGE:-}" ] && [ "${FAILING:-0}" -eq 0 ]; then
		FAILING=1
		on_failure "$*" || true
	fi
	exit 1
}
STAGE="" # set once we start changing things
FAILING=0
need_arg() { [ "$2" -ge 2 ] || die "$(m "$1 needs a value" "$1 에 값이 필요합니다")"; }
rep() {
	_rs="" _rn=$2
	while [ "$_rn" -gt 0 ]; do _rs="$_rs$1"; _rn=$((_rn - 1)); done
	printf '%s' "$_rs"
}

# box < rows. key<TAB>value, key<TAB>!bold, *heading, ~dim
box() {
	_rows=$(cat)
	_kw=0 _w=44
	while IFS= read -r _r; do
		case "$_r" in *"$TAB"*) _k=${_r%%"$TAB"*}; _kl=$(dw "$_k"); [ "$_kl" -le "$_kw" ] || _kw=$_kl ;; esac
	done <<EOF
$_rows
EOF
	while IFS= read -r _r; do
		case "$_r" in
			*"$TAB"*) _v=${_r#*"$TAB"}; _v=${_v#!}; _n=$((2 + _kw + 2 + $(dw "$_v"))) ;;
			"*"*|"~"*) _n=$((1 + $(dw "$_r"))) ;;
			*) _n=$((2 + $(dw "$_r"))) ;;
		esac
		[ "$_n" -le "$_w" ] || _w=$_n
	done <<EOF
$_rows
EOF
	_bv=$B_V
	_cols=""
	[ "$BG" -eq 1 ] || _cols=$( (stty size <&1) 2>/dev/null | cut -d' ' -f2) || _cols=""
	[ -n "$_cols" ] || _cols=$COLS
	if [ $((_w + 4)) -gt "$_cols" ] 2>/dev/null; then
		# doesn't fit: drop the side borders
		_bv="" _w=$((_cols - 5))
	fi
	if [ -t 1 ] && [ "${TERM:-dumb}" != dumb ]; then
		printf '%s%s%s%s%s\n' "$ACC" "$B_TL" "$(rep "$B_H" $((_w + 2)))" "$B_TR" "$RST"
		while IFS= read -r _r; do
			case "$_r" in
				*"$TAB"*)
					_k=${_r%%"$TAB"*}; _v=${_r#*"$TAB"}
					case "$_v" in "!"*) _v=${_v#!}; _vs="$BOLD$_v$RST" ;; *) _vs=$_v ;; esac
					_c="  $DIM$_k$RST$(rep ' ' $((_kw - $(dw "$_k") + 2)))$_vs"; _n=$((2 + _kw + 2 + $(dw "$_v"))) ;;
				"*"*) _c="$ACC$G_STAR$RST $BOLD${_r#?}$RST"; _n=$((1 + $(dw "$_r"))) ;;
				"~"*) _c="  $DIM${_r#?}$RST"; _n=$((1 + $(dw "$_r"))) ;;
				*) _c="  $_r"; _n=$((2 + $(dw "$_r"))) ;;
			esac
			if [ -n "$_bv" ]; then printf '%s%s%s %s%s %s%s%s\n' "$ACC" "$_bv" "$RST" "$_c" "$(rep ' ' $((_w - _n)))" "$ACC" "$_bv" "$RST"
			else printf ' %s\n' "$_c"; fi
		done <<EOF
$_rows
EOF
		printf '%s%s%s%s%s\n' "$ACC" "$B_BL" "$(rep "$B_H" $((_w + 2)))" "$B_BR" "$RST"
	else
		while IFS= read -r _r; do
			case "$_r" in
				*"$TAB"*) _k=${_r%%"$TAB"*}; _v=${_r#*"$TAB"}; printf '  %s:%s%s\n' "$_k" "$(rep ' ' $((_kw - $(dw "$_k") + 2)))" "${_v#!}" ;;
				"*"*) printf '%s\n' "${_r#?}" ;;
				"~"*) printf '  %s\n' "${_r#?}" ;;
				*) printf '  %s\n' "$_r" ;;
			esac
		done <<EOF
$_rows
EOF
	fi
}

section() {
	_sn=${2:-}
	if [ "$FANCY" -ne 1 ]; then
		if [ -n "$_sn" ]; then printf '\naven: [%s] %s\n' "$_sn" "$1"; else printf '\naven: == %s ==\n' "$1"; fi
		return
	fi
	_sw=${COLS:-80}
	[ "$_sw" -le 72 ] || _sw=72
	_sl=$((_sw - $(dw "$1") - 4))
	if [ -n "$_sn" ]; then _sh="$ACC$_sn$RST  "; _sl=$((_sl - ${#_sn} - 2)); else _sh=""; fi
	[ "$_sl" -ge 3 ] || _sl=3
	# no double blank lines
	if [ "$TIGHT" -eq 1 ]; then TIGHT=0; else echo; fi
	printf '%s%s%s %s%s%s%s %s%s%s\n\n' "$DIM" "$B_H$B_H" "$RST" "$_sh" "$BOLD" "$1" "$RST" "$DIM" "$(rep "$B_H" "$_sl")" "$RST"
}
PHASE=0 PHASES=0
TIGHT=0
phase() {
	PHASE=$((PHASE + 1))
	[ "$PHASES" -ge "$PHASE" ] || PHASES=$PHASE
	section "$1" "$PHASE/$PHASES"
}
elapsed() {
	if [ "$1" -lt 60 ]; then printf "$(m '%ss' '%s초')" "$1"; else printf "$(m '%dm %02ds' '%d분 %02d초')" $(($1 / 60)) $(($1 % 60)); fi
}
T0=""
finished() {
	[ -n "$T0" ] || return 0
	_el=$(elapsed $(($(date +%s) - T0)))
	if [ "$FANCY" -eq 1 ]; then printf '\n%s%s%s %s%s%s %s%s%s\n' "$GRN" "$G_OK" "$RST" "$BOLD" "$(m Done 완료)" "$RST" "$DIM" "$(m "in $_el" "($_el)")" "$RST"
	else say "$(m "done in $_el" "완료 ($_el)")"; fi
}

# spin DOING DONE cmd...: output goes to step.log and is only shown on failure
spin() {
	_s1=$1 _s2=$2
	shift 2
	if [ "$FANCY" -ne 1 ]; then
		say "$_s1"
		"$@"
		return
	fi
	"$@" >"$TMP/step.log" 2>&1 &
	_sp=$!
	_t0=$(date +%s) _si=0
	printf '%s' "$ESC[?25l"
	while kill -0 "$_sp" 2>/dev/null; do
		set -- $SPIN
		shift $((_si % $#))
		printf '\r%s%s%s %s%s%s %s(%s)%s%s' "$ACC" "$1" "$RST" "$ACC" "$_s1" "$G_ELL" "$DIM" "$(elapsed $(($(date +%s) - _t0)))" "$RST" "$ESC[K"
		_si=$((_si + 1))
		sleep 0.12
	done
	_st=0
	wait "$_sp" || _st=$?
	printf '\r%s%s' "$ESC[K" "$ESC[?25h"
	if [ "$_st" -eq 0 ]; then
		printf '%s%s%s %s %s(%s)%s\n' "$GRN" "$G_DOT" "$RST" "$_s2" "$DIM" "$(elapsed $(($(date +%s) - _t0)))" "$RST"
	else
		printf '%s%s%s %s\n' "$RED" "$G_DOT" "$RST" "$_s1"
		tail -n 15 "$TMP/step.log" | while IFS= read -r _l; do printf '  %s%s  %s%s\n' "$DIM" "$G_ELB" "$_l" "$RST"; done
	fi
	return "$_st"
}

human_size() { awk -v b="$1" 'BEGIN { if (b < 1048576) printf "%d KB", b / 1024; else printf "%.1f MB", b / 1048576 }'; }

# bar_line LABEL PCT EXTRA FRAME [WIDTH]. WIDTH stops the bar from jumping around as EXTRA changes.
bar_line() {
	if [ "$G_OK" = '✓' ]; then _bon='━' _boff='─'; else _bon='#' _boff='-'; fi
	_bxw=${5:-$(dw "$3")}
	_bw=$((COLS - $(dw "$1") - 14 - _bxw))
	_bx=$3
	if [ "$_bw" -lt 10 ]; then _bx=""; _bw=$((COLS - $(dw "$1") - 14)); fi
	[ "$_bw" -le 30 ] || _bw=30
	[ "$_bw" -ge 4 ] || _bw=4
	_bn=$((_bw * $2 / 100))
	set -- "$1" "$2" "$_bx" "$4" $SPIN
	_bf=$(($4 % ($# - 4) + 5))
	eval "_bg=\${$_bf}"
	printf '\r%s%s%s %s%s%s %s%s%s%s%s %3d%%%s%s%s%s' "$ACC" "$_bg" "$RST" "$BOLD" "$1" "$RST" \
		"$ACC" "$(rep "$_bon" "$_bn")" "$DIM" "$(rep "$_boff" $((_bw - _bn)))" "$RST" "$2" "$DIM" "${3:+  $3}" "$RST" "$ESC[K"
}
bar_end() {
	printf '\r%s%s' "$ESC[K" "$ESC[?25h"
	if [ "$1" -eq 0 ]; then
		printf '%s%s%s %s %s(%s)%s\n' "$GRN" "$G_DOT" "$RST" "$3" "$DIM" "${4:+$4, }$(elapsed $(($(date +%s) - $5)))" "$RST"
	else
		printf '%s%s%s %s\n' "$RED" "$G_DOT" "$RST" "$2"
		tail -n 15 "$TMP/step.log" | while IFS= read -r _l; do printf '  %s%s  %s%s\n' "$DIM" "$G_ELB" "$_l" "$RST"; done
	fi
}

# progress_run DOING DONE PROBE cmd...: spin with a bar; PROBE guesses the percent
progress_run() {
	_p1=$1 _p2=$2 _pp=$3
	shift 3
	if [ "$FANCY" -ne 1 ]; then spin "$_p1" "$_p2" "$@"; return; fi
	"$@" >"$TMP/step.log" 2>&1 &
	_pid=$!
	_pt0=$(date +%s) _pi=0
	printf '%s' "$ESC[?25l"
	while kill -0 "$_pid" 2>/dev/null; do
		_pv=$($_pp 2>/dev/null) || _pv=0
		case "$_pv" in ""|*[!0-9]*) _pv=0 ;; esac
		[ "$_pv" -le 99 ] || _pv=99
		bar_line "$_p1" "$_pv" "$(elapsed $(($(date +%s) - _pt0)))" "$_pi"
		_pi=$((_pi + 1))
		sleep 0.15
	done
	_pst=0
	wait "$_pid" || _pst=$?
	[ "$_pst" -ne 0 ] || bar_line "$_p1" 100 "" "$_pi"
	bar_end "$_pst" "$_p1" "$_p2" "" "$_pt0"
	return "$_pst"
}

# fetch_bar DOING DONE OUT URL. No tty or no Content-Length: plain spin.
fetch_bar() {
	_f1=$1 _f2=$2 _fo=$3 _fu=$4
	_ft=""
	[ "$FANCY" -ne 1 ] || _ft=$(gh_curl -I "$_fu" 2>/dev/null | tr -d '\r' | sed -n 's/^[Cc]ontent-[Ll]ength: *\([0-9][0-9]*\)$/\1/p' | tail -n1)
	if [ "$FANCY" -ne 1 ] || [ -z "$_ft" ] || [ "$_ft" -le 0 ]; then
		spin "$_f1" "$_f2" gh_curl -o "$_fo" "$_fu"
		return
	fi
	: >"$_fo"
	gh_curl -o "$_fo" "$_fu" >"$TMP/step.log" 2>&1 &
	_fp=$!
	_t0=$(date +%s) _si=0
	# room for "61.7/61.7 MB  999.9 MB/s"
	_fxw=$(( $(dw "$(human_size "$_ft")") * 2 + 15 ))
	printf '%s' "$ESC[?25l"
	while :; do
		_fa=0
		kill -0 "$_fp" 2>/dev/null && _fa=1
		_fs=$(wc -c <"$_fo" 2>/dev/null | tr -d ' ') || _fs=0
		[ -n "$_fs" ] || _fs=0
		[ "$_fs" -le "$_ft" ] || _fs=$_ft
		_el=$(($(date +%s) - _t0))
		[ "$_el" -gt 0 ] || _el=1
		bar_line "$_f1" $((_fs * 100 / _ft)) "$(human_size "$_fs") / $(human_size "$_ft")  $(human_size $((_fs / _el)))/s" "$_si" "$_fxw"
		[ "$_fa" -eq 1 ] || break
		_si=$((_si + 1))
		sleep 0.15
	done
	_st=0
	wait "$_fp" || _st=$?
	bar_end "$_st" "$_f1" "$_f2" "$(human_size "$_ft")" "$_t0"
	return "$_st"
}

TMP=$(mktemp -d)
TTY=0 STTY_SAVED=""
BG=0 # in the background of the terminal (see bg_tty): stty and /dev/tty reads would stop the script
cleanup() {
	_rc=$?
	# set -e failure rather than die()
	if [ "$_rc" -ne 0 ] && [ "$_rc" -ne 130 ] && [ -n "$STAGE" ] && [ "$FAILING" -eq 0 ]; then
		FAILING=1
		on_failure "a command failed (exit status $_rc) while: $STAGE" || true # report stays English
	fi
	if [ "$TTY" -eq 1 ]; then
		[ -z "$STTY_SAVED" ] || stty "$STTY_SAVED" </dev/tty 2>/dev/null || true
		printf '%s' "$ESC[?25h" >/dev/tty 2>/dev/null || true
	elif [ "$FANCY" -eq 1 ]; then
		printf '%s' "$ESC[?25h"
	fi
	rm -rf "$TMP"
}
IN_BOX=0 # cursor is inside an input box
trap cleanup EXIT
trap '[ "$IN_BOX" -eq 0 ] || printf "%s[2B\n" "$ESC" >/dev/tty; exit 130' INT TERM

# bg_tty: the script runs in the background of its controlling terminal. sudo-rs does this to
# `curl ... | sudo sh`; stty and reads on /dev/tty then stop the script with SIGTTOU/SIGTTIN.
bg_tty() { # stat after "comm) ": state ppid pgrp session tty_nr tpgid
	_st=$(cat /proc/$$/stat 2>/dev/null) || return 1
	set -- ${_st##*) }
	[ "${5:-0}" != 0 ] && [ "${6:--1}" != -1 ] && [ "$6" != "$3" ]
}

# take_tty: classic sudo with use_pty (the default on Ubuntu 24.04) also starts the script in the
# background when sudo itself runs from a script or a pipe, but moves it to the foreground when it first
# changes the terminal. Do that now by setting the current modes again. Not done under sudo-rs, where
# the script can stay stopped.
take_tty() {
	[ -n "${SUDO_COMMAND:-}" ] || return 0
	case "$(sudo -V 2>/dev/null | head -n1)" in "Sudo version "*) ;; *) return 0 ;; esac
	_tm=$(stty -g </dev/tty 2>/dev/null) || return 0
	stty "$_tm" </dev/tty 2>/dev/null || true
}

SECRET_VARS="AVEN_ADMIN_PASSWORD AVEN_JOIN_TOKEN GITHUB_TOKEN"
# Run again by sudo (below): read the secrets the unprivileged run left in its private directory.
if [ -n "${AVEN_INSTALLER_SECRETS:-}" ] && [ "$(id -u)" -eq 0 ] && [ -d "$AVEN_INSTALLER_SECRETS" ]; then
	for _n in $SECRET_VARS; do
		[ -f "$AVEN_INSTALLER_SECRETS/secret.$_n" ] || continue
		_v=$(cat "$AVEN_INSTALLER_SECRETS/secret.$_n") || continue
		eval "$_n=\$_v"
		rm -f "$AVEN_INSTALLER_SECRETS/secret.$_n"
	done
	_v=""
fi
unset AVEN_INSTALLER_SECRETS

# Not root: run again with sudo and the terminal as input, so sudo keeps the script in the foreground.
if [ "$(id -u)" -ne 0 ]; then
	case " $* " in
		*" -h "*|*" --help "*) ;; # the help needs no root
		*)
			command -v sudo >/dev/null 2>&1 || die "$(m "run as root (sudo was not found)" "root로 실행하세요 (sudo가 없습니다)")"
			if [ -f "$0" ] && head -n1 "$0" | grep -q '^#!'; then
				SELF=$0
			else
				# piped into sh: the script is not on disk, so download it again
				SELF=$TMP/install-server.sh
				{ curl --proto =https --tlsv1.2 -fsSL --retry 3 -o "$SELF" \
					"${AVEN_INSTALLER_URL:-https://raw.githubusercontent.com/$REPO/main/install-server.sh}" &&
					head -n1 "$SELF" | grep -q '^#!'; } || die "$(m "could not download the installer to run it with sudo; run it as root" "sudo로 다시 실행하려고 설치 스크립트를 받지 못했습니다. root로 실행하세요")"
			fi
			# sudo resets the environment; pass on the settings this script reads. Secrets go through
			# files in the private $TMP (0700): sudo's command line stays visible in ps for the whole run.
			set -- sh "$SELF" "$@"
			for _n in AVEN_REPO AVEN_REPORT_URL AVEN_INSTALL_LANG NO_COLOR TERM COLORTERM LANG LC_ALL LC_CTYPE LC_MESSAGES; do
				eval "[ -z \"\${$_n+x}\" ] || set -- \"$_n=\$$_n\" \"\$@\""
			done
			_sec=0
			for _n in $SECRET_VARS; do
				eval "[ -z \"\${$_n+x}\" ]" && continue
				eval "printf '%s' \"\$$_n\"" >"$TMP/secret.$_n" || die "$(m "could not hand $_n to sudo" "$_n 값을 sudo에 넘기지 못했습니다")"
				_sec=1
			done
			[ "$_sec" -eq 0 ] || set -- "AVEN_INSTALLER_SECRETS=$TMP" "$@"
			_rc=0
			if (exec </dev/tty) 2>/dev/null; then sudo env "$@" </dev/tty || _rc=$?
			else sudo env "$@" || _rc=$?; fi
			exit "$_rc" ;;
	esac
fi

PUBLIC_URL=""
BASE_DOMAIN=""
ACME_EMAIL=""
ADMIN_PASSWORD="${AVEN_ADMIN_PASSWORD:-}"
VERSION=latest
FROM_DIR=""
RAILPACK_VERSION=v0.42.0
RAILPACK=1
INSTALL_DOCKER=0
START=1
YES=0
ROLE=""
SERVER=""
JOIN_TOKEN="${AVEN_JOIN_TOKEN:-}"
PRIVATE_ADDR=""
REGION_FLAGS=0 # --server or --token was given
SKIP_CHECKS=0
REPORT=ask
REPORT_URL=${AVEN_REPORT_URL:-https://report.aven.turin.my/}
UNINSTALL=0
PURGE=0

while [ $# -gt 0 ]; do
	case "$1" in
		--public-url) need_arg "$1" $#; PUBLIC_URL=$2; shift 2 ;;
		--public-url=*) PUBLIC_URL=${1#*=}; shift ;;
		--base-domain) need_arg "$1" $#; BASE_DOMAIN=$2; shift 2 ;;
		--base-domain=*) BASE_DOMAIN=${1#*=}; shift ;;
		--acme-email) need_arg "$1" $#; ACME_EMAIL=$2; shift 2 ;;
		--acme-email=*) ACME_EMAIL=${1#*=}; shift ;;
		--admin-password) need_arg "$1" $#; ADMIN_PASSWORD=$2; shift 2 ;;
		--admin-password=*) ADMIN_PASSWORD=${1#*=}; shift ;;
		--version) need_arg "$1" $#; VERSION=$2; shift 2 ;;
		--version=*) VERSION=${1#*=}; shift ;;
		--from-dir) need_arg "$1" $#; FROM_DIR=$2; shift 2 ;;
		--from-dir=*) FROM_DIR=${1#*=}; shift ;;
		--railpack-version) need_arg "$1" $#; RAILPACK_VERSION=$2; shift 2 ;;
		--railpack-version=*) RAILPACK_VERSION=${1#*=}; shift ;;
		--no-railpack) RAILPACK=0; shift ;;
		--install-docker) INSTALL_DOCKER=1; shift ;;
		--no-start) START=0; shift ;;
		--role) need_arg "$1" $#; ROLE=$2; shift 2 ;;
		--role=*) ROLE=${1#*=}; shift ;;
		--server) need_arg "$1" $#; SERVER=$2; REGION_FLAGS=1; shift 2 ;;
		--server=*) SERVER=${1#*=}; REGION_FLAGS=1; shift ;;
		--token) need_arg "$1" $#; JOIN_TOKEN=$2; REGION_FLAGS=1; shift 2 ;;
		--token=*) JOIN_TOKEN=${1#*=}; REGION_FLAGS=1; shift ;;
		--private-address) need_arg "$1" $#; PRIVATE_ADDR=$2; shift 2 ;;
		--private-address=*) PRIVATE_ADDR=${1#*=}; shift ;;
		--skip-checks) SKIP_CHECKS=1; shift ;;
		--report) REPORT=yes; shift ;;
		--no-report) REPORT=no; shift ;;
		--uninstall) UNINSTALL=1; shift ;;
		--purge) PURGE=1; shift ;;
		--lang|--lang=*)
			if [ "$1" = --lang ]; then need_arg "$1" $#; _l=$2; shift 2; else _l=${1#*=}; shift; fi
			case "$_l" in en|ko) UI_LANG=$_l LANG_GIVEN=1; set_keys ;; *) die "--lang must be en or ko" ;; esac ;;
		-y|--yes) YES=1; shift ;;
		-h|--help)
			if [ -f "$0" ] && head -n1 "$0" | grep -q '^#!'; then sed -n '2,/^set -eu/p' "$0" | sed -e '$d' -e 's/^# \{0,1\}//'
			else echo "usage: curl -fsSL .../install-server.sh | sh [-s -- options]; see https://github.com/$REPO/blob/main/install-server.sh"; fi
			exit 0 ;;
		*) die "$(m "unknown option: $1 (see --help)" "알 수 없는 옵션: $1 (--help 참고)")" ;;
	esac
done

# ---- checks ----

[ "$(id -u)" -eq 0 ] || die "$(m "run as root (pipe into 'sh -s -- ...'; it runs sudo itself)" "root로 실행하세요 ('sh -s -- ...'로 넘기면 sudo를 직접 부릅니다)")"
[ "$(uname -s)" = Linux ] || die "$(m "only Linux is supported" "Linux만 지원합니다")"
case "$(uname -m)" in
	x86_64|amd64) ARCH=amd64 ;;
	aarch64|arm64) ARCH=arm64 ;;
	*) die "$(m "unsupported architecture: $(uname -m) (amd64 and arm64 only)" "지원하지 않는 아키텍처: $(uname -m) (amd64, arm64만)")" ;;
esac
command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] || die "$(m "systemd is required" "systemd가 필요합니다")"
for c in curl tar; do command -v $c >/dev/null 2>&1 || die "$(m "$c is required" "$c 명령이 필요합니다")"; done
if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v openssl >/dev/null 2>&1; then
	sha256() { openssl dgst -sha256 -r "$1" | cut -d' ' -f1; }
else
	die "$(m "sha256sum or openssl is required" "sha256sum 또는 openssl이 필요합니다")"
fi

migrate_first() {
	die "$(m "Found $1. Back up the data and keys and migrate to $2 before rerunning this installer (docs/self-hosting.md#upgrading-from-keel)." "$1 발견. 데이터와 키를 백업하고 $2 환경으로 이전한 뒤 다시 실행하세요 (docs/self-hosting.ko.md#upgrading-from-keel).")"
}
has_keel_db() { [ -e "$1/keel.db" ] || [ -e "$1/keel.db-wal" ] || [ -e "$1/keel.db-shm" ]; }
unit_in_use() { systemctl is-active --quiet "$1" 2>/dev/null || systemctl is-enabled "$1" 2>/dev/null | grep -Eq '^enabled(-runtime)?$'; }
check_old_unit() {
	if unit_in_use "$1"; then
		die "$(m "$1.service is active or enabled. Stop and disable it, then migrate to $2.service before rerunning this installer." "$1.service가 실행 중이거나 활성화돼 있습니다. 중지하고 비활성화한 뒤 $2.service로 이전하고 다시 실행하세요.")"
	fi
}

# The 0.4 Aven self container carries both labels. Give it the usual dashboard guidance.
docker_list_failed() { die "$(m "Could not check Docker containers. Start Docker and try again." "Docker 컨테이너를 확인할 수 없습니다. Docker를 시작하고 다시 실행하세요.")"; }
check_keel_self() {
	_old=$(docker ps "$@" --filter label=keel.self --format '{{.Names}}') || docker_list_failed
	[ -z "$_old" ] || migrate_first "keel.self ($_old)" aven-server
}
check_docker_ownership() {
	_self=$(docker ps "$@" --filter label=aven.self --format '{{.Names}}') || docker_list_failed
	if [ -n "$_self" ]; then
		if [ "$UNINSTALL" -eq 1 ]; then
			die "$(m "Aven-on-Aven containers still own the server data ($_self). Back up the data and remove those containers before uninstalling." "Aven-on-Aven 컨테이너($_self)가 서버 데이터를 사용합니다. 데이터를 백업하고 컨테이너를 제거한 뒤 다시 실행하세요.")"
		fi
		die "$(m "aven-server runs as a Docker container here (Aven on Aven). Upgrade it from the dashboard. To return to systemd see docs/aven-on-aven.md." "aven-server가 Docker 컨테이너(Aven on Aven)로 실행 중입니다. 대시보드에서 업그레이드하세요. systemd로 돌아가려면 docs/aven-on-aven.ko.md를 보세요.")"
	fi
	check_keel_self
	if [ "$PURGE" -eq 1 ] && [ "$HAVE_SERVER" -eq 1 ]; then
		# Self containers bind these directories at their host paths. A stopped Keel
		# container matters only if it still mounts files this purge could delete.
		if physical_dir "$CONF_DIR"; then check_keel_self -a --filter "volume=$CONF_DIR"; fi
		if can_purge_data "$DATA"; then check_keel_self -a --filter "volume=$DATA"; fi
	fi
}

bg_tty && BG=1
if [ "$BG" -eq 1 ] && [ "$YES" -eq 0 ]; then
	take_tty
	bg_tty || BG=0
fi
if [ "$BG" -eq 1 ] && [ "$YES" -eq 0 ] && (exec </dev/tty) 2>/dev/null; then
	die "$(m "the installer runs in the background of this terminal and cannot ask its questions. sudo-rs (the default sudo since Ubuntu 25.10) does this when a script is piped into 'sudo sh'. Pipe it into plain 'sh' instead; it runs sudo itself:
  curl -fsSL https://install.aven.turin.my | sh
Or pass --yes and the options (see --help)." "설치 스크립트가 터미널의 백그라운드에서 실행 중이라 질문을 할 수 없습니다. 'sudo sh'로 넘기면 sudo-rs(Ubuntu 25.10부터 기본 sudo)가 이렇게 합니다. 그냥 'sh'로 넘기세요. sudo는 스크립트가 직접 부릅니다:
  curl -fsSL https://install.aven.turin.my | sh
또는 --yes와 옵션을 주세요 (--help 참고).")"
fi

env_get() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -n1; }
UPGRADE=0
DATA=/var/lib/aven
if [ -f "$ENV_FILE" ]; then
	UPGRADE=1
	d=$(env_get AVEN_DATA)
	DATA=${d:-$DATA}
	lib=$(env_get AVEN_AGENT_BIN_DIR)
	LIB_DIR=${lib:-$LIB_DIR}
fi

case "$ROLE" in
	""|main|region) ;;
	*) die "$(m "--role must be main or region" "--role은 main 또는 region이어야 합니다")" ;;
esac
[ -n "$ROLE" ] || [ "$REGION_FLAGS" -eq 0 ] || ROLE=region
AGENT=0 # aven-agent from install-agent.sh is already on this machine
{ [ -f "$AGENT_UNIT" ] || [ -f "$AGENT_ENV" ] || [ -f "$AGENT_CRED" ]; } && AGENT=1
SAVED_AGENT_ENV=$AGENT_ENV
SAVED_AGENT_CRED=$AGENT_CRED
HAVE_SERVER=0
{ [ "$UPGRADE" -eq 1 ] || [ -f "$UNIT" ] || [ -e "$BIN_DIR/aven-server" ]; } && HAVE_SERVER=1
if [ "$UNINSTALL" -eq 0 ] || [ "$HAVE_SERVER" -eq 1 ]; then check_old_unit keel-server aven-server; fi
# Earlier Aven installers ran aven-agent as keel-agent.service. On a region server the main server's
# install-agent.sh moves it to aven-agent.service with its credentials while the containers keep running.
KEEL_AGENT=0
if [ "$UNINSTALL" -eq 0 ] && [ "$AGENT" -eq 0 ] && { unit_in_use keel-agent ||
	{ [ -f /etc/systemd/system/keel-agent.service ] && [ -s /var/lib/keel-agent/credentials.json ]; }; }; then
	KEEL_AGENT=1 AGENT=1
	SAVED_AGENT_ENV=/etc/keel-agent/agent.env
	SAVED_AGENT_CRED=/var/lib/keel-agent/credentials.json
elif [ "$UNINSTALL" -eq 0 ] || [ "$AGENT" -eq 1 ]; then
	check_old_unit keel-agent aven-agent
fi
if [ "$UPGRADE" -eq 1 ]; then
	[ "$ROLE" != region ] || die "$(m "this machine already runs aven-server ($ENV_FILE); a region server is a separate machine" "이 머신에서 이미 aven-server가 실행 중입니다 ($ENV_FILE). 리전 서버는 다른 머신이어야 합니다")"
	ROLE=main
fi

# ---- questions (on a terminal only) ----

# /dev/tty exists even without a controlling terminal (cron, CI, ssh without -t); only opening it tells.
[ "$YES" -eq 0 ] && (exec </dev/tty >/dev/tty) 2>/dev/null && TTY=1
tty_ok() { [ "$TTY" -eq 1 ]; }
PRETTY=0
if tty_ok; then
	STTY_SAVED=$(stty -g </dev/tty 2>/dev/null || true)
	[ "${TERM:-dumb}" = dumb ] || PRETTY=1
fi
COLS=""
[ "$BG" -eq 1 ] || COLS=$( (stty size </dev/tty) 2>/dev/null | cut -d' ' -f2) || COLS=""
[ -n "$COLS" ] || COLS=$(tput cols 2>/dev/null || echo 80)
[ "$COLS" -gt 20 ] 2>/dev/null || COLS=80

if [ -z "$ROLE" ] && ! tty_ok; then
	# without a terminal an existing agent is upgraded; otherwise this is a main server, as before
	if [ "$AGENT" -eq 1 ]; then ROLE=region; else ROLE=main; fi
fi

rows_of() { echo $((($(dw "$1") + $2 - 1) / COLS + 1)); }

key() { # one key into KEY
	_kc=$(dd bs=1 count=1 2>/dev/null </dev/tty | od -An -tu1 | tr -d ' \n')
	case "$_kc" in
		10|13) KEY=enter ;;
		127|8) KEY=bs ;;
		27)
			stty min 0 time 1 </dev/tty
			_ks=$(dd bs=2 count=1 2>/dev/null </dev/tty | od -An -tu1 | tr -s ' ')
			stty min 1 time 0 </dev/tty
			case "$_ks" in *"91 65"*|*"79 65"*) KEY=up ;; *"91 66"*|*"79 66"*) KEY=down ;; *) KEY=other ;; esac ;;
		"") KEY=other ;;
		*)
			if [ "$_kc" -ge 32 ] && [ "$_kc" -le 126 ]; then KEY=$(printf "\\$(printf %03o "$_kc")")
			else KEY=other; fi ;;
	esac
}
raw() { stty -icanon -echo min 1 time 0 </dev/tty; }
cooked() { [ -z "$STTY_SAVED" ] || stty "$STTY_SAVED" </dev/tty; }

UI_ERR=""
# ui_input VAR TITLE HINT DEFAULT FOOTER [secret]. Caller validates; on bad input set UI_ERR and ask again.
ui_input() {
	_iv=$1 _it=$2 _ih=$3 _id=$4 _if=$5 _is=${6:-}
	[ -n "$_if" ] || { [ -z "$_id" ] || _if=$(m "Enter to use $_id" "Enter를 누르면 $_id"); }
	if [ "$PRETTY" -ne 1 ]; then
		[ -z "$UI_ERR" ] || printf '  %s\n' "$UI_ERR" >/dev/tty
		printf '%s' "$_it" >/dev/tty
		[ -z "$_id" ] || printf ' [%s]' "$_id" >/dev/tty
		printf ': ' >/dev/tty
		[ -z "$_is" ] || stty -echo </dev/tty
		_a=""
		read -r _a </dev/tty || { cooked; die "$(m "no answer (input closed); pass the options on the command line" "답이 없습니다 (입력이 닫힘). 옵션을 명령줄로 주세요")"; }
		[ -z "$_is" ] || { cooked; printf '\n' >/dev/tty; }
		[ -n "$_a" ] || _a=$_id
		eval "$_iv=\$_a"
		return
	fi
	_bw=$((COLS - 1))
	[ "$_bw" -le 100 ] || _bw=100
	_above=$(($(rows_of "$_it" 1) + 1))
	{
		printf ' %s%s%s\n' "$BOLD" "$_it" "$RST"
		if [ -n "$_ih" ]; then
			printf ' %s%s%s\n' "$DIM" "$_ih" "$RST"
		fi
		printf '%s%s%s%s%s\n' "$DIM" "$B_TL" "$(rep "$B_H" $((_bw - 2)))" "$B_TR" "$RST"
		printf '%s%s%s %s%s%s %s%s%s%s\n' "$DIM" "$B_V" "$RST" "$ACC" "$G_PTR" "$RST" "$(rep ' ' $((_bw - 5)))" "$DIM" "$B_V" "$RST"
		printf '%s%s%s%s%s\n' "$DIM" "$B_BL" "$(rep "$B_H" $((_bw - 2)))" "$B_BR" "$RST"
		if [ -n "$UI_ERR" ]; then printf '  %s%s %s%s\n' "$RED" "$G_ELB" "$UI_ERR" "$RST"
		else printf '  %s%s%s\n' "$DIM" "$_if" "$RST"; fi
		printf '%s[%dA%s[5G' "$ESC" $((2 + $(rows_of "${UI_ERR:-$_if}" 4))) "$ESC"
	} >/dev/tty
	[ -z "$_ih" ] || _above=$((_above + $(rows_of "$_ih" 1)))
	_a=""
	IN_BOX=1
	if [ -z "$_is" ]; then
		read -r _a </dev/tty || die "$(m "no answer (input closed); pass the options on the command line" "답이 없습니다 (입력이 닫힘). 옵션을 명령줄로 주세요")"
	else
		raw
		while :; do
			key
			case "$KEY" in
				enter) break ;;
				bs) [ -z "$_a" ] || { _a=${_a%?}; printf '\b \b' >/dev/tty; } ;;
				up|down|other) ;;
				*) _a="$_a$KEY"; printf '%s' "$G_MASK" >/dev/tty ;;
			esac
		done
		cooked
		printf '\n' >/dev/tty
	fi
	IN_BOX=0
	printf '%s[%dA%s[J' "$ESC" $((_above + $(rows_of "$_a" 4))) "$ESC" >/dev/tty
	[ -n "$_a" ] || _a=$_id
	eval "$_iv=\$_a"
}

# ui_select TITLE HINT DEFAULT opts... -> SEL
ui_select() {
	_st=$1 _sh=$2 SEL=$3
	shift 3
	_sn=$#
	if [ "$PRETTY" -ne 1 ]; then
		printf '%s\n' "$_st" >/dev/tty
		[ -z "$_sh" ] || printf '%s\n' "$_sh" >/dev/tty
		_i=1
		for _o in "$@"; do printf '  %d. %s\n' "$_i" "$_o" >/dev/tty; _i=$((_i + 1)); done
		while :; do
			printf "$(m 'Choose 1-%d [%d]: ' '1-%d 중 선택 [%d]: ')" "$_sn" "$SEL" >/dev/tty
			_a=""
			read -r _a </dev/tty || die "$(m "no answer (input closed); pass the options on the command line" "답이 없습니다 (입력이 닫힘). 옵션을 명령줄로 주세요")"
			[ -n "$_a" ] || _a=$SEL
			case "$_a" in [1-9]) [ "$_a" -gt "$_sn" ] || { SEL=$_a; break; } ;; esac
		done
		return
	fi
	_above=$(rows_of "$_st" 1)
	{
		printf ' %s%s%s\n' "$BOLD" "$_st" "$RST"
		[ -z "$_sh" ] || printf ' %s%s%s\n' "$DIM" "$_sh" "$RST"
	} >/dev/tty
	[ -z "$_sh" ] || _above=$((_above + $(rows_of "$_sh" 1)))
	raw
	printf '%s' "$ESC[?25l" >/dev/tty
	_first=1
	while :; do
		[ "$_first" -eq 1 ] || printf '%s[%dA' "$ESC" $((_sn + 1)) >/dev/tty
		_first=0
		_i=1
		for _o in "$@"; do
			if [ "$_i" -eq "$SEL" ]; then printf '\r%s[K %s%s %d. %s%s\n' "$ESC" "$ACC" "$G_PTR" "$_i" "$_o" "$RST"
			else printf '\r%s[K   %d. %s\n' "$ESC" "$_i" "$_o"; fi
			_i=$((_i + 1))
		done >/dev/tty
		printf '\r%s[K  %s%s%s\n' "$ESC" "$DIM" "$KEYS" "$RST" >/dev/tty
		key
		case "$KEY" in
			up|k) [ "$SEL" -le 1 ] || SEL=$((SEL - 1)) ;;
			down|j) [ "$SEL" -ge "$_sn" ] || SEL=$((SEL + 1)) ;;
			enter) break ;;
			[1-9]) [ "$KEY" -gt "$_sn" ] || { SEL=$KEY; break; } ;;
			y|Y) [ "$_sn" -ne 2 ] || { SEL=1; break; } ;;
			n|N) [ "$_sn" -ne 2 ] || { SEL=2; break; } ;;
		esac
	done
	cooked
	printf '%s%s[%dA%s[J' "$ESC[?25h" "$ESC" $((_above + _sn + 1)) "$ESC" >/dev/tty
}
nth() { shift "$1"; printf '%s' "$1"; }

ui_done() {
	UI_ERR=""
	[ "$PRETTY" -eq 1 ] || return 0
	printf '%s%s%s %s%s%s\n  %s%s%s  %s\n\n' "$ACC" "$G_DOT" "$RST" "$BOLD" "$1" "$RST" "$DIM" "$G_ELB" "$RST" "$2" >/dev/tty
}

valid() { case "$1" in *[!A-Za-z0-9.:/_@+-]*) return 1 ;; esac; }
safe() { # reject characters that would break the env file
	valid "$2" || die "$(m "$1 contains unexpected characters: $2" "$1 에 쓸 수 없는 문자가 있습니다: $2")"
}
url_problem() { # prints the problem, or nothing
	case "$1" in
		http://localhost|http://localhost:*|http://127.0.0.1|http://127.0.0.1:*)
			case "${1##*:}" in *[!0-9]*|"") m "needs a port, e.g. http://localhost:7070" "포트가 필요합니다 (예: http://localhost:7070)" ;; esac ;;
		https://?*) valid "$1" || m "contains unexpected characters" "쓸 수 없는 문자가 있습니다" ;;
		*) m "must be an https:// URL (or http://localhost:PORT)" "https:// URL이어야 합니다 (또는 http://localhost:포트)" ;;
	esac
}
domain_problem() {
	case "$1" in
		"") m "is required" "필수입니다" ;;
		.*|*.|*..*|*[!A-Za-z0-9.-]*) m "must be a domain name such as apps.example.com" "apps.example.com 같은 도메인 이름이어야 합니다" ;;
	esac
}
email_problem() {
	case "$1" in
		"") ;;
		?*@?*.?*) valid "$1" || m "contains unexpected characters" "쓸 수 없는 문자가 있습니다" ;;
		*) m "must be an email address" "이메일 주소 형식이 아닙니다" ;;
	esac
}
password_problem() {
	[ ${#1} -ge 8 ] || { m "The admin password must have at least 8 characters." "admin 비밀번호는 8자 이상이어야 합니다."; return; }
	case "$1" in
		# a tab or newline would break the env file
		*"$TAB"*|*"$NL"*|*"$CR"*) m "The admin password must not contain tabs or line breaks." "admin 비밀번호에 탭이나 줄바꿈을 쓸 수 없습니다." ;;
		*[\"\'\\\$\`\ ]*) m "The admin password must not contain quotes, backslashes, \$, backticks or spaces." "admin 비밀번호에 따옴표, 백슬래시, \$, 백틱, 공백을 쓸 수 없습니다." ;;
	esac
}
server_problem() {
	case "$1" in
		https://?*) case "${1#https://}" in *[!]A-Za-z0-9.:/_[-]*) m "contains unexpected characters" "쓸 수 없는 문자가 있습니다" ;; esac ;;
		*) m "must be an https:// URL" "https:// URL이어야 합니다" ;;
	esac
}
token_problem() {
	case "$1" in
		"") m "The join token is required. Create one in Admin > Server nodes > Add node on the main server." "조인 토큰이 필요합니다. 메인 서버의 어드민 > 서버 노드 > 노드 추가에서 만드세요." ;;
		*[!A-Za-z0-9]*) m "The join token has unexpected characters; paste only the token." "조인 토큰에 쓸 수 없는 문자가 있습니다. 토큰만 붙여 넣으세요." ;;
	esac
}
address_problem() {
	case "$1" in *[!0-9A-Fa-f.:]*) m "must be an IP address such as 100.64.0.2" "100.64.0.2 같은 IP 주소여야 합니다" ;; esac
}
agent_get() { # agent_get AVEN_KEY: the saved agent setting. A keel-agent env file may still use KEEL_KEY
	_v=$(sed -n "s/^$1=//p" "$SAVED_AGENT_ENV" 2>/dev/null | tail -n1)
	[ -n "$_v" ] || [ "$KEEL_AGENT" -eq 0 ] || _v=$(sed -n "s/^KEEL_${1#AVEN_}=//p" "$SAVED_AGENT_ENV" 2>/dev/null | tail -n1)
	printf '%s' "$_v"
}
fetch_agent_script() { # the main server's agent installer, so the agent matches the server version
	_url=$1/install-agent.sh
	set --
	# A main server with a private CA is trusted through the CA an earlier agent install saved.
	_ca=${SAVED_AGENT_ENV%/*}/ca.pem
	if [ -n "$(agent_get AVEN_CA_FILE)" ] && [ -f "$_ca" ]; then set -- --cacert "$_ca"; fi
	curl --proto =https --tlsv1.2 -fsSL --retry 2 "$@" -o "$TMP/install-agent.sh" "$_url" 2>/dev/null &&
		grep -q 'agent installer' "$TMP/install-agent.sh"
}
have_railpack() { command -v railpack >/dev/null 2>&1 || [ -x "$BIN_DIR/railpack" ]; }
gh_curl() {
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		curl --proto =https --tlsv1.2 -fsSL --retry 3 -H "Authorization: Bearer $GITHUB_TOKEN" "$@"
	else
		curl --proto =https --tlsv1.2 -fsSL --retry 3 "$@"
	fi
}

# ---- preflight, diagnosis, reports ----

PF_FAIL=0
CHECKS="" # KEY=STATUS pairs for the error report
pf() { # pf ok|warn|fail|info KEY LABEL TEXT [HINT]
	_ps=$1
	CHECKS="$CHECKS $2=$_ps"
	shift 2
	case "$_ps" in
		ok) _pc=$GRN _pg=$G_OK ;;
		warn) _pc=$YEL _pg=$G_WARN ;;
		fail) _pc=$RED _pg=$G_ERR; PF_FAIL=1 ;;
		*) _pc=$DIM _pg=$G_INFO ;;
	esac
	printf '[%s] %s: %s%s\n' "$_ps" "$1" "$2" "${3:+ ($3)}" >>"$TMP/checks.txt"
	if [ "$FANCY" -eq 1 ]; then
		printf '  %s%s%s %s%s%s%s  %s\n' "$_pc" "$_pg" "$RST" "$DIM" "$1" "$RST" "$(rep ' ' $((12 - $(dw "$1"))))" "$2"
		[ -z "${3:-}" ] || printf '  %s%s%s  %s%s%s\n' "$DIM" "$(rep ' ' 14)" "$G_ELB" "$3" "$RST" ""
	else
		printf 'aven:   [%s] %s: %s\n' "$_ps" "$1" "$2"
		[ -z "${3:-}" ] || printf 'aven:          %s\n' "$3"
	fi
}
kib_to_gib() { awk -v k="$1" 'BEGIN { printf "%.1f", k / 1048576 }'; }

# port_user PROTO PORT: process or container on the port, empty if free
port_user() {
	if [ "$1" = udp ]; then _pl=$(ss -Hulnp "sport = :$2" 2>/dev/null | head -n1)
	else _pl=$(ss -Htlnp "sport = :$2" 2>/dev/null | head -n1); fi
	[ -n "$_pl" ] || return 0
	_pn=$(printf '%s' "$_pl" | sed -n 's/.*users:(("\([^"]*\)".*/\1/p')
	if [ "$_pn" = docker-proxy ] && command -v docker >/dev/null 2>&1; then
		_cn=$(docker ps --filter "publish=$2/$1" --format '{{.Names}}' 2>/dev/null | head -n1)
		[ -z "$_cn" ] || _pn="$(m container 컨테이너) $_cn"
	fi
	printf '%s' "${_pn:-$(m "another program" "다른 프로그램")}"
}

# preflight main|region
preflight() {
	PF_FAIL=0
	CHECKS=""
	section "$(m "Checking this server" "서버 점검")"
	if [ "$1" = main ]; then
		if command -v ss >/dev/null 2>&1; then
			for _pp in tcp/80 tcp/443 udp/443; do
				_who=$(port_user "${_pp%/*}" "${_pp#*/}")
				_pl="$(m Port 포트) ${_pp#*/}/${_pp%/*}"
				_pk="port-${_pp#*/}-${_pp%/*}"
				case "$_who" in
					"") pf ok "$_pk" "$_pl" "$(m free "비어 있음")" ;;
					*" aven-proxy") pf ok "$_pk" "$_pl" "$(m "$_who (an earlier install)" "$_who (이전 설치)")" ;;
					*) pf fail "$_pk" "$_pl" "$(m "used by $_who" "$_who 사용 중")" "$(m "Aven's proxy needs it. Stop $_who, or see 'Port 80 or 443 is in use' in docs/self-hosting.md" "Aven 프록시가 이 포트를 써야 합니다. $_who 프로세스를 멈추거나 docs/self-hosting.ko.md의 '80 또는 443 포트를 쓰는 중'을 보세요")" ;;
				esac
			done
		else
			pf warn ports "$(m Ports 포트)" "$(m "not checked" "확인 못 함")" "$(m "ss was not found" "ss 명령이 없습니다")"
		fi
	fi
	_mk=$(awk '/^MemTotal:/ { print $2 }' /proc/meminfo 2>/dev/null)
	if [ -n "$_mk" ]; then
		_ml=$(m Memory 메모리)
		if [ "$_mk" -lt 524288 ]; then pf fail memory "$_ml" "$(kib_to_gib "$_mk") GiB" "$(m "Aven, its proxy and one app need about 1 GiB" "Aven, 프록시, 앱 하나에 약 1 GiB가 필요합니다")"
		elif [ "$_mk" -lt 1000000 ]; then pf warn memory "$_ml" "$(kib_to_gib "$_mk") GiB" "$(m "Enough to start; builds may run out of memory" "시작은 되지만 빌드 중 메모리가 모자랄 수 있습니다")"
		else pf ok memory "$_ml" "$(kib_to_gib "$_mk") GiB"; fi
	fi
	_dirs=/var/lib
	if command -v docker >/dev/null 2>&1; then
		_dr=$(docker info --format '{{.DockerRootDir}}' 2>/dev/null) || _dr=""
		[ -z "$_dr" ] || _dirs="$_dirs $_dr"
	fi
	_seen=""
	for _d in $_dirs; do
		[ -d "$_d" ] || continue
		_df=$(df -Pk "$_d" 2>/dev/null | awk 'NR == 2 { print $4, $6 }') || continue
		[ -n "$_df" ] || continue
		_free=${_df%% *} _mnt=${_df#* }
		case " $_seen " in *" $_mnt "*) continue ;; esac
		_seen="$_seen $_mnt"
		_dl=$(m Disk 디스크) _dt=$(m "$(kib_to_gib "$_free") GiB free on $_mnt" "${_mnt}: $(kib_to_gib "$_free") GiB 남음")
		if [ "$_free" -lt 2097152 ]; then pf fail disk "$_dl" "$_dt" "$(m "Images and builds need at least 2 GiB" "이미지와 빌드에 최소 2 GiB가 필요합니다")"
		elif [ "$_free" -lt 10485760 ]; then pf warn disk "$_dl" "$_dt" "$(m "10 GiB or more is comfortable" "10 GiB 이상이면 넉넉합니다")"
		else pf ok disk "$_dl" "$_dt"; fi
	done
	if [ "$NEED_DOCKER" -eq 1 ]; then
		pf info docker "Docker" "$(m "installed in a later step" "다음 단계에서 설치")"
	else
		_dv=$(docker version --format '{{.Server.Version}}' 2>/dev/null) || _dv=""
		case "$_dv" in
			"") pf warn docker "Docker" "$(m "version unknown" "버전을 알 수 없음")" ;;
			1[0-9].*|20.0*) pf warn docker "Docker" "$_dv" "$(m "Older than 20.10; Aven is not tested on it" "20.10보다 오래된 버전이라 Aven으로 테스트하지 않았습니다")" ;;
			*) pf ok docker "Docker" "$_dv" ;;
		esac
	fi
	echo
	[ "$PF_FAIL" -eq 1 ] || return 0
	if [ "$SKIP_CHECKS" -eq 1 ]; then
		warn "$(m "A check failed. Continuing because of --skip-checks." "점검 항목이 실패했지만 --skip-checks라서 계속합니다.")"
		return 0
	fi
	if tty_ok; then
		ui_select "$(m "A check failed. Continue anyway?" "실패한 점검 항목이 있습니다. 그래도 계속할까요?")" "$(m "aven-server is likely to stop right after it starts until this is fixed." "고치기 전에는 aven-server가 시작하자마자 멈출 가능성이 큽니다.")" 2 \
			"$(m "Continue anyway" "그래도 계속")" "$(m "No, exit and fix it first" "아니요, 끝내고 먼저 고치기")"
		ui_done "$(m "Failed check" "실패한 점검")" "$(nth "$SEL" "$(m "continue anyway" "계속")" "$(m exit 종료)")"
		[ "$SEL" -eq 1 ] && return 0
		say "$(m "Nothing was changed." "아무것도 바꾸지 않았습니다.")"
		exit 1
	fi
	die "$(m "a check failed (see above). Fix it, or pass --skip-checks to continue anyway" "점검 항목이 실패했습니다 (위 참고). 고치거나 --skip-checks로 그대로 진행하세요")"
}

# diagnose: grep the logs for known problems into DIAG
diagnose() {
	_src=$TMP/diag-src.txt
	: >"$_src"
	[ ! -f "$TMP/step.log" ] || tail -n 80 "$TMP/step.log" >>"$_src"
	[ ! -f "$TMP/docker.err" ] || cat "$TMP/docker.err" >>"$_src"
	printf '%s\n' "$1" >>"$_src"
	if [ "${ROLE:-main}" = region ]; then DIAG_UNIT=aven-agent; else DIAG_UNIT=aven-server; fi
	journalctl -u "$DIAG_UNIT" -n 120 --no-pager >>"$_src" 2>/dev/null || true
	if command -v docker >/dev/null 2>&1; then docker logs --tail 60 aven-proxy >>"$_src" 2>&1 || true; fi
	DIAG="" CAUSES=""
	hint() { # hint CODE TEXT FIX; CODE goes into the error report
		CAUSES="$CAUSES $1"
		DIAG="$DIAG$2$NL  -> $3$NL"
	}
	has() { grep -qiE "$1" "$_src"; }
	if has 'must be free|address already in use|bind: address'; then
		_who=""
		command -v ss >/dev/null 2>&1 && _who=$(port_user tcp 80)$(port_user tcp 443)
		hint port-in-use "$(m "Port 80 or 443 is taken${_who:+ ($_who)}." "80 또는 443 포트를 누가 쓰고 있습니다${_who:+ ($_who)}.")" \
			"$(m "Stop that program, or set AVEN_HTTP_PORT, AVEN_HTTPS_PORT and AVEN_PROXY_BIND=127.0.0.1 in $ENV_FILE, then: systemctl restart aven-server" "그 프로그램을 멈추거나 ${ENV_FILE}에 AVEN_HTTP_PORT, AVEN_HTTPS_PORT, AVEN_PROXY_BIND=127.0.0.1을 넣은 뒤: systemctl restart aven-server")"
	fi
	if has 'ADMIN_PASSWORD.*(must|at least)'; then
		hint admin-password "$(m "The admin password is missing or shorter than 8 characters." "admin 비밀번호가 없거나 8자보다 짧습니다.")" "$(m "Set AVEN_ADMIN_PASSWORD in $ENV_FILE, then: systemctl restart aven-server" "${ENV_FILE}의 AVEN_ADMIN_PASSWORD를 고친 뒤: systemctl restart aven-server")"
	fi
	if has 'docker\.sock.*permission denied|permission denied.*docker\.sock|cannot use its socket'; then
		hint docker-socket "$(m "Docker's socket refused this user." "Docker 소켓이 이 사용자를 거부했습니다.")" "$(m "Run the installer as root; check: ls -l /var/run/docker.sock" "root로 실행하세요. 확인: ls -l /var/run/docker.sock")"
	elif has 'cannot connect to the docker daemon|docker is not reachable|is the docker daemon running'; then
		hint docker-down "$(m "Docker is not running." "Docker가 실행 중이 아닙니다.")" "systemctl start docker; systemctl status docker"
	fi
	if has 'no space left on device'; then
		hint disk-full "$(m "The disk is full." "디스크가 가득 찼습니다.")" "$(m "df -h; 'docker system prune' removes stopped containers and unused images" "df -h; 'docker system prune'으로 멈춘 컨테이너와 안 쓰는 이미지를 지울 수 있습니다")"
	fi
	if has 'database is locked'; then
		hint db-locked "$(m "Another process holds the database." "다른 프로세스가 데이터베이스를 잡고 있습니다.")" "$(m "Check systemctl status aven-server and which process has $DATA/aven.db open" "systemctl status aven-server와 $DATA/aven.db 파일을 연 프로세스를 확인하세요")"
	fi
	if has 'toomanyrequests|pull rate limit'; then
		hint pull-limit "$(m "Docker Hub's pull limit was reached." "Docker Hub 다운로드 한도에 걸렸습니다.")" "$(m "Wait a few hours, or run 'docker login'" "몇 시간 기다리거나 'docker login'을 하세요")"
	elif has 'pull access denied|failed to resolve reference|registry-1\.docker\.io.*(timeout|refused)'; then
		hint image-pull "$(m "Docker could not pull the proxy image." "Docker가 프록시 이미지를 받지 못했습니다.")" "$(m "Check this server's internet access: docker pull caddy:2-alpine" "이 서버의 인터넷 연결을 확인하세요: docker pull caddy:2-alpine")"
	fi
	if has 'x509|certificate has expired|certificate is not yet valid|signed by unknown authority'; then
		hint tls "$(m "A TLS certificate check failed on this server." "이 서버에서 TLS 인증서 확인이 실패했습니다.")" "$(m "Check the clock (timedatectl) and the ca-certificates package" "시계(timedatectl)와 ca-certificates 패키지를 확인하세요")"
	fi
	if has 'could not resolve host|temporary failure in name resolution'; then
		hint dns "$(m "This server cannot resolve names." "이 서버가 이름을 해석하지 못합니다.")" "$(m "Check /etc/resolv.conf; then: curl -I https://github.com" "/etc/resolv.conf를 확인한 뒤: curl -I https://github.com")"
	fi
	if has 'status=203/EXEC|exec format error'; then
		hint exec-format "$(m "The binary does not run on this machine ($(uname -m))." "바이너리가 이 머신($(uname -m))에서 실행되지 않습니다.")" "$(m "Run the installer again; if it repeats, send the report" "다시 실행해 보고, 반복되면 보고서를 보내 주세요")"
	fi
	if has 'checksum mismatch'; then
		hint checksum "$(m "A download was corrupted or changed." "내려받은 파일이 손상되었거나 바뀌었습니다.")" "$(m "Run the installer again; if it repeats, send the report" "다시 실행해 보고, 반복되면 보고서를 보내 주세요")"
	fi
	if has 'HTTP 401|invalid (or expired )?join token|did not join'; then
		hint join-token "$(m "The join token was refused. Tokens are single-use and expire (1 hour by default)." "조인 토큰이 거부됐습니다. 토큰은 한 번만 쓸 수 있고 만료됩니다 (기본 1시간).")" \
			"$(m "Create a new one in Admin > Server nodes > Add node on the main server and run again with it" "메인 서버의 어드민 > 서버 노드 > 노드 추가에서 새 토큰을 만들어 다시 실행하세요")"
	fi
	if has 'master\.key.*(permission|invalid|decrypt|corrupt)'; then
		hint master-key "$(m "master.key cannot be used." "master.key를 쓸 수 없습니다.")" "$(m "Restore it from your backup; it must be readable by root only" "백업에서 복원하세요. root만 읽을 수 있어야 합니다")"
	fi
	if has '(acme|obtain).*(error|fail)'; then
		hint acme "$(m "Let's Encrypt did not issue a certificate." "Let's Encrypt가 인증서를 발급하지 않았습니다.")" "$(m "DNS must point at this server and ports 80 and 443 must be open from the internet; docker logs aven-proxy" "DNS가 이 서버를 가리키고 80, 443 포트가 인터넷에서 열려 있어야 합니다. docker logs aven-proxy")"
	fi
	[ -n "$DIAG" ] || DIAG="$(m "No known cause was found in the logs." "로그에서 알려진 원인을 찾지 못했습니다.")$NL  -> journalctl -u $DIAG_UNIT -n 100 --no-pager$NL"
}

# Build the portable report from fixed fields, never from command output or logs.
# report_os: a known distribution ID with its numeric VERSION_ID, "other" or "unknown"
report_os() {
	[ -r /etc/os-release ] || { printf unknown; return; }
	_oid=$(. /etc/os-release && printf '%s' "${ID:-}")
	_over=$(. /etc/os-release && printf '%s' "${VERSION_ID:-}")
	case "$_oid" in
		ubuntu|debian|raspbian|fedora|centos|rhel|rocky|almalinux|ol|amzn|opensuse-leap|opensuse-tumbleweed|sles|arch|alpine) ;;
		*) printf other; return ;;
	esac
	if printf '%s\n' "$_over" | LC_ALL=C grep -xEq '[0-9]{1,4}(\.[0-9]{1,4}){0,2}'; then
		printf '%s %s' "$_oid" "$_over"
	else
		printf '%s' "$_oid"
	fi
}

# Use only a standard numeric version or an explicit placeholder.
# report_aven_version is report_version for the Aven release: it also keeps a bounded SemVer pre-release
# suffix (v0.5.0-rc.1), so failures of different release candidates can be told apart.
report_aven_version() {
	case "$1" in
		''|*[!v0-9a-z.-]*) printf unknown; return ;;
	esac
	if [ "${#1}" -le 40 ] && printf '%s\n' "$1" | LC_ALL=C grep -xEq 'v?[0-9]{1,6}(\.[0-9]{1,6}){1,3}(-[0-9a-z]{1,10}(\.[0-9a-z]{1,10}){0,3})?'; then
		printf '%s' "$1"
	else
		printf unknown
	fi
}

report_version() {
	case "$1" in
		''|*[!v0-9.]*) printf unknown; return ;;
	esac
	if [ "${#1}" -le 32 ] && printf '%s\n' "$1" | LC_ALL=C grep -xEq 'v?[0-9]{1,6}(\.[0-9]{1,6}){1,3}'; then
		printf '%s' "$1"
	else
		printf unknown
	fi
}

# redact: remove control characters, known values (secrets, host names and every setting in the env
# files) and anything that looks like a key, token, e-mail address, IP address or host name from stdin.
redact() {
	_known=$(
		{
			printf '%s\n' "${ADMIN_PASSWORD:-}" "${JOIN_TOKEN:-}" "${GITHUB_TOKEN:-}" "${ACME_EMAIL:-}" "${PUBLIC_URL:-}" \
				"${BASE_DOMAIN:-}" "${SERVER:-}" "${PRIVATE_ADDR:-}" "$(hostname 2>/dev/null || true)" "$(hostname -f 2>/dev/null || true)"
			sed -n 's/^[A-Za-z_][A-Za-z0-9_]*=//p' "$ENV_FILE" "$AGENT_ENV" "$SAVED_AGENT_ENV" 2>/dev/null || true
		} | sed "s/^[\"']//; s/[\"']$//" | sed -n 'p; s#^[A-Za-z][A-Za-z0-9+.-]*://\([^/:@]*\).*#\1#p'
	)
	LC_ALL=C tr -d '\000-\010\013-\037\177' | REDACT_KNOWN=$_known awk '
		BEGIN { n = split(ENVIRON["REDACT_KNOWN"], known, "\n") }
		{
			for (i = 1; i <= n; i++) {
				# short values (ports, on/off) would wipe out ordinary words; paths are kept
				if (length(known[i]) < 6 || known[i] == "localhost" || substr(known[i], 1, 1) == "/") continue
				while ((p = index($0, known[i])) > 0)
					$0 = substr($0, 1, p - 1) "[redacted]" substr($0, p + length(known[i]))
			}
			print
		}' | LC_ALL=C sed -E \
		-e 's#(://)[^/@[:space:]]+@#\1[redacted]@#g' \
		-e 's/(Bearer|Basic) [A-Za-z0-9._~+/=-]+/\1 [redacted]/Ig' \
		-e 's/((password|passwd|secret|token|api[_-]?key|private[_-]?key|authorization|cookie|credential)[A-Za-z0-9_-]*["'"'"']?[[:space:]]*[=:][[:space:]]*)[^[:space:],;]+/\1[redacted]/Ig' \
		-e 's/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/[email]/g' \
		-e 's/[A-Za-z0-9+_=-]{32,}/[redacted]/g' \
		-e 's/([0-9]{1,3}\.){3}[0-9]{1,3}/[ip]/g' \
		-e 's/([0-9A-Fa-f]{1,4}:){3,7}[0-9A-Fa-f]{1,4}/[ip]/g' \
		-e 's/([0-9A-Fa-f]{1,4}:)+:([0-9A-Fa-f]{1,4}:?)*/[ip]/g' \
		-e 's/(docker|github|githubusercontent|letsencrypt|turin|ghcr)\.(io|com|org|my)/\1#AVENDOT#\2/g' \
		-e 's/\.(tar\.gz|tar\.xz|tar\.zst)/#AVENDOT#\1/g' \
		-e 's/[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+\.[A-Za-z]{2,}([^A-Za-z0-9.#-]|$)/[host]\2/g' \
		-e 's/#AVENDOT#/./g' \
		-e 's#/home/[^/[:space:]]+#/home/[user]#g'
}

# report_log: the last lines of the failed step, docker info and the service journal (without host names)
report_log() {
	if [ -s "$TMP/step.log" ]; then
		echo "## step output"
		tail -n 40 "$TMP/step.log"
	fi
	if [ -s "$TMP/docker.err" ]; then
		echo "## docker info"
		tail -n 20 "$TMP/docker.err"
	fi
	if command -v journalctl >/dev/null 2>&1; then
		echo "## journalctl -u $DIAG_UNIT"
		journalctl -u "$DIAG_UNIT" -n 60 --no-pager -o cat 2>/dev/null || true
	fi
}

write_report() { # write_report FILE MSG
	case "${ROLE:-}" in main|region) _rr=$ROLE ;; *) _rr=unknown ;; esac
	case "${STAGE:-}" in
		'uninstalling') _rs=uninstall ;;
		'installing Docker') _rs=docker-install ;;
		'downloading install-agent.sh from the main server') _rs=agent-download ;;
		'installing aven-agent') _rs=agent-install ;;
		'downloading '*) _rs=release-download ;;
		'stopping aven-server and backing up the database') _rs=backup ;;
		'installing files') _rs=files ;;
		'installing Railpack') _rs=railpack-install ;;
		'writing '*) _rs=config ;;
		'starting aven-server') _rs=server-start ;;
		*) _rs=unknown ;;
	esac
	case "${ARCH:-}" in amd64|arm64) _ra=$ARCH ;; *) _ra=unknown ;; esac
	_rv=$(report_aven_version "${VERSION:-}") || return 1
	_rd=$(report_version "$(docker version --format '{{.Server.Version}}' 2>/dev/null || true)") || return 1
	if [ "${UPGRADE:-0}" -eq 1 ] || [ "${ENROLLED:-0}" -eq 1 ]; then _ri=upgrade; else _ri=first; fi
	_rc=${CHECKS# }
	_rx=${CAUSES# }
	_re=$(printf '%s\n' "$2" | redact | tr '\n' ' ' | cut -c1-500)
	(umask 077 && {
		printf 'aven install report\nversion: %s\nrole: %s\nstep: %s\narch: %s\ndocker: %s\ninstall: %s\nos: %s\nchecks: %s\ncause: %s\n' \
			"$_rv" "$_rr" "$_rs" "$_ra" "$_rd" "$_ri" "$(report_os)" "${_rc:-not-run}" "${_rx:-none}"
		printf 'error: %s\nlog:\n' "$_re"
		report_log | redact | cut -c1-400 | head -c 32000
	} >"$1")
}

send_report() {
	case "$REPORT_URL" in
		http://localhost[:/]*|http://127.0.0.1[:/]*) _proto='=http,https' ;;
		*) _proto='=https' ;;
	esac
	# The receiver answers 201 with the report ID (a lowercase ULID) as the only line. Anything else, such as a
	# proxy or fallback page with 200, means the report was not stored.
	_code=$(curl --proto "$_proto" --tlsv1.2 -sS --max-time 20 -H 'Content-Type: text/plain; charset=utf-8' \
		-o "$TMP/report.res" -w '%{http_code}' --data-binary "@$1" "$REPORT_URL" 2>"$TMP/report.err") || return 1
	[ "$_code" = 201 ] || return 1
	_rid=$(tr -d '\r\n' <"$TMP/report.res")
	printf '%s' "$_rid" | LC_ALL=C grep -Eqx '[0-9a-z]{26}' || return 1
	printf '%s' "$_rid"
}

# on_failure MSG
on_failure() {
	diagnose "$1"
	echo
	say "$(m "What went wrong" "실패 원인")"
	printf '%s' "$DIAG" | while IFS= read -r _l; do
		[ -n "$_l" ] || continue
		case "$_l" in "  -> "*) detail "  ${_l#  -> }" ;; *) detail "$_l" ;; esac
	done
	[ "$FANCY" -ne 1 ] || echo

	_rf=$TMP/report.txt
	if ! write_report "$_rf" "$1"; then
		warn "$(m "The diagnostic summary could not be prepared; nothing was saved or sent." "진단 요약을 만들지 못했습니다. 저장하거나 보내지 않았습니다.")"
		return 1
	fi
	_saved=$(mktemp /var/log/aven-install-XXXXXXXX.log 2>/dev/null) || _saved=""
	if [ -n "$_saved" ] && ! cat "$_rf" >"$_saved"; then
		rm -f -- "$_saved"
		_saved=""
	fi

	_send=$REPORT
	if [ "$_send" = ask ]; then
		if tty_ok; then
			_hint=$(m "It has standard version numbers, the role, the failed step, CPU architecture, Linux distribution, the server check results, the causes found above, the error and the last lines of the logs. Passwords, tokens, keys, e-mail and IP addresses and host names are replaced with [redacted], [email], [ip] or [host]; choose 'Show the report first' to check." "표준 버전 번호, 역할, 실패 단계, CPU 아키텍처, 리눅스 배포판, 서버 점검 결과, 위에서 찾은 원인, 오류 메시지와 로그 마지막 부분이 들어갑니다. 비밀번호, 토큰, 키, 이메일과 IP 주소, 호스트 이름은 [redacted], [email], [ip], [host]로 바꿉니다. '보고서 먼저 보기'로 확인할 수 있습니다.")
			[ -z "$_saved" ] || _hint="$_hint $(m "Saved copy:" "저장된 사본:") $_saved"
			while :; do
				ui_select "$(m "Send this error report to the Aven developers?" "이 오류 보고서를 Aven 개발자에게 보낼까요?")" "$_hint" 2 \
					"$(m "Yes, send it" "네, 보내기")" "$(m "No, don't send it" "아니요, 보내지 않기")" "$(m "Show the report first" "보고서 먼저 보기")"
				[ "$SEL" -eq 3 ] || break
				{ echo; cat "$_rf"; echo; } >/dev/tty
			done
			if [ "$SEL" -eq 1 ]; then _send=yes; else _send=no; fi
			ui_done "$(m "Error report" "오류 보고서")" "$(nth "$SEL" "$(m send 보냄)" "$(m "not sent" "보내지 않음")")"
		else
			_send=no
		fi
	fi
	if [ "$_send" = yes ]; then
		if _id=$(send_report "$_rf"); then
			say "$(m "Report sent. ID: $_id" "보고서를 보냈습니다. ID: $_id")"
			detail "$(m "Mention this ID if you open an issue: https://github.com/$REPO/issues/new" "이슈를 열 때 이 ID를 적어 주세요: https://github.com/$REPO/issues/new")"
		else
			warn "$(m "The report could not be sent" "보고서를 보내지 못했습니다")."
			[ -z "$_saved" ] || detail "$(m "The summary is saved at $_saved. Keep it private unless you choose to share it with the maintainers." "요약은 $_saved 에 저장했습니다. 관리자와 공유하기로 결정하기 전에는 비공개로 보관하세요.")"
		fi
	elif [ -n "$_saved" ]; then
		detail "$(m "Report saved to $_saved (not sent). Run with --report to send one." "보고서를 ${_saved}에 저장했습니다 (보내지 않음). 보내려면 --report로 실행하세요.")"
	fi
}

# ask for the language

if tty_ok && [ "$LANG_GIVEN" -eq 0 ]; then
	if [ "$UI_LANG" = ko ]; then def=2; else def=1; fi
	echo >/dev/tty
	ui_select "Language / 언어" "" "$def" "English" "한국어"
	UI_LANG=$(nth "$SEL" en ko)
	set_keys
	ui_done "Language / 언어" "$(nth "$SEL" English 한국어)"
fi

# ---- uninstall ----

[ "$PURGE" -eq 0 ] || [ "$UNINSTALL" -eq 1 ] || die "$(m "--purge only goes with --uninstall" "--purge는 --uninstall과 함께만 씁니다")"
# Never traverse aliases or parent symlinks when deleting installer-owned files.
physical_dir() (
	case "$1" in /*) ;; *) return 1 ;; esac
	[ -d "$1" ] && cd -P -- "$1" && [ "$(pwd -P)" = "$1" ]
)

remove_owned_files() {
	_owned_dir=$1
	shift
	physical_dir "$_owned_dir" || return 0
	for _owned_name do
		_owned_file=$_owned_dir/$_owned_name
		[ -f "$_owned_file" ] || [ -L "$_owned_file" ] || continue
		rm -f -- "$_owned_file"
	done
}

DOWNLOADS="aven-agent-linux-amd64 aven-agent-linux-arm64
aven-linux-amd64 aven-linux-arm64 aven-darwin-amd64 aven-darwin-arm64
aven-windows-amd64.exe aven-windows-arm64.exe"
remove_downloads() {
	remove_owned_files "$1" $DOWNLOADS
	# Only the installer default can be removed; a custom directory might belong to another service.
	[ "$1" != /usr/local/lib/aven ] || ! physical_dir "$1" || rmdir -- "$1" 2>/dev/null || true
}

can_purge_data() {
	[ "$1" = /var/lib/aven ] && physical_dir "$1" && [ -f "$1/aven.db" ] && [ ! -L "$1/aven.db" ] && ! has_keel_db "$1"
}

purge_data() {
	[ -e "$1" ] || return 0
	if can_purge_data "$1"; then
		rm -rf --one-file-system -- "$1"
	elif [ "$1" = /var/lib/aven ] && has_keel_db "$1"; then
		warn "$(m "Leaving $1 in place. Back up and migrate the Keel database before removing this directory." "$1 경로는 남깁니다. Keel 데이터베이스를 백업하고 이전한 뒤 이 디렉터리를 제거하세요.")"
	else
		warn "$(m "Leaving $1 in place: it is not a verified default Aven data directory." "검증된 Aven 기본 데이터 경로가 아니므로 $1 을 남겨 둡니다.")"
	fi
}
if [ "$UNINSTALL" -eq 1 ]; then
	[ "$HAVE_SERVER$AGENT" != 00 ] || die "$(m "neither aven-server nor aven-agent is installed here" "이 머신에는 aven-server도 aven-agent도 설치돼 있지 않습니다")"
	if command -v docker >/dev/null 2>&1; then
		if [ "$HAVE_SERVER" -eq 1 ]; then check_docker_ownership -a
		elif docker info >/dev/null 2>&1; then check_docker_ownership; fi
	fi
	[ "$YES" -eq 1 ] || tty_ok || die "$(m "uninstalling without a terminal needs --yes" "터미널 없이 제거하려면 --yes가 필요합니다")"
	ROLE=main
	[ "$HAVE_SERVER" -eq 1 ] || ROLE=region

	if tty_ok || [ "$FANCY" -eq 1 ]; then
		echo
		{
			_kr=$(m Remove 제거) _kd=$(m DELETE 삭제) _kk=$(m Keep 유지)
			echo "*$(m "Uninstall Aven from $(uname -n)" "Aven 제거 ($(uname -n))")"
			echo
			if [ "$HAVE_SERVER" -eq 1 ]; then
				printf '%s%s%s\n' "$_kr" "$TAB" "$(m "aven-server service, binaries, $LIB_DIR" "aven-server 서비스, 바이너리, $LIB_DIR")"
				printf '%s%s%s\n' "$_kr" "$TAB" "$(m "the aven-proxy container" "aven-proxy 컨테이너")"
			fi
			[ "$AGENT" -eq 1 ] && printf '%s%s%s\n' "$_kr" "$TAB" "$(m "aven-agent, its credentials (the node must join again)" "aven-agent와 인증 정보 (노드는 다시 조인해야 함)")"
			if [ "$PURGE" -eq 1 ]; then
				[ "$HAVE_SERVER" -eq 1 ] && printf '%s%s%s\n' "$_kd" "$TAB" "$(m "Aven settings in $CONF_DIR and verified default data (custom data is kept)" "$CONF_DIR 의 Aven 설정과 검증된 기본 데이터 (사용자 지정 데이터는 유지)")"
				[ "$HAVE_SERVER" -eq 1 ] && printf '%s%s%s\n' "$_kd" "$TAB" "$(m "proxy volumes (certificates) and the aven network" "프록시 볼륨(인증서)과 aven 네트워크")"
			elif [ "$HAVE_SERVER" -eq 1 ]; then
				printf '%s%s%s\n' "$_kk" "$TAB" "$(m "$CONF_DIR and $DATA" "$CONF_DIR, $DATA")"
			fi
			printf '%s%s%s\n' "$_kk" "$TAB" "$(m "your apps' containers and volumes, Docker, Railpack" "앱 컨테이너와 볼륨, Docker, Railpack")"
		} | box
		echo
	fi
	if tty_ok; then
		ui_select "$(m "Uninstall now?" "지금 제거할까요?")" "" 2 "$(m "Yes, uninstall" "네, 제거")" "$(m "No, exit without changes" "아니요, 바꾸지 않고 종료")"
		if [ "$SEL" -ne 1 ]; then say "$(m "Nothing was changed." "아무것도 바꾸지 않았습니다.")"; exit 0; fi
		if [ "$PURGE" -eq 1 ] && [ "$HAVE_SERVER" -eq 1 ]; then
			UI_ERR=""
			ui_input _confirm "$(m "Type delete to also purge Aven settings and eligible data" "Aven 설정과 삭제 가능한 데이터도 지우려면 delete를 입력하세요")" "$(m "$DATA holds the database and master.key. Without a copy they cannot be restored." "${DATA}에는 데이터베이스와 master.key가 있습니다. 사본이 없으면 되살릴 수 없습니다.")" "" "$(m "Enter alone cancels" "그냥 Enter면 취소")"
			if [ "$_confirm" != delete ]; then say "$(m "Nothing was changed." "아무것도 바꾸지 않았습니다.")"; exit 0; fi
			ui_done "$(m Data 데이터)" "$(m "will be deleted" "삭제 예정")"
		fi
	fi

	STAGE="uninstalling"
	if [ "$HAVE_SERVER" -eq 1 ]; then
		systemctl disable --now aven-server >/dev/null 2>&1 || true
		if command -v docker >/dev/null 2>&1; then
			docker rm -f aven-proxy >/dev/null 2>&1 || true
		fi
		rm -f "$UNIT" "$BIN_DIR/aven-server" "$BIN_DIR/aven-server.prev" "$BIN_DIR/aven-server.new" "$BIN_DIR/aven" "$BIN_DIR/aven.new"
		remove_downloads "$LIB_DIR"
		say "$(m "Removed aven-server" "aven-server를 제거했습니다")"
		detail "$(m "unit, $BIN_DIR/aven-server, $BIN_DIR/aven, $LIB_DIR, the aven-proxy container" "unit, $BIN_DIR/aven-server, $BIN_DIR/aven, $LIB_DIR, aven-proxy 컨테이너")"
	fi
	if [ "$AGENT" -eq 1 ]; then
		systemctl disable --now aven-agent >/dev/null 2>&1 || true
		if [ "$HAVE_SERVER" -eq 0 ] && command -v docker >/dev/null 2>&1; then
			docker rm -f aven-proxy >/dev/null 2>&1 || true
		fi
		rm -f "$AGENT_UNIT" "$BIN_DIR/aven-agent"
		remove_owned_files "$AGENT_CONF_DIR" agent.env ca.pem
		remove_owned_files "$AGENT_DATA_DIR" credentials.json
		for _agent_dir in "$AGENT_CONF_DIR" "$AGENT_DATA_DIR"; do
			! physical_dir "$_agent_dir" || rmdir -- "$_agent_dir" 2>/dev/null || true
		done
		say "$(m "Removed aven-agent" "aven-agent를 제거했습니다")"
		detail "aven-agent.service, $BIN_DIR/aven-agent, $AGENT_CONF_DIR, $AGENT_DATA_DIR"
	fi
	systemctl daemon-reload
	if [ "$PURGE" -eq 1 ] && [ "$HAVE_SERVER" -eq 1 ]; then
		remove_owned_files "$CONF_DIR" "${ENV_FILE##*/}" aven.env.example
		! physical_dir "$CONF_DIR" || rmdir -- "$CONF_DIR" 2>/dev/null || true
		purge_data "$DATA"
		if command -v docker >/dev/null 2>&1; then
			docker volume rm aven-caddy-data aven-caddy-config aven-proxy-wake >/dev/null 2>&1 || true
			docker network rm aven >/dev/null 2>&1 || true
		fi
		say "$(m "Purged eligible Aven settings, data and proxy volumes" "삭제 가능한 Aven 설정, 데이터와 프록시 볼륨을 지웠습니다")"
	elif [ "$HAVE_SERVER" -eq 1 ]; then
		detail "$(m "Kept $CONF_DIR and $DATA." "${CONF_DIR}와 ${DATA}는 남겼습니다.")"
	fi
	STAGE=""
	detail "$(m "Your apps' containers and volumes were not touched" "앱 컨테이너와 볼륨은 건드리지 않았습니다"): docker ps -a --filter label=aven.managed=true"
	exit 0
fi

if tty_ok || [ "$FANCY" -eq 1 ]; then
	if [ "$UPGRADE" -eq 1 ]; then mode="$(m upgrade 업그레이드) ($ENV_FILE)"
	elif [ "$KEEL_AGENT" -eq 1 ]; then mode="$(m "keel-agent found, moves to aven-agent" "keel-agent 있음, aven-agent로 이전") ($SAVED_AGENT_ENV)"
	elif [ "$AGENT" -eq 1 ]; then mode="$(m "aven-agent found" "aven-agent 있음") ($AGENT_ENV)"
	else mode=$(m "first install" "첫 설치"); fi
	echo
	if [ -n "$LOGO" ] && [ "$FANCY" -eq 1 ]; then
		printf '%s\n' "$LOGO" | while IFS= read -r _l; do printf '  %s%s%s\n' "$ACC" "$_l" "$RST"; done
		echo
	fi
	box <<EOF
*$(m "Welcome to the Aven installer" "Aven 설치를 시작합니다")

$(m "Self-hosted deploys on your own servers." "내 서버에서 쓰는 배포 플랫폼")

$(m Server 서버)${TAB}$(uname -n) ($ARCH)
$(m Mode 모드)${TAB}$mode
EOF
	if tty_ok && [ "$UPGRADE" -eq 0 ]; then
		printf ' %s%s%s\n\n' "$DIM" "$(m "A few questions first. Nothing changes until you confirm." "먼저 몇 가지를 묻습니다. 확인하기 전에는 아무것도 바뀌지 않습니다.")" "$RST" >/dev/tty
	fi
fi

if [ -z "$ROLE" ]; then
	if [ "$AGENT" -eq 1 ]; then def=2; else def=1; fi
	ui_select "$(m "What is this server?" "이 서버의 역할은?")" "$(m "Install the main server first. Every other server joins it as a region server." "메인 서버를 먼저 설치하세요. 다른 서버는 모두 리전 서버로 여기에 붙습니다.")" "$def" \
		"$(m "Main server: runs the dashboard and the API" "메인 서버: 대시보드와 API 실행")" \
		"$(m "Region server: joins an existing main server as a node" "리전 서버: 기존 메인 서버에 노드로 연결")"
	ROLE=$(nth "$SEL" main region)
	ui_done "$(m "Server role" "서버 역할")" "$(nth "$SEL" "$(m "main server (aven-server)" "메인 서버 (aven-server)")" "$(m "region server (aven-agent)" "리전 서버 (aven-agent)")")"
fi
# The main server role cannot take over a running keel-agent.
if [ "$KEEL_AGENT" -eq 1 ] && [ "$ROLE" = main ]; then check_old_unit keel-agent aven-agent; fi

ENROLLED=0
if [ "$ROLE" = region ]; then
	[ -s "$SAVED_AGENT_CRED" ] && ENROLLED=1
	saved=$(agent_get AVEN_SERVER_URL)
	if [ -z "$SERVER" ] && tty_ok; then
		while :; do
			ui_input SERVER "$(m "Main server URL" "메인 서버 URL")" "$(m "The address of the Aven dashboard this server joins." "이 서버가 붙을 Aven 대시보드 주소입니다.")" "$saved" "$(m "e.g. aven.example.com" "예: aven.example.com")"
			case "$SERVER" in ""|*://*) ;; *) SERVER="https://$SERVER" ;; esac
			SERVER=${SERVER%/}
			p=$(server_problem "$SERVER")
			if [ -n "$p" ]; then UI_ERR=$(m "The URL $p." "URL: $p"); continue; fi
			fetch_agent_script "$SERVER" && break
			UI_ERR=$(m "No Aven server answered at $SERVER/install-agent.sh." "$SERVER/install-agent.sh 에서 Aven 서버가 응답하지 않았습니다.")
		done
		ui_done "$(m "Main server" "메인 서버")" "$SERVER"
	fi
	[ -n "$SERVER" ] || SERVER=$saved
	[ -n "$SERVER" ] || die "$(m "--server is required for a region server (the main server's https:// URL)" "리전 서버에는 --server가 필요합니다 (메인 서버의 https:// URL)")"
	SERVER=${SERVER%/}
	p=$(server_problem "$SERVER")
	[ -z "$p" ] || die "$(m "--server $p" "--server: $p")"
	if [ "$ENROLLED" -eq 1 ] && [ -n "$saved" ] && [ "$SERVER" != "$saved" ]; then
		die "$(m "this node already joined $saved. To join $SERVER instead, run its install-agent.sh with --reenroll and a new token" "이 노드는 이미 ${saved}에 붙어 있습니다. ${SERVER}에 붙으려면 그 서버의 install-agent.sh를 --reenroll과 새 토큰으로 실행하세요")"
	fi

	if [ "$ENROLLED" -eq 1 ]; then
		JOIN_TOKEN="" # the saved credentials are used; install-agent.sh ignores a token
	elif [ -z "$JOIN_TOKEN" ] && tty_ok; then
		while :; do
			ui_input JOIN_TOKEN "$(m "Join token" "조인 토큰")" "$(m "Admin > Server nodes > Add node on the main server. Single use." "메인 서버의 어드민 > 서버 노드 > 노드 추가. 한 번만 쓸 수 있습니다.")" "" "$(m "Paste the token" "토큰을 붙여 넣으세요")" secret
			p=$(token_problem "$JOIN_TOKEN")
			[ -z "$p" ] && break
			UI_ERR="$p"
		done
		ui_done "$(m "Join token" "조인 토큰")" "$(m "set (hidden)" "입력함 (숨김)")"
	fi
	if [ "$ENROLLED" -eq 0 ]; then
		p=$(token_problem "$JOIN_TOKEN")
		[ -z "$p" ] || die "${p%%.*}. $(m "Pass --token" "--token을 주세요")"
	fi

	if [ -z "$PRIVATE_ADDR" ] && [ -z "$(agent_get AVEN_PRIVATE_ADDRESS)" ] && tty_ok; then
		ts=$(tailscale ip -4 2>/dev/null | head -n1) || ts=""
		if [ -n "$ts" ]; then f=$(m "Tailscale: $ts. Enter to skip" "Tailscale: $ts. 건너뛰려면 Enter"); else f=$(m "e.g. 100.64.0.2, or Enter to skip" "예: 100.64.0.2, 건너뛰려면 Enter"); fi
		while :; do
			ui_input PRIVATE_ADDR "$(m "Private address of this server" "이 서버의 사설 주소")" "$(m "Tailscale or WireGuard IP, so services on other nodes can reach this one. Optional." "다른 노드의 서비스가 이 서버에 닿도록 쓰는 Tailscale 또는 WireGuard IP. 선택 사항.")" "" "$f"
			p=$(address_problem "$PRIVATE_ADDR")
			[ -z "$p" ] && break
			UI_ERR=$(m "The address $p." "주소: $p")
		done
		ui_done "$(m "Private address" "사설 주소")" "${PRIVATE_ADDR:-$(m "none (add AVEN_PRIVATE_ADDRESS to $AGENT_ENV later)" "없음 (나중에 ${AGENT_ENV}에 AVEN_PRIVATE_ADDRESS 추가)")}"
	fi
	p=$(address_problem "$PRIVATE_ADDR")
	[ -z "$p" ] || die "$(m "--private-address $p" "--private-address: $p")"
fi

# docker info fails for a stopped daemon and for a socket this user cannot open. Say which.
docker_info_fails() {
	_err=$(head -n 4 "$TMP/docker.err" 2>/dev/null | tr '\n' ' ')
	case "$_err" in
		*[Pp]ermission\ denied*)
			die "$(m "Docker is installed but this user cannot use its socket. The installer and aven-server run as root." "Docker는 설치돼 있지만 이 사용자는 소켓에 접근할 수 없습니다. 설치 스크립트와 aven-server는 root로 실행됩니다.") docker info: $_err" ;;
	esac
	die "$(m "Docker is installed but not running (systemctl start docker)." "Docker가 설치돼 있지만 실행 중이 아닙니다 (systemctl start docker).") docker info: ${_err:-no output}"
}

NEED_DOCKER=0
if ! command -v docker >/dev/null 2>&1; then
	if [ "$INSTALL_DOCKER" -eq 0 ] && tty_ok; then
		ui_select "$(m "Docker is not installed. Install it?" "Docker가 없습니다. 설치할까요?")" "$(m "Aven runs every service in a Docker container." "Aven은 모든 서비스를 Docker 컨테이너로 실행합니다.")" 1 \
			"$(m "Yes, install it with get.docker.com" "네, get.docker.com으로 설치")" "$(m "No, exit" "아니요, 종료")"
		[ "$SEL" -eq 1 ] && INSTALL_DOCKER=1
		ui_done "Docker" "$(nth "$SEL" "$(m "install with get.docker.com" "get.docker.com으로 설치")" "$(m "not installed" "설치 안 함")")"
	fi
	[ "$INSTALL_DOCKER" -eq 1 ] || die "$(m "Docker is required. Install it first (curl -fsSL https://get.docker.com | sh) or pass --install-docker" "Docker가 필요합니다. 먼저 설치하거나 (curl -fsSL https://get.docker.com | sh) --install-docker를 주세요")"
	NEED_DOCKER=1
else
	docker info >/dev/null 2>"$TMP/docker.err" || docker_info_fails
	check_docker_ownership
fi

# Rough percent for get.docker.com. It echoes its commands (set -x); the 8th is the actual install,
# so from there count what dpkg has finished.
DPKG0=0
docker_progress() {
	_dc=$(grep -c '^+ ' "$TMP/step.log" 2>/dev/null) || _dc=0
	if [ "$_dc" -lt 8 ]; then echo $((_dc * 5)); return; fi
	_dd=$(grep -c ' status installed ' /var/log/dpkg.log 2>/dev/null) || _dd=0
	_dd=$((_dd - DPKG0))
	[ "$_dd" -ge 0 ] || _dd=0
	echo $((40 + _dd * 55 / 12))
}
install_docker() {
	DPKG0=$(grep -c ' status installed ' /var/log/dpkg.log 2>/dev/null) || DPKG0=0
	progress_run "$(m "Installing Docker" "Docker 설치 중")" "$(m "Installed Docker" "Docker를 설치했습니다")" docker_progress \
		sh -c 'curl -fsSL https://get.docker.com | sh' || die "$(m "Docker installation failed" "Docker 설치에 실패했습니다")"
	systemctl enable --now docker >/dev/null 2>&1 || systemctl enable --now docker
	docker info >/dev/null 2>"$TMP/docker.err" || docker_info_fails
	check_docker_ownership
}

# ---- region server: aven-agent from the main server ----

if [ "$ROLE" = region ]; then
	! tty_ok || TIGHT=1
	[ "$ENROLLED" -eq 1 ] || preflight region
	if tty_ok; then
		if [ "$ENROLLED" -eq 1 ]; then a_line=$(m "upgrade, keep the saved credentials" "업그레이드, 저장된 인증 정보 유지"); else a_line=$(m "install and join with the token" "설치하고 토큰으로 조인"); fi
		if [ "$NEED_DOCKER" -eq 1 ]; then d_line=$(m "install with get.docker.com" "get.docker.com으로 설치"); else d_line=$(m installed "설치돼 있음"); fi
		pa_line=${PRIVATE_ADDR:-$(agent_get AVEN_PRIVATE_ADDRESS)}
		box >/dev/tty <<EOF
*$(m "Ready to set up a region server" "리전 서버 설정 준비 완료")

$(m "Main server" "메인 서버")${TAB}$SERVER
aven-agent${TAB}$a_line
$(m "Private address" "사설 주소")${TAB}${pa_line:-$(m none 없음)}
Docker${TAB}$d_line
$(m Settings 설정)${TAB}$AGENT_ENV
EOF
		echo >/dev/tty
		ui_select "$(m "Set up now?" "지금 설정할까요?")" "" 1 "$(m "Yes, set it up" "네, 설정")" "$(m "No, exit without changes" "아니요, 바꾸지 않고 종료")"
		if [ "$SEL" -ne 1 ]; then
			say "$(m "Nothing was changed." "아무것도 바꾸지 않았습니다.")"
			exit 0
		fi
		TIGHT=1
	fi
	T0=$(date +%s)
	PHASES=1
	[ "$NEED_DOCKER" -eq 0 ] || PHASES=2
	STAGE="installing Docker"
	if [ "$NEED_DOCKER" -eq 1 ]; then phase "$(m "Install Docker" "Docker 설치")"; install_docker; fi
	phase "$(m "Join $SERVER" "${SERVER}에 조인")"
	STAGE="downloading install-agent.sh from the main server"
	[ -s "$TMP/install-agent.sh" ] ||
		spin "$(m "Contacting $SERVER" "${SERVER}에 연결 중")" "$(m "Reached $SERVER" "${SERVER}에 연결했습니다")" fetch_agent_script "$SERVER" ||
		die "$(m "could not download $SERVER/install-agent.sh (is this the main server's dashboard URL?)" "$SERVER/install-agent.sh 파일을 받지 못했습니다 (메인 서버의 대시보드 URL이 맞나요?)")"
	if [ "$KEEL_AGENT" -eq 1 ] && ! grep -q 'keel-agent.service to aven-agent.service' "$TMP/install-agent.sh"; then
		die "$(m "The main server at $SERVER cannot move keel-agent.service to aven-agent.service yet. Upgrade the main server, then rerun this installer. Nothing was changed on this node." "$SERVER 메인 서버는 아직 keel-agent.service를 aven-agent.service로 옮기지 못합니다. 메인 서버를 먼저 업그레이드하고 이 설치 스크립트를 다시 실행하세요. 이 노드는 바뀌지 않았습니다.")"
	fi
	set -- --server "$SERVER"
	[ -z "$PRIVATE_ADDR" ] || set -- "$@" --env "AVEN_PRIVATE_ADDRESS=$PRIVATE_ADDR"
	# the token goes through the environment, never on a command line
	if [ -n "$JOIN_TOKEN" ]; then
		export AVEN_JOIN_TOKEN="$JOIN_TOKEN"
	else
		unset AVEN_JOIN_TOKEN
	fi
	STAGE="installing aven-agent"
	spin "$(m "Installing aven-agent" "aven-agent 설치 중")" "$(m "aven-agent is running" "aven-agent 실행 중")" sh "$TMP/install-agent.sh" "$@" ||
		die "$(m "aven-agent setup failed; see: journalctl -u aven-agent" "aven-agent 설정에 실패했습니다. 확인: journalctl -u aven-agent")"
	STAGE=""
	JOIN_TOKEN=""
	unset AVEN_JOIN_TOKEN
	if [ "$KEEL_AGENT" -eq 1 ]; then h="*$(m "keel-agent moved to aven-agent" "keel-agent를 aven-agent로 옮겼습니다")"
	elif [ "$ENROLLED" -eq 1 ]; then h="*$(m "aven-agent is upgraded" "aven-agent를 업그레이드했습니다")"
	else h="*$(m "This server joined $SERVER" "이 서버가 ${SERVER}에 붙었습니다")"; fi
	finished
	echo
	box <<EOF
$h

$(m Node 노드)${TAB}$(uname -n) ($ARCH)
$(m Service 서비스)${TAB}aven-agent.service
$(m Settings 설정)${TAB}$AGENT_ENV

$(m "The node shows up in Admin > Server nodes on the main server." "메인 서버의 어드민 > 서버 노드에 이 노드가 보입니다.")
EOF
	exit 0
fi

# A new database would hide the existing installation. Check only the selected data
# directory, plus the previous default when the installer is using the default location.
if [ ! -f "$DATA/aven.db" ]; then
	if has_keel_db "$DATA"; then migrate_first "$DATA/keel.db" "$DATA/aven.db"; fi
	if [ "$DATA" = /var/lib/aven ] && { has_keel_db /var/lib/keel || [ -f /var/lib/keel/aven.db ]; }; then
		migrate_first /var/lib/keel "$DATA"
	fi
fi

LOCAL=0 # no domain: the dashboard is only on this server, at http://localhost:PORT
LISTEN_ADDR=127.0.0.1:7070
if [ "$UPGRADE" -eq 0 ]; then
	if [ -z "$PUBLIC_URL" ] && tty_ok; then
		while :; do
			ui_input PUBLIC_URL "$(m "Dashboard URL" "대시보드 URL")" "$(m "The address you open Aven at, on its own name." "Aven을 여는 주소입니다. 전용 이름을 쓰세요.")" "" "$(m "e.g. aven.example.com, or Enter for localhost only" "예: aven.example.com, 이 서버에서만 쓰려면 Enter")"
			case "$PUBLIC_URL" in ""|*://*) ;; *) PUBLIC_URL="https://$PUBLIC_URL" ;; esac
			PUBLIC_URL=${PUBLIC_URL%/}
			[ -n "$PUBLIC_URL" ] || break
			p=$(url_problem "$PUBLIC_URL")
			[ -z "$p" ] && break
			UI_ERR=$(m "The URL $p." "URL: $p")
		done
		if [ -n "$PUBLIC_URL" ]; then ui_done "$(m "Dashboard URL" "대시보드 URL")" "$PUBLIC_URL"
		else ui_done "$(m "Dashboard URL" "대시보드 URL")" "$(m "no domain: http://localhost:7070 on this server" "도메인 없음: 이 서버의 http://localhost:7070")"; fi
	fi
	if [ -z "$PUBLIC_URL" ]; then
		PUBLIC_URL=http://localhost:7070
		tty_ok || warn "$(m "No --public-url: the dashboard will be at http://localhost:7070 on this server only." "--public-url이 없어 대시보드는 이 서버의 http://localhost:7070 에서만 열립니다.")"
	fi
	PUBLIC_URL=${PUBLIC_URL%/}
	p=$(url_problem "$PUBLIC_URL")
	[ -z "$p" ] || die "$(m "--public-url $p" "--public-url: $p")"
	case "$PUBLIC_URL" in http://*) LOCAL=1; LISTEN_ADDR="127.0.0.1:${PUBLIC_URL##*:}" ;; esac
	host=${PUBLIC_URL#*://}
	host=${host%%/*}
	host=${host%%:*}
	if [ "$LOCAL" -eq 0 ] && command -v getent >/dev/null 2>&1 && ! getent ahosts "$host" >/dev/null 2>&1; then
		warn "$(m "$host does not resolve yet. Point it at this server; Let's Encrypt needs it." "${host}의 DNS 레코드가 아직 없습니다. 이 서버를 가리키게 해 주세요. Let's Encrypt 인증서를 받으려면 필요합니다.")"
	fi

	if [ -z "$BASE_DOMAIN" ] && [ "$LOCAL" -eq 0 ]; then
		def=${host#*.}
		[ "$def" = "$host" ] && def=$host
		if tty_ok; then
			while :; do
				ui_input BASE_DOMAIN "$(m "Base domain for services" "서비스용 기본 도메인")" "$(m "Services get names like web-production.$def (needs a *.$def DNS record)." "서비스가 web-production.$def 같은 이름을 받습니다 (*.$def DNS 레코드 필요).")" "$def" ""
				p=$(domain_problem "$BASE_DOMAIN")
				[ -z "$p" ] && break
				UI_ERR=$(m "The base domain $p." "기본 도메인: $p")
			done
			ui_done "$(m "Base domain" "기본 도메인")" "*.$BASE_DOMAIN"
		else
			BASE_DOMAIN=$def
		fi
	fi
	if [ -n "$BASE_DOMAIN" ]; then
		p=$(domain_problem "$BASE_DOMAIN")
		[ -z "$p" ] || die "$(m "--base-domain $p" "--base-domain: $p")"
	fi

	if [ -z "$ACME_EMAIL" ] && [ "$LOCAL" -eq 0 ] && tty_ok; then
		while :; do
			ui_input ACME_EMAIL "$(m "Email for Let's Encrypt" "Let's Encrypt 이메일")" "$(m "Certificate expiry notices go here. Optional." "인증서 만료 알림을 받습니다. 선택 사항.")" "" "$(m "Enter to skip" "건너뛰려면 Enter")"
			p=$(email_problem "$ACME_EMAIL")
			[ -z "$p" ] && break
			UI_ERR=$(m "The email $p." "이메일: $p")
		done
		ui_done "$(m "Let's Encrypt email" "Let's Encrypt 이메일")" "${ACME_EMAIL:-$(m none 없음)}"
	fi
	p=$(email_problem "$ACME_EMAIL")
	[ -z "$p" ] || die "$(m "--acme-email $p" "--acme-email: $p")"

	if [ -z "$ADMIN_PASSWORD" ] && tty_ok; then
		while :; do
			ui_input pw "$(m "Password for admin@local" "admin@local 비밀번호")" "$(m "You sign in with the email admin@local. At least 8 characters." "admin@local 이메일로 로그인합니다. 8자 이상.")" "" "$(m "Enter to generate one" "자동으로 만들려면 Enter")" secret
			[ -n "$pw" ] || break
			p=$(password_problem "$pw")
			if [ -n "$p" ]; then
				UI_ERR="$p"
				continue
			fi
			ui_input pw2 "$(m "Repeat the password" "비밀번호 다시 입력")" "" "" "" secret
			if [ "$pw" = "$pw2" ]; then
				ADMIN_PASSWORD=$pw
				break
			fi
			UI_ERR=$(m "The passwords do not match." "비밀번호가 서로 다릅니다.")
		done
		pw="" pw2=""
		if [ -n "$ADMIN_PASSWORD" ]; then ui_done "$(m "admin@local password" "admin@local 비밀번호")" "$(m "set (hidden)" "입력함 (숨김)")"; else ui_done "$(m "admin@local password" "admin@local 비밀번호")" "$(m "generated, shown at the end" "자동 생성, 마지막에 보여 줌")"; fi
	fi
	if [ -n "$ADMIN_PASSWORD" ]; then
		p=$(password_problem "$ADMIN_PASSWORD")
		[ -z "$p" ] || die "$p"
	fi

	if [ "$RAILPACK" -eq 1 ] && ! have_railpack && tty_ok; then
		ui_select "$(m "Install Railpack $RAILPACK_VERSION?" "Railpack ${RAILPACK_VERSION}도 설치할까요?")" "$(m "Railpack builds apps that have no Dockerfile." "Railpack은 Dockerfile이 없는 앱을 빌드합니다.")" 1 "$(m Yes 네)" "$(m "No, skip it" "아니요, 건너뛰기")"
		[ "$SEL" -eq 1 ] || RAILPACK=0
		ui_done "Railpack" "$(nth "$SEL" "$(m "install $RAILPACK_VERSION" "$RAILPACK_VERSION 설치")" "$(m skip 건너뜀)")"
	fi

	! tty_ok || TIGHT=1
	preflight main
fi

if [ -z "$FROM_DIR" ] && [ "$VERSION" = latest ]; then
	spin "$(m "Finding the latest release" "최신 릴리스 찾는 중")" "$(m "Found the latest release" "최신 릴리스를 찾았습니다")" \
		gh_curl -H 'Accept: application/vnd.github+json' -o "$TMP/release.json" "https://api.github.com/repos/$REPO/releases/latest" ||
		die "$(m "could not reach the GitHub API for $REPO (pass --version, or --from-dir for a local build)" "${REPO}의 GitHub API에 닿지 못했습니다 (--version, 또는 로컬 빌드면 --from-dir을 주세요)")"
	VERSION=$(sed -n 's/^ *"tag_name": *"\([^"]*\)".*/\1/p' "$TMP/release.json" | head -n1)
	[ -n "$VERSION" ] || die "$(m "could not find the latest release of $REPO (pass --version, or --from-dir for a local build)" "${REPO}의 최신 릴리스를 찾지 못했습니다 (--version, 또는 로컬 빌드면 --from-dir을 주세요)")"
	detail "$VERSION"
	[ "$FANCY" -ne 1 ] || echo
fi
[ -n "$FROM_DIR" ] || safe --version "$VERSION"

if tty_ok; then
	if [ -n "$FROM_DIR" ]; then src=$(m "local build in $FROM_DIR" "${FROM_DIR}의 로컬 빌드"); else src=$(m "$VERSION from github.com/$REPO" "github.com/${REPO}의 $VERSION"); fi
	if [ "$UPGRADE" -eq 1 ]; then
		echo >/dev/tty
		box >/dev/tty <<EOF
*$(m "Upgrade aven-server" "aven-server 업그레이드")

$(m Version 버전)${TAB}$src
$(m Settings 설정)${TAB}$(m "$ENV_FILE is kept" "$ENV_FILE 유지")
$(m Database 데이터베이스)${TAB}$(m "backed up before the upgrade" "업그레이드 전에 백업")
$(m Services 서비스)${TAB}$(m "keep running while aven-server restarts" "aven-server가 재시작하는 동안에도 계속 동작")
EOF
		echo >/dev/tty
		ui_select "$(m "Upgrade now?" "지금 업그레이드할까요?")" "" 1 "$(m "Yes, upgrade" "네, 업그레이드")" "$(m "No, exit without changes" "아니요, 바꾸지 않고 종료")"
	else
		if [ "$NEED_DOCKER" -eq 1 ]; then d_line=$(m "install with get.docker.com" "get.docker.com으로 설치"); else d_line=$(m installed "설치돼 있음"); fi
		if have_railpack; then r_line=$(m "already installed" "이미 설치됨"); elif [ "$RAILPACK" -eq 1 ]; then r_line=$(m "install $RAILPACK_VERSION" "$RAILPACK_VERSION 설치"); else r_line=$(m skip 건너뜀); fi
		if [ -n "$ADMIN_PASSWORD" ]; then pw_line=$(m "the one you chose" "직접 정한 비밀번호"); else pw_line=$(m "generated, shown at the end" "자동 생성, 마지막에 보여 줌"); fi
		if [ "$LOCAL" -eq 1 ]; then dash_line="$PUBLIC_URL $(m "(this server only)" "(이 서버에서만)")"; else dash_line=$PUBLIC_URL; fi
		if [ -n "$BASE_DOMAIN" ]; then svc_line="*.$BASE_DOMAIN"; else svc_line=$(m "no generated domains (add later)" "자동 도메인 없음 (나중에 추가)"); fi
		if [ "$LOCAL" -eq 1 ]; then le_line=$(m "not used" "안 씀"); else le_line=${ACME_EMAIL:-$(m "no email" "이메일 없음")}; fi
		if [ "$START" -eq 1 ]; then s_line=$(m "start aven-server, enable at boot" "aven-server 시작, 부팅 시 자동 시작"); else s_line=$(m "install only (--no-start)" "설치만 (--no-start)"); fi
		box >/dev/tty <<EOF
*$(m "Ready to install" "설치 준비 완료")

$(m Version 버전)${TAB}$src
$(m Dashboard 대시보드)${TAB}$dash_line
$(m Services 서비스)${TAB}$svc_line
Let's Encrypt${TAB}$le_line
admin@local${TAB}$pw_line
Docker${TAB}$d_line
Railpack${TAB}$r_line
$(m Settings 설정)${TAB}$ENV_FILE
$(m Then 마지막으로)${TAB}$s_line
EOF
		echo >/dev/tty
		ui_select "$(m "Install now?" "지금 설치할까요?")" "" 1 "$(m "Yes, install" "네, 설치")" "$(m "No, exit without changes" "아니요, 바꾸지 않고 종료")"
	fi
	if [ "$SEL" -ne 1 ]; then
		say "$(m "Nothing was changed." "아무것도 바꾸지 않았습니다.")"
		exit 0
	fi
	TIGHT=1
fi

T0=$(date +%s)
PHASES=3 # download, install, start
[ "$NEED_DOCKER" -eq 0 ] || PHASES=$((PHASES + 1))
[ "$START" -eq 1 ] || PHASES=$((PHASES - 1))
[ "$UPGRADE" -eq 1 ] || [ "$LOCAL" -eq 1 ] || [ "$START" -eq 0 ] || PHASES=$((PHASES + 1)) # DNS and HTTPS
STAGE="installing Docker"
if [ "$NEED_DOCKER" -eq 1 ]; then phase "$(m "Install Docker" "Docker 설치")"; install_docker; fi

# ---- fetch ----

STAGE="downloading $VERSION"
if [ -n "$FROM_DIR" ]; then phase "$(m "Copy the local build" "로컬 빌드 복사")"
else phase "$(m "Download $VERSION" "$VERSION 내려받기")"; fi

PKG=$TMP/pkg
mkdir -p "$PKG/lib"

if [ -n "$FROM_DIR" ]; then
	[ -x "$FROM_DIR/bin/aven-server" ] || die "$(m "$FROM_DIR/bin/aven-server not found (run 'make all' first)" "$FROM_DIR/bin/aven-server 가 없습니다 (먼저 'make all')")"
	detail "$(m "from the local build in $FROM_DIR" "${FROM_DIR}의 로컬 빌드에서")"
	cp "$FROM_DIR/bin/aven-server" "$PKG/aven-server"
	if [ -f "$FROM_DIR/bin/aven-linux-$ARCH" ]; then cp "$FROM_DIR/bin/aven-linux-$ARCH" "$PKG/aven"; else cp "$FROM_DIR/bin/aven" "$PKG/aven"; fi
	for name in $DOWNLOADS; do
		f=$FROM_DIR/bin/$name
		[ -f "$f" ] && [ ! -L "$f" ] && cp "$f" "$PKG/lib/"
	done
	cp "$FROM_DIR/deploy/aven-server.service" "$FROM_DIR/deploy/aven.env.example" "$PKG/"
	VERSION=$(cd "$FROM_DIR" && git describe --tags --always 2>/dev/null || echo local)
else
	NAME="aven_${VERSION}_linux_${ARCH}"
	BASE="https://github.com/$REPO/releases/download/$VERSION"
	fetch_bar "$(m "Downloading $NAME.tar.gz" "$NAME.tar.gz 내려받는 중")" "$(m "Downloaded $NAME.tar.gz" "$NAME.tar.gz 다운로드 완료")" "$TMP/$NAME.tar.gz" "$BASE/$NAME.tar.gz" ||
		die "$(m "download failed" "내려받기 실패"): $BASE/$NAME.tar.gz"
	gh_curl -o "$TMP/checksums.txt" "$BASE/checksums.txt" || die "$(m "checksum download failed" "체크섬 파일을 받지 못했습니다")"
	want=$(awk -v n="$NAME.tar.gz" '$2 == n || $2 == "*"n { print $1 }' "$TMP/checksums.txt")
	[ -n "$want" ] && [ "$want" = "$(sha256 "$TMP/$NAME.tar.gz")" ] || die "checksum mismatch for $NAME.tar.gz" # keep English, diagnose greps for it
	detail "$(m "SHA-256 checksum verified" "SHA-256 체크섬 확인함")"
	tar -xzf "$TMP/$NAME.tar.gz" -C "$TMP"
	cp -R "$TMP/$NAME/." "$PKG/"
fi
for f in aven-server aven aven-server.service aven.env.example; do
	[ -f "$PKG/$f" ] || die "$(m "package is missing $f" "패키지에 $f 파일이 없습니다")"
done

# ---- upgrade: variable encryption cannot be undone ----

# aven-server writes this text into the database when it encrypts the variables (sealedVersionNote in
# internal/store/varcrypt.go). A package that has it and a database that does not: this upgrade encrypts them.
ENC_MARK="variables are encrypted: this aven-server is too old"
ENCRYPTS=0
if [ "$UPGRADE" -eq 1 ] && [ -f "$DATA/aven.db" ] && LC_ALL=C grep -aFq "$ENC_MARK" "$PKG/aven-server" &&
	! LC_ALL=C grep -aFqs "$ENC_MARK" "$DATA/aven.db" "$DATA/aven.db-wal"; then
	ENCRYPTS=1
	if tty_ok; then
		echo >/dev/tty
		box >/dev/tty <<EOF
*$(m "Back up master.key before you continue" "계속하기 전에 master.key를 백업하세요")

$(m "This version encrypts all stored variables with this key:" "이 버전은 저장된 변수를 모두 이 키로 암호화합니다.")
  $DATA/master.key

$(m "If you lose the key, the variables cannot be recovered." "키를 잃으면 변수를 복구할 수 없습니다.")
$(m "Database backups made here do not include the key." "여기서 만드는 DB 백업에는 키가 없습니다.")
$(m "Older versions cannot open the encrypted database." "이전 버전은 암호화된 DB를 열 수 없습니다.")
$(m "Going back loses every change made after the upgrade." "되돌리면 업그레이드 뒤에 바꾼 내용이 사라집니다.")
EOF
		echo >/dev/tty
		ui_select "$(m "Is a copy of master.key stored outside this server?" "master.key 사본을 이 서버 밖에 보관했나요?")" "" 2 "$(m "Yes, continue the upgrade" "네, 업그레이드 계속")" "$(m "No, stop here" "아니요, 여기서 중단")"
		if [ "$SEL" -ne 1 ]; then
			STAGE=""
			say "$(m "aven-server was not changed. Copy $DATA/master.key to another machine, then run this installer again." "aven-server는 바꾸지 않았습니다. $DATA/master.key를 다른 컴퓨터에 복사한 뒤 다시 실행하세요.")"
			exit 0
		fi
	else
		warn "$(m "this version encrypts all stored variables with $DATA/master.key. If you lose that key, they cannot be recovered. Keep a copy outside this server; database backups made here do not include it." "이 버전은 저장된 변수를 모두 $DATA/master.key로 암호화합니다. 키를 잃으면 복구할 수 없습니다. 이 서버 밖에 사본을 보관하세요. 여기서 만드는 DB 백업에는 키가 없습니다.")"
		warn "$(m "older versions cannot open the encrypted database. Going back needs the copy from before the upgrade and loses every later change." "이전 버전은 암호화된 DB를 열 수 없습니다. 되돌리려면 업그레이드 전 사본이 필요하고, 그 뒤에 바꾼 내용은 사라집니다.")"
	fi
fi

# ---- upgrade: stop and back up ----

if [ "$UPGRADE" -eq 1 ]; then phase "$(m "Back up and install" "백업하고 설치")"; else phase "$(m Install 설치)"; fi

if [ "$UPGRADE" -eq 1 ]; then
	STAGE="stopping aven-server and backing up the database"
	say "$(m "Upgrading to $VERSION, keeping $ENV_FILE" "${VERSION}로 업그레이드, $ENV_FILE 유지")"
	if systemctl is-active --quiet aven-server; then
		systemctl stop aven-server # containers keep running (KillMode=process)
	fi
	if [ -f "$DATA/aven.db" ]; then
		mkdir -p "$DATA/backups"
		b="$DATA/backups/aven-pre-upgrade-$(date +%Y%m%d-%H%M%S).db"
		cp -p "$DATA/aven.db" "$b"
		for x in wal shm; do [ -f "$DATA/aven.db-$x" ] && cp -p "$DATA/aven.db-$x" "$b-$x"; done
		detail "$(m "database backup" "데이터베이스 백업"): $b"
	fi
	[ -f "$BIN_DIR/aven-server" ] && cp -p "$BIN_DIR/aven-server" "$BIN_DIR/aven-server.prev"
fi

# ---- install ----

STAGE="installing files"
install -d -m 0755 "$BIN_DIR" "$LIB_DIR"
install -m 0755 "$PKG/aven-server" "$BIN_DIR/aven-server.new" && mv -f "$BIN_DIR/aven-server.new" "$BIN_DIR/aven-server"
install -m 0755 "$PKG/aven" "$BIN_DIR/aven.new" && mv -f "$BIN_DIR/aven.new" "$BIN_DIR/aven"
for name in $DOWNLOADS; do
	f=$PKG/lib/$name
	[ -f "$f" ] && [ ! -L "$f" ] && install -m 0755 "$f" "$LIB_DIR/"
done
install -m 0644 "$PKG/aven-server.service" "$UNIT"
install -d -m 0700 "$CONF_DIR"
install -m 0600 "$PKG/aven.env.example" "$CONF_DIR/aven.env.example"
say "$(m "Installed aven-server and the aven CLI" "aven-server와 aven CLI를 설치했습니다")"
detail "$(m "$BIN_DIR/aven-server, $BIN_DIR/aven and downloads in $LIB_DIR" "$BIN_DIR/aven-server, $BIN_DIR/aven, ${LIB_DIR}의 다운로드 파일")"

if [ "$RAILPACK" -eq 1 ] && ! have_railpack; then
	STAGE="installing Railpack"
	case "$ARCH" in amd64) rp=x86_64 ;; arm64) rp=arm64 ;; esac
	RP="railpack-$RAILPACK_VERSION-$rp-unknown-linux-musl.tar.gz"
	RPBASE="https://github.com/railwayapp/railpack/releases/download/$RAILPACK_VERSION"
	fetch_bar "$(m "Downloading Railpack $RAILPACK_VERSION" "Railpack $RAILPACK_VERSION 내려받는 중")" "$(m "Downloaded Railpack $RAILPACK_VERSION" "Railpack $RAILPACK_VERSION 다운로드 완료")" \
		"$TMP/$RP" "$RPBASE/$RP" || die "$(m "Railpack download failed (pass --no-railpack to skip)" "Railpack 내려받기 실패 (건너뛰려면 --no-railpack)")"
	curl --proto =https --tlsv1.2 -fsSL --retry 3 -o "$TMP/rp-checksums.txt" "$RPBASE/checksums.txt" || die "$(m "Railpack checksum download failed" "Railpack 체크섬 파일을 받지 못했습니다")"
	want=$(awk -v n="$RP" '$2 == n { print $1 }' "$TMP/rp-checksums.txt")
	[ -n "$want" ] && [ "$want" = "$(sha256 "$TMP/$RP")" ] || die "checksum mismatch for $RP"
	mkdir -p "$TMP/rp" && tar -xzf "$TMP/$RP" -C "$TMP/rp"
	install -m 0755 "$TMP/rp/railpack" "$BIN_DIR/railpack"
	detail "$BIN_DIR/railpack"
fi

GENERATED=""
if [ "$UPGRADE" -eq 0 ]; then
	rand() { head -c 64 /dev/urandom | od -An -tx1 | tr -d ' \n' | cut -c1-"$1"; }
	if [ -z "$ADMIN_PASSWORD" ]; then
		ADMIN_PASSWORD=$(rand 32)
		GENERATED=1
	fi
	STAGE="writing $ENV_FILE"
	umask 077
	cat > "$ENV_FILE.new" <<EOF
# Aven server settings (root, 0600). Every option is described in $CONF_DIR/aven.env.example
# and docs/self-hosting.md. Restart after changes: systemctl restart aven-server
AVEN_DATA=$DATA
AVEN_LISTEN=$LISTEN_ADDR
AVEN_PUBLIC_URL=$PUBLIC_URL
AVEN_BASE_DOMAIN=$BASE_DOMAIN
AVEN_TLS=auto
AVEN_HTTP_PORT=80
AVEN_HTTPS_PORT=443
AVEN_ACME_EMAIL=$ACME_EMAIL
# Password for the built-in owner account admin@local (at least 8 characters, needed on every start).
AVEN_ADMIN_PASSWORD=$ADMIN_PASSWORD
# GitHub OAuth App (callback: $PUBLIC_URL/api/github/oauth/callback). Optional.
AVEN_GITHUB_CLIENT_ID=
AVEN_GITHUB_CLIENT_SECRET=
AVEN_GITHUB_WEBHOOK_SECRET=$(rand 64)
AVEN_AGENT_BIN_DIR=$LIB_DIR
EOF
	if [ "$LOCAL" -eq 1 ]; then
		cat >> "$ENV_FILE.new" <<EOF
# No domain yet: the dashboard is plain http on $LISTEN_ADDR. Safari drops Secure cookies on http://localhost.
# Remove this line when AVEN_PUBLIC_URL becomes https.
AVEN_INSECURE_COOKIE=1
EOF
	fi
	mv -f "$ENV_FILE.new" "$ENV_FILE"
	chmod 600 "$ENV_FILE"
	say "$(m "Wrote $ENV_FILE" "설정 파일 작성: $ENV_FILE")"
fi

STAGE="starting aven-server"
systemctl daemon-reload
[ "$START" -eq 0 ] || phase "$(m Start 시작)"
if [ "$START" -eq 0 ]; then
	STAGE=""
	say "$(m "Installed. Start with: systemctl enable --now aven-server" "설치했습니다. 시작: systemctl enable --now aven-server")"
	exit 0
fi
systemctl enable --now aven-server >/dev/null 2>&1 || systemctl enable --now aven-server

LISTEN=$(env_get AVEN_LISTEN)
[ -n "$LISTEN" ] || LISTEN='[::1]:7070'
case "$LISTEN" in :*) LISTEN="127.0.0.1$LISTEN" ;; 0.0.0.0:*) LISTEN="127.0.0.1:${LISTEN##*:}" ;; \[::\]:*) LISTEN="[::1]:${LISTEN##*:}" ;; esac
wait_up() {
	i=0
	until curl -fsS -o /dev/null "http://$LISTEN/api/cli/downloads" 2>/dev/null; do
		i=$((i + 1))
		if [ $i -ge 60 ] || ! systemctl is-active --quiet aven-server; then
			return 1
		fi
		sleep 1
	done
}
if ! spin "$(m "Starting aven-server on $LISTEN" "${LISTEN}에서 aven-server 시작 중")" "$(m "aven-server $VERSION is running" "aven-server $VERSION 실행 중")" wait_up; then
	journalctl -u aven-server -n 30 --no-pager >&2 || true
	die "$(m "aven-server did not come up; see: journalctl -u aven-server" "aven-server가 올라오지 않았습니다. 확인: journalctl -u aven-server")"
fi
STAGE="" # nothing below can fail the install

# Wait up to 90s for a valid cert on HOST (the first request triggers Let's Encrypt).
# curl's last exit code ends up in $TMP/tls.rc.
# Linux uptime is monotonic, so certificate retries are unaffected by clock corrections.
tls_clock() {
	IFS=' ' read -r _uptime _idle </proc/uptime || return 1
	case "$_uptime" in ''|*[!0-9.]*) return 1 ;; esac
	# Prefix the two fractional digits before arithmetic to avoid octal parsing in sh.
	_sec=${_uptime%%.*} _frac=${_uptime#*.}
	case "$_sec:$_frac" in [0-9]*:[0-9][0-9]) ;; *) return 1 ;; esac
	printf '%s' "$((_sec * 100 + 1$_frac - 100))"
}

tls_wait() {
	_tnow=$(tls_clock) || return 1
	_tend=$((_tnow + 9000))
	while :; do
		_tnow=$(tls_clock) || return 1
		_tleft=$((_tend - _tnow))
		[ "$_tleft" -gt 0 ] || return 1
		_tlim=1000
		[ "$_tleft" -ge 1000 ] || _tlim=$_tleft
		_tseconds=$(printf '%d.%02d' "$((_tlim / 100))" "$((_tlim % 100))")
		_trc=0
		curl --proto =https --tlsv1.2 -fsS -o /dev/null --max-time "$_tseconds" "https://$1/api/cli/downloads" || _trc=$?
		echo "$_trc" >"$TMP/tls.rc"
		[ "$_trc" -ne 0 ] || return 0
		case "$_trc" in 6) return 1 ;; esac # no DNS, no point waiting
		_tnow=$(tls_clock) || return 1
		_tleft=$((_tend - _tnow))
		[ "$_tleft" -gt 0 ] || return 1
		_tlim=1000
		[ "$_tleft" -ge 1000 ] || _tlim=$_tleft
		_tseconds=$(printf '%d.%02d' "$((_tlim / 100))" "$((_tlim % 100))")
		sleep "$_tseconds"
	done
}
# verify_public HOST BASE_DOMAIN
verify_public() {
	phase "$(m "Checking DNS and HTTPS" "DNS와 HTTPS 확인")"
	_addrs=$(getent ahosts "$1" 2>/dev/null | awk '{ print $1 }' | sort -u | tr '\n' ' ')
	_addrs=${_addrs% }
	DNS_HOST_OK=0 DNS_WILD_OK=0 # read by the final summary: only names that do not resolve are listed there
	if [ -z "$_addrs" ]; then
		pf warn dns "DNS" "$(m "$1 does not resolve yet" "$1 DNS 레코드 없음")" "$(m "Add an A (and/or AAAA) record for this server; the certificate comes after that" "이 서버를 가리키는 A(또는 AAAA) 레코드를 추가하세요. 인증서는 그다음에 발급됩니다")"
	else
		pf ok dns "DNS" "$1 -> $_addrs"
		DNS_HOST_OK=1
		_mine=$(ip -o addr show 2>/dev/null | awk '{ sub(/\/.*/, "", $4); print $4 }')
		_match=0
		for _a in $_addrs; do
			printf '%s\n' "$_mine" | grep -qxF "$_a" && _match=1
		done
		[ "$_match" -eq 1 ] || pf info dns "DNS" "$(m "not an address of this server's interfaces" "이 서버 네트워크 인터페이스의 주소가 아님")" "$(m "Normal behind NAT or a cloud's public IP; otherwise check the record" "NAT나 클라우드 공인 IP 뒤라면 정상입니다. 아니면 레코드를 확인하세요")"
	fi
	if [ -n "$2" ]; then
		_probe="aven-dns-check-$(head -c 8 /dev/urandom | od -An -tx1 | tr -d ' \n' | cut -c1-8).$2"
		if getent ahosts "$_probe" >/dev/null 2>&1; then pf ok wildcard "$(m Wildcard 와일드카드)" "$(m "*.$2 resolves" "*.$2 해석됨")"; DNS_WILD_OK=1
		else pf warn wildcard "$(m Wildcard 와일드카드)" "$(m "*.$2 does not resolve" "*.$2 해석 안 됨")" "$(m "Services get names under it: add an A/AAAA record for *.$2" "서비스가 이 아래 이름을 받습니다. *.$2 A/AAAA 레코드를 추가하세요")"; fi
	fi
	[ -n "$_addrs" ] || { echo; return 0; }
	echo
	if spin "$(m "Waiting for the certificate for $1" "$1 인증서 기다리는 중")" "$(m "Certificate issued for $1" "$1 인증서를 발급받았습니다")" tls_wait "$1"; then
		pf ok https "HTTPS" "$(m "https://$1 answers with a valid certificate" "https://$1 정상 응답 (인증서 유효)")"
	else
		case "$(cat "$TMP/tls.rc" 2>/dev/null)" in
			7|28) pf warn https "HTTPS" "$(m "could not connect to https://$1" "https://$1 에 연결하지 못함")" "$(m "Open ports 80 and 443 in the cloud firewall. Behind NAT without hairpin routing this check fails anyway: try a browser" "클라우드 방화벽에서 80, 443 포트를 여세요. 헤어핀 라우팅이 없는 NAT 뒤에서는 이 확인이 늘 실패하니 브라우저로 열어 보세요")" ;;
			35|60) pf warn https "HTTPS" "$(m "no valid certificate yet" "아직 유효한 인증서 없음")" "$(m "Let's Encrypt needs the DNS record and ports 80/443 open from the internet. See: docker logs aven-proxy" "Let's Encrypt에는 DNS 레코드와 인터넷에서 열린 80/443 포트가 필요합니다. 확인: docker logs aven-proxy")" ;;
			22) pf warn https "HTTPS" "$(m "https://$1 answered with an HTTP error" "https://$1 HTTP 오류 응답")" "$(m "The name may point at another server" "이름이 다른 서버를 가리키고 있을 수 있습니다")" ;;
			*) pf warn https "HTTPS" "$(m "no answer" "응답 없음") (curl exit $(cat "$TMP/tls.rc" 2>/dev/null))" "$(m "Try it in a browser" "브라우저로 열어 보세요")" ;;
		esac
		_acme=$(docker logs --tail 200 aven-proxy 2>&1 | grep -iE '(acme|obtain).*(error|fail)' | tail -n 1 | cut -c1-160)
		[ -z "$_acme" ] || pf info proxy "aven-proxy" "$_acme"
	fi
	echo
}

URL=$(env_get AVEN_PUBLIC_URL)
if [ "$UPGRADE" -eq 0 ]; then
	BD=$(env_get AVEN_BASE_DOMAIN)
	host=${URL#*://}; host=${host%%/*}; host=${host%%:*}
	[ "$LOCAL" -eq 1 ] || [ -z "$host" ] || verify_public "$host" "$BD"
	if [ -n "$GENERATED" ]; then pw_row="!$ADMIN_PASSWORD"; else pw_row=$(m "the one you chose" "직접 정한 비밀번호"); fi
	if [ "$LOCAL" -eq 1 ]; then
		port=${URL##*:}
		next="~$(m "From another computer, tunnel it first:" "다른 컴퓨터에서는 먼저 터널을 여세요:")
  ssh -L $port:localhost:$port root@$(uname -n)
~$(m "To add a domain later, set AVEN_PUBLIC_URL=https://..." "나중에 도메인을 붙이려면 ${ENV_FILE}에")
~$(m "and AVEN_BASE_DOMAIN in $ENV_FILE, then restart." "AVEN_PUBLIC_URL=https://..., AVEN_BASE_DOMAIN을 넣고 재시작하세요.")"
	else
		# verify_public already showed the names that resolve; repeat only the ones still missing.
		_missing=""
		[ "${DNS_HOST_OK:-0}" -eq 1 ] || _missing="
  $host"
		[ -z "$BD" ] || [ "${DNS_WILD_OK:-0}" -eq 1 ] || _missing="$_missing
  *.$BD"
		next=""
		[ -z "$_missing" ] || next="~$(m "Point these names at this server (A and/or AAAA):" "다음 이름이 이 서버를 가리키게 하세요 (A 또는 AAAA):")$_missing"
	fi
	finished
	echo
	box <<EOF
*$(m "Aven is running" "Aven이 실행 중입니다")

$(m Dashboard 대시보드)${TAB}$URL
$(m Email 이메일)${TAB}admin@local
$(m Password 비밀번호)${TAB}$pw_row${next:+

$next}
EOF
	if [ -n "$GENERATED" ]; then
		detail "$(m "The password is also in $ENV_FILE as AVEN_ADMIN_PASSWORD." "비밀번호는 ${ENV_FILE}의 AVEN_ADMIN_PASSWORD에도 있습니다.")"
	fi
	detail "$(m "After signing in, Admin > Owner > Setup lists the remaining steps." "로그인한 뒤 어드민 > Owner · 초기 설정에 남은 할 일이 있습니다.")"
	detail "$(m "Guide: https://github.com/$REPO/blob/main/docs/self-hosting.md" "가이드: https://github.com/$REPO/blob/main/docs/self-hosting.ko.md")"
else
	finished
	if [ "$ENCRYPTS" -eq 1 ]; then
		warn "$(m "stored variables are now encrypted. Keep a copy of $DATA/master.key outside this server." "저장된 변수를 암호화했습니다. $DATA/master.key 사본을 이 서버 밖에 보관하세요.")"
		detail "$(m "Copies in $DATA/backups from before the upgrade hold variables in plain text. Delete them once this version works for you." "$DATA/backups의 업그레이드 전 사본에는 변수가 평문으로 있습니다. 새 버전이 잘 도는지 확인한 뒤 지우세요.")"
	fi
fi
