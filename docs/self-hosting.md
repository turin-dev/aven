# Self-hosting Aven

[Documentation index](overview.md) · [한국어](self-hosting.ko.md) · [Native Windows host](windows-native.md)

This guide installs Aven on one Linux server, signs in for the first time, and walks through the first-run checklist. Adding more servers comes at the end.

Aven runs as one server process (`aven-server`) next to Docker. It starts its own reverse proxy container (`aven-proxy`, Caddy) that owns ports 80 and 443, issues TLS certificates and routes traffic to your services. Build images with [Railpack](https://github.com/railwayapp/railpack) or from a Dockerfile.

> Settings use the `AVEN_*` names (`/etc/aven/aven.env`, data in `/var/lib/aven`, proxy container `aven-proxy`). For an existing installation, see [Upgrading from Keel](#upgrading-from-keel) before installing 0.5.0.

## 1. Requirements

On a first install the installer checks memory, free disk space and the Docker Engine version. On the main server it also checks the proxy ports. If a check fails, the default is to stop before changing the host. You can explicitly choose to continue at the terminal or pass `--skip-checks`. An unattended install with `--yes` alone stops on a failed check.

- Linux, amd64 (`x86_64`) or arm64 (`aarch64`), with systemd (`systemctl` and `/run/systemd/system`). `curl`, `tar`, and `sha256sum` or `openssl`.
- Docker: the `docker` command, and `docker info` succeeding for root. `aven-server` runs as root because `deploy/aven-server.service` sets no `User=`. The proxy image is `caddy:2-alpine`. If Docker is missing, the installer can run get.docker.com (`--install-docker`, or confirm when it asks).
- Preflight fails below 512 MiB of total RAM or 2 GiB free on the filesystem containing `/var/lib` or the Docker data root (when available). It warns below about 1 GiB of RAM or 10 GiB of free disk. Allow space for builds, images and database volumes. The control plane (`aven.db`, `master.key`, `session.key`, `logs/`) lives under `AVEN_DATA`, normally `/var/lib/aven`.
- The proxy publishes 80/tcp, 443/tcp and 443/udp (HTTP/3). The main-server preflight uses `ss` to detect other listeners and accepts a recognized `aven-proxy` from an earlier install. Missing `ss` or an unknown or old Docker version produces a warning. The API listens on `127.0.0.1:7070` unless `AVEN_LISTEN` says otherwise.
- `aven-server` also listens on `:4318` for traces (OTLP). Apps reach it through Docker's host gateway and region nodes over their private address; every request needs the environment's trace token, and connections from public addresses are refused. If apps on other servers send spans to this port over a public address, set `AVEN_OTLP_ENDPOINT` to that address (which lifts the restriction) or `AVEN_OTLP_ALLOW_PUBLIC=1`. `AVEN_OTLP_LISTEN` narrows the listen address, and `off` turns the receiver off.
- A public IPv4 and/or IPv6 address, and a domain you control, when you want automatic TLS. See [DNS](#2-dns). Without a domain the dashboard can stay on `http://localhost:7070` of that machine.
- To build from source: Go 1.26+, Node.js 20.9+ with npm, `make`.
- [Railpack](https://github.com/railwayapp/railpack/releases) on the server, to build services that have no Dockerfile. The installer can place v0.42.0 at `/usr/local/bin/railpack`. `aven-server` uses `AVEN_RAILPACK_BIN` when it is set, otherwise `railpack` on `PATH` or `/usr/local/bin/railpack`. It does not download Railpack. `aven-agent` downloads the pinned release on first use when its setting is `auto`, which is the agent default.

## 2. DNS

Create these records before the first install. The installer looks up the dashboard and wildcard names and, if the dashboard resolves, checks its HTTPS certificate for up to 90 seconds. A DNS or certificate warning leaves the installation in place.

| Name | Type | Value |
| --- | --- | --- |
| `aven.example.com` | A and/or AAAA | the server's public IPv4 and/or IPv6 |
| `*.example.com` | A and/or AAAA | the same address |

Use whatever name you like for the dashboard. It has to match `AVEN_PUBLIC_URL`. The wildcard has to match `AVEN_BASE_DOMAIN`.

TLS for a wildcard base domain is on-demand. Aven does not ask Let's Encrypt for a certificate covering `*.example.com` itself (that would be a DNS-01 challenge, which this tree does not run). Each concrete hostname, such as `web-production.example.com`, gets its own certificate on the first TLS handshake, over HTTP-01 or TLS-ALPN. Ports 80 and 443 must be reachable from the public internet for that. An AAAA record is useful only when this host answers on that IPv6 address. A record that points at an address the host does not serve makes clients that prefer IPv6 fail while IPv4 still works.

You pay for the machine and for the domain. This repository does not charge a usage fee.

## Install with the script

To install the 0.5 code from this checkout, follow the [build guide](build-from-source.md), review `install-server.sh` and run `sh ./install-server.sh --from-dir "$PWD"` from the repository root. For the published release, download its installer in a separate directory and read it before running it.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh
sh install-server.sh --help
sh install-server.sh
```

`sh install-server.sh --help` prints the option list when the script is on disk. Piped into `sh` with no file, `--help` prints a one-line pointer at the copy in the repository, because the script body is not a file the shell can show.

Run it as a normal user: the script runs itself again with `sudo`. Piped into `sudo sh` instead, sudo-rs (the default sudo since Ubuntu 25.10) keeps it in the background of the terminal, where it cannot ask questions, so it stops unless `--yes` is given.

On a terminal, select English or Korean (`--lang en` or `--lang ko` skips the language prompt), then choose a main server or a region server. For a new main server, enter the dashboard URL or press Enter for `http://localhost:7070`. With a public URL, supply the base domain for services and optionally a Let’s Encrypt email. Set the `admin@local` password or press Enter to generate one. The installer offers to install missing Docker and Railpack, runs preflight and shows a summary for confirmation. Upgrades ask once. For an unattended installation, pass the settings and `--yes`. Include `--from-dir "$PWD"` when installing from the local build.

```sh
sh install-server.sh --yes --public-url https://aven.example.com --acme-email you@example.com
```

For a release install, the script downloads the archive for your architecture from GitHub Releases and checks its SHA-256 against `checksums.txt`. It installs `aven-server`, the CLI, agent and CLI downloads, and optionally Railpack. On a first install it writes `/etc/aven/aven.env` with the admin password and a generated webhook secret. It starts the systemd service, waits up to about 60 seconds for the local API, then checks public DNS and HTTPS if configured. It prints the dashboard URL and sign-in details. See [Check that it started](#check-that-it-started) and [First sign-in](#7-first-sign-in-and-onboarding).

### What the installer changes

Main server, first install:

| Path | What it is |
| --- | --- |
| `/usr/local/bin/aven-server` | the server binary |
| `/usr/local/bin/aven` | the CLI |
| `/usr/local/bin/railpack` | Railpack, when it was missing and you did not pass `--no-railpack` |
| `/usr/local/lib/aven/` | `aven-agent` and CLI downloads the server hands out |
| `/etc/systemd/system/aven-server.service` | systemd unit. `EnvironmentFile=/etc/aven/aven.env`, `KillMode=process` so stopping the server leaves containers running |
| `/etc/aven/aven.env` | settings, mode 0600. Created only on a first install; an upgrade keeps it |
| `/etc/aven/aven.env.example` | the commented example from the release |
| `/var/lib/aven/` | created when the service starts (`StateDirectory=aven` and `AVEN_DATA`). Holds `aven.db`, `master.key`, `session.key`, `logs/` |

The first start, not the shell script itself, also creates the Docker network `aven` and the container `aven-proxy` (`caddy:2-alpine`, restart `unless-stopped`) with volumes `aven-caddy-data`, `aven-caddy-config`, and `aven-proxy-wake`.

An upgrade (`/etc/aven/aven.env` already exists) keeps that env file, stops `aven-server`, copies the existing `aven.db` and its `-wal` / `-shm` siblings into `$AVEN_DATA/backups/`, and copies the old binary to `/usr/local/bin/aven-server.prev`. It does not copy `master.key`. Running app containers stay up because the unit's `KillMode` is `process`.

A region server (`--role region`, or `--server` / `--token`) does not install `aven-server`. It downloads `install-agent.sh` from the main server and that script writes:

| Path | What it is |
| --- | --- |
| `/usr/local/bin/aven-agent` | the agent binary |
| `/etc/aven-agent/agent.env` | mode 0600. `AVEN_SERVER_URL`, and `AVEN_JOIN_TOKEN` only until enrollment finishes. Extra settings are stored as `AVEN_*` |
| `/var/lib/aven-agent/credentials.json` | the node key and certificate, mode 0600 |
| `/etc/systemd/system/aven-agent.service` | the systemd unit for the region agent |

The installer checks for competing systemd units before replacing binaries. If an Aven-on-Aven container owns the database, upgrade it from the dashboard. For a server that still uses Keel names, follow [Upgrading from Keel](#upgrading-from-keel).

<a id="check-that-it-started"></a>

### Check that it started

```sh
systemctl is-active aven-server
curl -fsS -o /dev/null http://127.0.0.1:7070/api/cli/downloads
docker ps --filter name=aven-proxy --format '{{.Names}} {{.Status}}'
journalctl -u aven-server -n 50 --no-pager
```

`systemctl is-active` prints `active`. The `curl` is the same request the installer waits for. `docker ps` should show `aven-proxy` as `Up`. Then sign in.

| Option | Meaning |
| --- | --- |
| `--public-url URL` | Dashboard URL, `https://` (asked on a terminal if omitted). Without a domain the dashboard is `http://localhost:7070` on the server only; open it through `ssh -L 7070:localhost:7070` and add a domain later |
| `--base-domain DOMAIN` | Wildcard domain for services (default: parent domain of the public URL) |
| `--acme-email EMAIL` | Let's Encrypt contact (optional) |
| `--admin-password PW` | Use this password for `admin@local` instead of generating one |
| `--version TAG` | Install a specific release instead of the latest |
| `--from-dir DIR` | Install from a local checkout built with `make all` |
| `--install-docker` | Install Docker with get.docker.com if it is missing |
| `--no-railpack`, `--no-start`, `--yes` | Skip Railpack, skip service startup, suppress prompts, respectively |
| `--lang en`, `--lang ko` | Select the installer language |
| `--skip-checks` | Show preflight results and continue past a failed check |
| `--report`, `--no-report` | Send a failure summary without prompting, or keep it local |
| `--uninstall`, `--uninstall --purge` | [Remove Aven](#uninstall-and-roll-back), optionally deleting eligible main-server data |

Run the same command again to **upgrade**: the script keeps `/etc/aven/aven.env`, copies the database to `backups/` under `AVEN_DATA` (normally `/var/lib/aven/backups/`), keeps the old binary as `/usr/local/bin/aven-server.prev`, and restarts the server. Running services stay up.

To install by hand instead, follow steps 3 to 6.

## 3. Build

```sh
git clone https://github.com/turin-dev/aven.git
cd aven
make all        # web UI, aven-server, aven-agent (amd64, arm64), CLI for every platform
```

Binaries land in `bin/`.

## 4. Install

```sh
sudo install -d -m 0755 /usr/local/lib/aven /etc/aven
sudo install -m 0755 bin/aven-server /usr/local/bin/aven-server
sudo install -m 0755 bin/aven-linux-amd64 /usr/local/bin/aven             # or aven-linux-arm64
# The server serves these to new nodes and to the dashboard's CLI download page.
sudo install -m 0755 bin/aven-agent-linux-amd64 bin/aven-agent-linux-arm64 /usr/local/lib/aven/
sudo install -m 0755 bin/aven-linux-* bin/aven-darwin-* bin/aven-windows-*.exe /usr/local/lib/aven/
# Railpack (pick the latest release for your architecture)
sudo install -m 0755 /path/to/railpack /usr/local/bin/railpack

sudo install -m 0644 deploy/aven-server.service /etc/systemd/system/aven-server.service
sudo install -m 0600 deploy/aven.env.example /etc/aven/aven.env
```

## 5. Configure

Edit `/etc/aven/aven.env` (root, mode 0600). The minimum:

```sh
AVEN_DATA=/var/lib/aven
AVEN_LISTEN=127.0.0.1:7070
AVEN_PUBLIC_URL=https://aven.example.com
AVEN_BASE_DOMAIN=example.com
AVEN_ACME_EMAIL=you@example.com
# Password for the built-in owner account admin@local. At least 8 characters; required on every start.
AVEN_ADMIN_PASSWORD=change-me-to-a-long-random-password
```

Generate a strong password with `openssl rand -base64 24`.

When `AVEN_PUBLIC_URL` is an `https://` URL, the proxy routes that hostname to `aven-server` itself, so you don't need a separate reverse proxy. If you already run one on 80/443, set `AVEN_PROXY_BIND=127.0.0.1`, move `AVEN_HTTP_PORT`/`AVEN_HTTPS_PORT` to other ports, set `AVEN_TLS=off`, and forward to them.

Optional settings, each also listed in the first-run checklist:

| Feature | Variables |
| --- | --- |
| GitHub repositories and push-to-deploy | `AVEN_GITHUB_CLIENT_ID`, `AVEN_GITHUB_CLIENT_SECRET`, `AVEN_GITHUB_WEBHOOK_SECRET` |
| Email (invites, password reset, alerts) | `AVEN_SMTP_HOST`, `AVEN_SMTP_PORT`, `AVEN_SMTP_USERNAME`, `AVEN_SMTP_PASSWORD`, `AVEN_SMTP_FROM`, `AVEN_SMTP_TLS` |
| Extra server owners by email | `AVEN_SUPERADMINS` |
| Private network between nodes | `AVEN_PRIVATE_ADDRESS`, `AVEN_MESH` |

For GitHub, create an OAuth App under *GitHub → Settings → Developer settings → OAuth Apps* with:

- Homepage URL: `https://aven.example.com`
- Authorization callback URL: `https://aven.example.com/api/github/oauth/callback`

Generate the webhook secret with `openssl rand -hex 32`. Repository webhooks point at `https://aven.example.com/api/webhooks/github`; once GitHub is connected, Aven creates one when you add a service from a repository whose webhooks you can manage. GitLab, Gitea and Forgejo are connected per project in the dashboard and need no server setting. See [Git push deploys](git-webhooks.md).

## 6. Start

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now aven-server
journalctl -u aven-server -f
```

On start the server checks Docker, creates its network, and starts `aven-proxy`. A missing password, an unreachable Docker daemon, or ports 80/443 already taken are printed to the journal and the service exits. The password error is `AVEN_ADMIN_PASSWORD must be set to at least 8 characters`. The proxy error includes `start the proxy:` and `ports AVEN_HTTP_PORT/AVEN_HTTPS_PORT, default 80/443, must be free`. The Docker error includes `docker is not reachable` and asks whether this user may use the socket.

## 7. First sign-in and onboarding

1. Open `https://aven.example.com` and sign in with **email** `admin@local` (or leave it empty) and the `AVEN_ADMIN_PASSWORD`.
2. Aven shows the **first-run setup** prompt to server owners until the required items are done. You can open it any time at **Admin → Owner · Setup** (`/admin/?section=setup`). The Korean UI calls that item **어드민 → Owner · 초기 설정**. Each item is checked automatically from the server's settings:

   | Item | Required | How to finish it |
   | --- | --- | --- |
   | Public URL | yes | `AVEN_PUBLIC_URL` is an `https://` URL |
   | Base domain | yes | `AVEN_BASE_DOMAIN` is set and its wildcard DNS points here |
   | Personal owner account | yes | Invite yourself under *Admin → Users* (Korean: *어드민 → 사용자·초대*), accept, then make the account an owner under *Admin → Owner · Permissions* (Korean: *Owner · 권한*) |
   | Two-factor authentication | yes | Add a TOTP app or a passkey under *Account → Security* |
   | First project | yes | Create a project and deploy a service |
   | GitHub | no | OAuth App and webhook secret (see above) |
   | Email (SMTP) | no | `AVEN_SMTP_*` |
   | Backup storage | no | Add an S3-compatible destination under a database service's *Settings → DB backups* (Korean: *설정 → DB 백업*) |
   | Additional nodes | no | See [Adding servers](#9-adding-servers). The nav item is *Admin → Server nodes* (Korean: *서버 노드*) |

3. After you have a personal owner account, use it day to day and keep `admin@local` as a break-glass account with a long password.

Settings that come from environment variables take effect after `sudo systemctl restart aven-server`. Running services keep running while the server restarts.

## 8. Backups and upgrades

Everything Aven knows about users, projects, variables, and encrypted secrets lives in `AVEN_DATA` (default `/var/lib/aven`).

- `aven.db` holds the SQLite database.
- `master.key`: the key that encrypts variables and secrets in that database. **Without the same key, a database backup cannot be used: the server refuses to start with it.** [What master.key protects](#what-masterkey-protects) lists what is covered.
- `agent-ca.key` and `agent-ca.crt`: the CA that signs region node certificates. **Without both files, every region node has to join again with a new token.**
- `session.key`, `logs/`, and files under `backups/`

Copy the whole directory. A usable backup needs both `aven.db` and its `master.key`, and region nodes also need the agent CA files. Store the copy of the key in a different place from the database copies, because anyone who has both can read everything. Database backups made in the dashboard do not contain the key. *Admin → Owner · DB backups* (Korean: *Owner · DB 백업*) writes a consistent copy with SQLite `VACUUM INTO` while the server is running, and you can download it. A manual copy of a **running** database should use the SQLite backup API, not `cp`:

```sh
sudo mkdir -p /var/lib/aven/backups
sudo sqlite3 /var/lib/aven/aven.db ".backup '/var/lib/aven/backups/aven-$(date +%F).db'"
sudo cp -p /var/lib/aven/master.key /var/lib/aven/agent-ca.key /var/lib/aven/agent-ca.crt /var/lib/aven/session.key /secure/place/
```

Stop the server first if `sqlite3` is not installed: `sudo systemctl stop aven-server`, copy `aven.db` (and `aven.db-wal` / `aven.db-shm` if they exist), copy `master.key`, `agent-ca.key`, `agent-ca.crt` and `session.key`, then start it again.

**Off-host server backups.** *Admin → Owner · DB backups → Off-host server backups* encrypts the control plane and uploads it to an S3 backup destination on a schedule. It is off until an instance owner turns it on.

- **Contents**: `aven.db`, `agent-ca.key`, `agent-ca.crt`, `session.key`, `wake.key` on Windows, and the settings file (`/etc/aven/aven.env`). A file that cannot be read is named in a warning on that backup.
- **Not included**: volumes and databases of your services, `logs/`, uploaded sources, local files under `backups/` and `dbbackups/`, proxy certificates (they are issued again), and files that the settings only point to, such as `AVEN_TLS_CERT`, `AVEN_TLS_KEY` and `AVEN_GATEWAY_SECRET_FILE`. Back up service data with the database and volume backups below.
- **Recovery passphrase** (default): the whole backup is encrypted with a key derived from your passphrase (Argon2id, AES-256-GCM), and `master.key` is inside it. The server stores the derived key, encrypted with `master.key`, and never the passphrase. A lost passphrase cannot be recovered. After a change, older backups still need the passphrase they were made with.
- **Keep master.key separately**: the backup is encrypted with a key derived from `master.key`, which is left out. The dashboard asks you to confirm that you saved the file outside the server. Without that copy the backups cannot be opened.
- **Schedule and retention**: a UTC cron expression, at most once an hour. A run missed while the server was off starts once it is back. A failed run is not retried until the next scheduled time, so press *Back up now* after fixing the cause. Aven keeps the newest N successful backups and deletes only objects in its own history. After a restore, objects uploaded after the restored backup was made are no longer in that history. Delete those yourself.
- **Checks**: each backup passes a SQLite check before the upload and is read back from storage afterwards, so every run also downloads the file once.
- **Warnings**: `serverbackup.failed` and `serverbackup.stale` go to the inbox of instance owners who subscribe to them, to server-wide notification channels that subscribe to them, and to the audit log. `serverbackup.stale` means no backup has succeeded 6 hours after one was due. Owners also see a banner in the dashboard. Channels and users with a customized event list have to add `serverbackup.*`.

Keep these outside the server, because the dashboard is gone when the server is: the recovery passphrase or `master.key`, the S3 endpoint, region, bucket and prefix, and an S3 access key that can list and read the bucket.

<a id="disaster-recovery"></a>

**Disaster recovery on a new server.**

1. Install Aven without starting it, with the version that made the backup or a newer one: `sudo sh install-server.sh --no-start`. An older `aven-server` does not know the `restore` command and would start a server instead.
2. Restore the newest backup. Nothing in the data directory changes until the download, the key, the database and the agent CA have been verified.

   ```sh
   export AVEN_RESTORE_S3_ACCESS_KEY=... AVEN_RESTORE_S3_SECRET_KEY=...
   sudo -E aven-server restore --s3-endpoint https://s3.example.com --s3-region us-east-1 \
     --s3-bucket my-backups --s3-prefix my-prefix --passphrase-file passphrase.txt
   ```

   Use `--master-key master.key` instead of `--passphrase-file` if you keep the key separately. `--list` shows the backups in the bucket, `--object KEY` picks one, and `--file PATH` reads a downloaded `.avenbak` file. If the bucket holds backups of several servers under the same prefix, `--object` is required.
3. Compare `/var/lib/aven/restored-aven.env`, the settings of the old server, with `/etc/aven/aven.env` and copy over what you need. Leave out addresses that belonged to the old machine, such as `AVEN_PUBLIC_IPV4`, `AVEN_LISTEN` and `AVEN_PRIVATE_ADDRESS`. The file contains passwords, so delete it afterwards.
4. Make sure the old server is off. Then point the DNS records of the dashboard and your services at the new server and run `sudo systemctl enable --now aven-server`.
5. Region nodes reconnect with their existing certificates once the dashboard address answers, because the agent CA was restored. If they stay offline, check that `agent-ca.key` and `agent-ca.crt` are in the data directory.
6. Redeploy the services that ran on the old main server and restore their volumes and databases from their own backups. Local dumps under `dbbackups/` were lost with the old disk.
7. Open *Admin → Owner · DB backups*, review the settings and save them. Scheduled server backups stay paused after a restore, so that a test copy cannot delete the backups of the real server. Until you save the settings, *Back up now* does not delete older backups either.

Before you need it, run the same command with `--verify-only`. It checks the backup and the passphrase or key, changes nothing, and works next to a running server.

**Restore over an existing installation.** Stop the server with `sudo systemctl stop aven-server` and add `--replace`. The current files are moved to `pre-restore-<time>/` in the data directory. Without `--replace` the command refuses, and it always refuses while `aven-server` has the database open. To undo the restore, stop the server, remove the restored files including `aven.db-wal` and `aven.db-shm`, and move the files back.

**Restore by hand.** Use this for a copy from *Aven DB backup* or your own `sqlite3 .backup`. Stop `aven-server`. Replace `aven.db` with the backup. Remove `aven.db-wal` and `aven.db-shm` so SQLite does not replay a log from a different file. Put back the `master.key`, `agent-ca.key`, `agent-ca.crt` and `session.key` that belong to that backup, owned by root with mode 0600. Start `aven-server`. If `master.key` is missing or is a different one, the server stops at startup with an error that names it and changes nothing. If both agent CA files are missing, the server creates a new CA and region nodes have to join again. App containers keep running across this stop (`KillMode=process`), but the dashboard is down until the server is up. This restores users, projects, and settings. It does not restore the bytes inside a Postgres or MySQL volume.

**Database service backups.** A database service can take logical dumps to a local file or to an S3-compatible destination you add under *Settings → DB backups*. Restore writes into a database service of the same engine in the same project and replaces that service's current data. A MySQL backup can also be restored into MariaDB. Use a new service for that, because MySQL 8-only features may not load. Nothing in the server turns this on by itself.

**Check that backups can be restored.** In the database service's *Backups* tab, *Restore verification* loads the latest backup into a temporary database without network access, reads every table, records the result and deletes the temporary database. Run it with *Verify now* or on a schedule. It uses the main server's disk and memory, needs roughly eight to ten times the backup size plus 2 GiB of free disk, and skips the run when there is not enough. Databases on remote nodes are not supported yet. *Missing backup alert* sends one alert when a database with scheduled backups has had no successful backup for the set time, and another when backups work again. The default follows the schedule (26 hours for a daily backup). *Restore history* keeps past restores, including those interrupted by a server restart. Details are in [docs/api-v1.md](api-v1.md#restore-verification-restore-history-and-missing-backup-alerts).

**Point-in-time recovery.** `aven pitr` (and *Settings* on a Postgres or MySQL service) archives Postgres WAL or MySQL binlogs to the same kind of backup storage, or locally when no destination is set. Enabling Postgres may restart that database once. `aven pitr restore --at <time>` restores to a new service named `<name>-restored-...` unless you pass `--in-place`, which overwrites the service. The time is RFC3339, a local `YYYY-MM-DD HH:MM[:SS]`, or a duration ago (`30m`, `2h`, `1d`, `1w`). The command reference is [docs/cli.md](cli.md). MariaDB, Redis and MongoDB are not covered by that PITR path.

**Upgrade with the installer.** Run `install-server.sh` again. It keeps the env file, stops `aven-server`, copies the database files as described in [What the installer changes](#what-the-installer-changes), replaces the binaries, and starts the server. Migrations run on start. Read the release notes first. Copy `master.key` yourself before you start. Running app containers stay up. Agents running under `aven-agent.service` update themselves. When the main server restarts, each agent compares its binary with the server's `/downloads/aven-agent-v2-linux-<arch>.sha256` before it reconnects, and if they differ it downloads the server's binary, checks the SHA-256, replaces `/usr/local/bin/aven-agent` and exits so systemd starts the new one. The previous binary is kept as `aven-agent.prev` until the new one connects; if the new one does not connect within 5 minutes or keeps failing to start, the unit puts the previous binary back on its fourth start. The restored agent skips that failed digest while the server still offers it. An agent waiting to confirm an update will not stage another one. A download that takes longer than 3 minutes is skipped and the agent reconnects with its current binary. For nodes still running `keel-agent.service`, follow [Upgrading from Keel](#upgrading-from-keel). Set `AVEN_AGENT_AUTO_UPDATE=off` in `/etc/aven-agent/agent.env` to turn it off and update by re-running `install-agent.sh` (the same command, without a token once the node has enrolled).

**Upgrade from a checkout.**

```sh
git pull && make all
sudo cp -p /usr/local/bin/aven-server /usr/local/bin/aven-server.prev
sudo systemctl stop aven-server
sudo mkdir -p /var/lib/aven/backups
sudo cp -p /var/lib/aven/aven.db "/var/lib/aven/backups/aven-pre-upgrade-$(date +%Y%m%d-%H%M%S).db"
sudo install -m 0755 bin/aven-server /usr/local/bin/aven-server
sudo install -m 0755 bin/aven-agent-linux-* bin/aven-linux-* bin/aven-darwin-* bin/aven-windows-*.exe /usr/local/lib/aven/
sudo systemctl start aven-server
```

Copy the `-wal` and `-shm` siblings when they exist.

**Roll an upgrade back.** Stop `aven-server`. Copy `/usr/local/bin/aven-server.prev` back to `/usr/local/bin/aven-server` and restore the matching release's `aven-agent-linux-*` files in `AVEN_AGENT_BIN_DIR`. Restore the database files from the `pre-upgrade` copy, and remove any `-wal` / `-shm` that were not part of that copy. Start the server. The old binary may refuse a database a newer migration already rewrote, so restore the database together with the binary. Going back to a version without variable encryption always needs the database copy from before the upgrade, see below.

### What master.key protects

Encrypted in `aven.db` with AES-256-GCM:

- service variables, shared variables, and the variables stored with every deployment (needed for rollbacks)
- the Compose file and env files saved with a stack, the definitions of your own templates, and the variables Aven keeps to convert a high-availability database back
- Aven Agent conversations, answers and pending actions (they can contain variable values)
- registry passwords, S3 secret keys, deploy keys, connected GitHub and Cloudflare tokens, two-factor secrets, and notification channel settings

Not encrypted: variable **names** in events, service settings (start commands, Compose build arguments and labels, domains), function source code, feature flags, edge settings, Aven Agent conversation titles and errors, build and runtime logs, volumes and database dumps. Do not put secrets in those settings. Use a variable instead. Running containers receive their variables in plain text, so `docker inspect` on the host shows them.

The key lies next to the database in `AVEN_DATA`. Encryption protects a database file or backup that leaves the server without the key. It does not protect against someone with root on the server.

There is no way to recover variables without the key. If `master.key` is lost, restore it from your copy.

### Upgrading to encrypted variables

Copy `master.key` to a place outside the server first. On a terminal, `install-server.sh` asks whether you have done this before it stops the server, and stops unless you confirm. With `--yes` or without a terminal it prints the warning and continues. When you upgrade from the dashboard, the warning is at the top of the release notes. After the upgrade, the dashboard reminds server owners until they dismiss it or delete the plaintext copy.

Older versions stored variables as plain JSON. The first start of a version with variable encryption converts them:

1. It writes a copy of the database to `backups/aven-pre-encryption-<time>.db` in `AVEN_DATA`. This needs free disk space for one more copy of the database. If the copy fails, the server stops with an error and the database stays as it was.
2. It encrypts all rows in one transaction. If that fails or is interrupted, nothing is changed and the next start tries again.
3. It rewrites the database file with `VACUUM` and empties the write-ahead log, because old plain text can remain in free pages. This needs temporary space of up to about twice the size of the database. If it fails, the server still starts, logs a warning and tries again at the next start.

Databases larger than 512 MiB skip the third step so that startup stays short, and the server logs a warning at each start. Do it yourself at a convenient time:

```sh
sudo systemctl stop aven-server
sudo sqlite3 /var/lib/aven/aven.db "VACUUM; UPDATE variable_encryption SET scrub_pending=0; PRAGMA wal_checkpoint(TRUNCATE);"
sudo systemctl start aven-server
```

**Delete the plain text copies.** `aven-pre-encryption-*.db`, the installer's `aven-pre-upgrade-*.db` and any older backup still contain variables in plain text. Keep them until you are sure you will not go back, then delete them here and in the places you copied them to. *Admin → Owner · DB backups* marks the `aven-pre-encryption-*` copies. Deleting a file does not erase the disk blocks it used. If the disk itself was exposed, change the affected secrets.

**Going back to an older version.** Versions without variable encryption cannot read the new format. They refuse to start with an encrypted database and report `variables are encrypted: this aven-server is too old for this database`. Stop the server and put back the copy from before the upgrade together with the old binary:

```sh
sudo systemctl stop aven-server
sudo cp -p /usr/local/bin/aven-server.prev /usr/local/bin/aven-server
sudo rm -f /var/lib/aven/aven.db-wal /var/lib/aven/aven.db-shm
sudo cp -p /var/lib/aven/backups/aven-pre-encryption-<time>.db /var/lib/aven/aven.db
sudo systemctl start aven-server
```

Everything changed in Aven after the upgrade is lost, so do this soon after the upgrade or not at all.

If `aven-server` is the Docker container from [Aven on Aven](aven-on-aven.md) (label `aven.self=server`), the installer refuses to continue. Upgrade that container by deploying the `aven-server` service. Do not run the systemd unit and that container against the same data directory.

### Upgrading from Keel

Aven 0.5.0 uses Aven names for server state, agent units, Docker resources and private DNS. Check every region node. Earlier Aven installers also created `keel-agent.service`. If the server is upgraded first, these agents keep their installed binary until you migrate each node and run the new installer.

On a region node that runs `keel-agent.service` from an earlier Aven installer, run the upgraded main server's `install-agent.sh --server <url>` or `install-server.sh` as a region server. The installer moves the agent itself, with no token. It downloads and verifies the new binary and stops `keel-agent.service`. It then moves `/etc/keel-agent`, `/var/lib/keel-agent` and any unit drop-ins to the Aven paths, renames `KEEL_*` settings in `agent.env` to `AVEN_*` and starts `aven-agent.service` with the same credentials. Containers and the proxy keep running, and only the agent restarts, as it does for an update. If `aven-agent` does not start steadily, the installer restores `keel-agent.service`, its files and the previous binary. It refuses to move the agent while Keel containers, `keel-proxy` or only the `keel` bridge network remain on the node, or while the Aven agent paths already hold files. Steps 1 and 2 below cover such nodes and the main server.

1. Back up application data. Stop the old server and agents, and stop workloads writing to any volume you plan to copy. Back up the entire control-plane data directory, including `master.key`, `session.key` and the agent CA. If the database is `keel.db`, move it to `aven.db` and give any `-wal` and `-shm` files the same new basename. Use `/var/lib/aven` or set `AVEN_DATA` to the actual directory.
2. Move the server env file to `/etc/aven/aven.env` and rename platform settings from `KEEL_*` to `AVEN_*`. Disable the old systemd units. For a region node the installer cannot move, disable `keel-agent.service` and move `/etc/keel-agent` and `/var/lib/keel-agent` to `/etc/aven-agent` and `/var/lib/aven-agent`. Preserve credentials and permissions. In `agent.env`, rename any `KEEL_*` settings to `AVEN_*` and update paths, including the CA file.
3. On the control plane and each region node where `keel-proxy` is running, run `docker stop keel-proxy` to release its HTTP and HTTPS ports. Keep its certificate volume. If it uses `keel-caddy-data`, copy the contents to `aven-caddy-data` with ownership and permissions intact.
4. For Docker resources with Keel names or only Keel labels, create the corresponding Aven resources. Attach replacement application volumes at the same mount paths and copy their data before starting the workloads. Change `.keel.internal` in connection strings and stored HA member addresses to `.aven.internal`. For Redis HA, update the Sentinel group to `aven` in the saved configuration and service start commands. For PostgreSQL PITR that still writes to `keel-pitr/wal`, move outstanding WAL files and update `archive_command` to use `aven-pitr/wal`.
5. Start the 0.5.0 server. On each migrated region node, run the updated server's `install-agent.sh --server <url>` once. It reuses the saved credentials and starts `aven-agent.service`. Redeploy the affected services and verify their data, connectivity and IPv6 egress rules. Retire old resources and any `keel:egress6:` rules after checking the replacement rules.
6. Rename repo build files `keel.json` and `keel.toml` to `aven.json` and `aven.toml`. Move project IaC into `.aven/aven.*` and update TypeScript imports to `defineAven` from `./aven-iac.mjs`. Rename `.keelignore` to `.avenignore` before the next `aven up`. Sign in again if you used the old cookie, replace scoped `keel_` tokens, and update webhook and tracing integrations to `X-Aven-*`. For OAuth clients with a `keel_client_` ID, register a new client with the same redirect URIs, update its credentials and authorize it again. For pending SAML domain verification, save the domain list again and publish the new TXT value at `_aven-sso-verification.<domain>`. Update branch protection that requires `keel/<service>-<environment>` to require `aven/<service>-<environment>`.

## 9. Adding servers

Other servers run `aven-agent`, which connects out to `aven-server` over HTTPS. The agent does not listen for the dashboard. In *Admin → Server nodes → Add node* (Korean: *어드민 → 서버 노드 → 노드 추가*) create a join token, then on the new server (with Docker installed):

```sh
curl -fsSL https://aven.example.com/install-agent.sh -o install-agent.sh
less install-agent.sh
sudo sh install-agent.sh --server https://aven.example.com
```

On a new node, enter the join token at the prompt. After migrating an enrolled node, this command reuses its saved credentials.

The server installer can do the same. Run `install-server.sh` on the new server and answer **Region server** to "What is this server?". It asks for the main server URL, the join token, and an optional private address, installs Docker if you want, and then runs the main server's `install-agent.sh`. For an unattended first install, export the join token as `AVEN_JOIN_TOKEN` in the automation environment and run the saved server installer on the region host.

```sh
sh install-server.sh --yes --server https://aven.example.com
```

For Windows Server, create the Linux region VM with the [Hyper-V region guide](windows-hyperv-region.md); the Aven node page can control the paired VM's power. The same guide explains how an instance admin disconnects the host and how to uninstall the controller on Windows.

The token is single-use. The default lifetime is 1 hour. The API accepts `ttl_s` from 60 to 86400. The agent creates its own key and receives a certificate from Aven's internal CA. The token line is removed from `/etc/aven-agent/agent.env` after `credentials.json` appears. The installer waits up to 60 seconds for that file, then checks that `aven-agent` is still active and has not restarted. Re-running the same command later upgrades the binary and keeps the credential. To join a different main server, run `install-agent.sh` with `--reenroll` and a new token.

`AVEN_PUBLIC_URL` on the main server has to be `https://` before a token can be created. Otherwise the API returns 503 and names `AVEN_PUBLIC_URL`. The agent does not follow HTTP redirects during enrollment, so the URL has to be the one that serves `/api/agent/enroll` directly.

If the servers share a private network (WireGuard, Tailscale), set `AVEN_PRIVATE_ADDRESS` to that address on each one, including the main server's `/etc/aven/aven.env`. The region installer writes `AVEN_PRIVATE_ADDRESS` into `/etc/aven-agent/agent.env` when you give it one. The mesh gateway then listens on that address only, port 7443 (`AVEN_MESH_PORT`).

<a id="gpu-nodes"></a>

### GPU nodes

Services can use NVIDIA GPUs on the main server and on region servers. On each GPU server:

1. Install the NVIDIA driver and the [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run `sudo nvidia-ctk runtime configure --runtime=docker` and restart Docker. Restarting Docker interrupts the containers on that server.
2. Check Docker itself: `docker run --rm --gpus all ubuntu nvidia-smi`.
3. On a region server, run `sudo systemctl restart aven-agent`. The agent reports GPUs when it connects, so do this after every driver or GPU change.

The node page then lists the GPUs. Click **Add GPU** under *Settings → Replica limits* and choose how many the service gets, or set `gpu_count` through the API.

- Docker does not reserve GPUs. Containers on one node share them, and two services with one GPU each usually get the same one.
- A rolling deployment starts the new container while the old one still holds GPU memory. If the model does not fit twice, stop the service before you deploy.
- AMD and Intel GPUs, choosing a GPU by ID, and GPU usage metrics are not supported.

#### VRAM and usage limits

The **VRAM** and **GPU usage** sliders divide one GPU between services. They use [NVIDIA MPS](https://docs.nvidia.com/deploy/mps/index.html), which needs a Volta or newer GPU. Create this unit on the GPU server and run `sudo systemctl enable --now aven-nvidia-mps`:

```ini
# /etc/systemd/system/aven-nvidia-mps.service
[Unit]
Description=NVIDIA MPS for Aven GPU limits
Before=docker.service

[Service]
Type=forking
RuntimeDirectory=nvidia-mps nvidia-mps/pipe nvidia-mps/shm
LogsDirectory=nvidia-mps
Environment=CUDA_MPS_PIPE_DIRECTORY=/run/nvidia-mps/pipe
Environment=CUDA_MPS_LOG_DIRECTORY=/var/log/nvidia-mps
BindPaths=/run/nvidia-mps/shm:/dev/shm
ExecStart=/usr/bin/nvidia-cuda-mps-control -d
ExecStop=/bin/sh -c 'echo quit | /usr/bin/nvidia-cuda-mps-control'

[Install]
WantedBy=multi-user.target
```

This setup has not been tested on a real GPU yet. After the first deployment, run `echo get_server_list | sudo env CUDA_MPS_PIPE_DIRECTORY=/run/nvidia-mps/pipe nvidia-cuda-mps-control` while the app uses the GPU. It should print a server PID; if it prints nothing, the limits are not in effect.

- Aven does not start a limited container while the unit is stopped, because CUDA would otherwise run without limits. If the unit restarts, redeploy the limited services so they connect again.
- Limited containers have to run as root, because the MPS server accepts only its own user.
- Limited containers share one `/dev/shm`, and a fatal GPU fault in one can stop the others on that GPU. Use separate GPUs for services that do not trust each other.
- Services without limits do not use MPS and can still fill the GPU.

<a id="uninstall-and-roll-back"></a>

## Uninstall and roll back

Run the 0.5 installer with `sh install-server.sh --uninstall` on the host to remove the detected server or agent, its systemd unit, binaries and the `aven-proxy` container. Main-server settings, data and proxy volumes are kept. Agent removal deletes its environment file, CA copy and node credentials even without a purge. Rejoining requires a new token. In custom download directories the installer removes only its own binaries. App containers, app volumes, Docker and Railpack are preserved with either mode.

Before a main-server purge, back up the database and `master.key` outside the data directory. `sh install-server.sh --uninstall --purge` additionally removes the Aven settings files and asks Docker to remove the proxy volumes and `aven` network. The only eligible data directory is the physical `/var/lib/aven`, with a regular, non-symlink `aven.db`. The installer preserves the directory if `keel.db`, `keel.db-wal` or `keel.db-shm` is present, even alongside `aven.db`. `/var/lib/keel`, custom paths and directories reached through symlinks are preserved.

Before uninstalling a container-managed main server, back up its data and remove any Aven-on-Aven server containers, including stopped ones. Purge also checks for stopped Keel server containers that still mount the settings or data it would remove. See [Aven on Aven operations](aven-on-aven.md#operations).

On a terminal, confirm the uninstall and, for a main-server purge, type `delete`. Without a terminal, uninstall requires `--yes`. Passing `--yes` skips both prompts even on a terminal.

To remove the main-server unit, binaries and proxy by hand, run the following commands.

```sh
sudo systemctl disable --now aven-server
sudo docker rm -f aven-proxy
sudo rm -f /usr/local/bin/aven-server /usr/local/bin/aven-server.prev /usr/local/bin/aven /etc/systemd/system/aven-server.service
sudo systemctl daemon-reload
```

`/etc/aven/aven.env` contains the admin password and the GitHub webhook secret. `/var/lib/aven` contains `aven.db` and `master.key`. Delete those two directories only after you have a copy you are willing to lose, or when you are sure you do not want the control plane back. The proxy volumes `aven-caddy-data`, `aven-caddy-config`, and `aven-proxy-wake` hold certificates and the proxy's sockets. `docker volume rm` of those three drops the certificates. The Docker network `aven` can be removed with `docker network rm aven` after the containers on it are gone. App containers and their volumes are labeled for Aven and are not removed by the commands above.

A region server:

```sh
sudo systemctl disable --now aven-agent
sudo rm -f /usr/local/bin/aven-agent /etc/systemd/system/aven-agent.service
sudo rm -f /etc/aven-agent/agent.env /etc/aven-agent/ca.pem /var/lib/aven-agent/credentials.json
sudo systemctl daemon-reload
```

That node's `aven-proxy`, if the agent started one, is a separate container. `docker rm -f aven-proxy` removes it. Containers the agent started for your services stay until you remove them.

Rolling back an upgrade, without uninstalling, is [Roll an upgrade back](#8-backups-and-upgrades).

## 10. Cloudflare (optional)

If your domains are on Cloudflare, Aven can keep their DNS pointed at the nodes that run each service. Open *Admin → Owner · Cloudflare*, paste an API token, press **Test connection**, save it and turn the integration on.

- **Token**: create it in Cloudflare under *My Profile → API Tokens* with *Zone · DNS · Edit*; for Load Balancing also *Zone · Load Balancers · Edit* and *Account · Load Balancing: Monitors and Pools · Edit*. The token is stored encrypted with the server's master key and is never shown again.
- **What is managed**: service domains in the zones you list. At least one zone is required; an empty list does not turn the integration on and does not sync. A host is published only when it is a generated domain (under the service base domain), the server's own public host, or a custom domain whose ownership was verified by a TXT record, a Cloudflare API token, or a pre-existing legacy claim. A DNS or HTTP check is not enough: the A/AAAA records Aven creates would satisfy those checks. Hosts served by one node get A/AAAA records for that node. Hosts whose replicas run on several nodes get a Cloudflare load balancer with one pool per node and a TCP 443 health monitor; with every pool's location set it uses proximity steering (nearest node), otherwise dynamic latency. Without a Load Balancing subscription (method *Auto*) those hosts get A/AAAA records for every serving node instead (round-robin). Wildcard hosts are left alone unless wildcard sync is turned on, and even then only a wildcard that meets the ownership rule above is published. Disconnected nodes are taken out of records within about a minute; the load balancer's monitor does the same for pools.
- **Node location**: the node label `geo=<latitude>,<longitude>` (for example `geo=37.57,126.98`), set in *Admin → 서버 노드 → 라벨*. It becomes the pool's coordinates.
- **Proxy**: off by default (orange cloud). Turn it on only for zones you mean to proxy. Nodes still get their own Let's Encrypt certificates. Off means DNS only, with a TTL of 60 s for records and 30 s for load balancers.
- **Safety**: Aven only changes records, load balancers, pools and monitors it created (comment or description `aven:managed <id>`). If a name already has an A, AAAA or CNAME record or load balancer that Aven did not create, the host is skipped and shown as a conflict. Cloudflare tunnel nodes and nodes without a public address are never added. Sync waits until Aven has built proxy routes at least once, so a failed startup cannot delete records. If one sync would delete more than 10 managed items, or more than half of them once at least 5 would be removed, it skips those deletions, logs a warning and shows it on the sync status. *Delete what Aven created in Cloudflare* still removes all of them.
- **Turning it off** stops syncing and leaves everything in Cloudflare as it is. *Delete what Aven created in Cloudflare* removes Aven's records, load balancers, pools and monitors.

Hosts served by several nodes also need port 80 open between the nodes: each node passes Let's Encrypt HTTP-01 challenges it did not start to the next node that serves the host, so every node can get its certificate.

## Troubleshooting

If an installation step fails after changes begin, the installer checks local logs and saves a private report to `/var/log/aven-install-*.log` when possible. It has standard version numbers, role, first install or upgrade, failed step, CPU architecture, Linux distribution and version, the result of each server check (for example `port-443-tcp=fail`), codes for the causes found in the logs (for example `port-in-use`), the error message, and the last lines of the failed step, `docker info` and the `aven-server` or `aven-agent` journal. Before it is saved, the values in `/etc/aven/aven.env` and the agent settings, the host name, and anything that looks like a password, token, key, e-mail address, IP address or host name with two or more dots are replaced with `[redacted]`, `[email]`, `[ip]` or `[host]`. Proxy logs are not included. On a terminal you can inspect it with *Show the report first* and choose whether to send it to `report.aven.turin.my`. Sending is opt-in. `--report` sends the report without prompting, and `--no-report` keeps it local. Unattended runs keep it local by default.

- **Port 80 or 443 is in use.** Preflight reports the listener when possible. Free the port before retrying. If you continue with the port occupied, `journalctl -u aven-server` can show `start the proxy:` and `ports AVEN_HTTP_PORT/AVEN_HTTPS_PORT, default 80/443, must be free`. Check TCP listeners with `ss -Htlnp` and UDP with `ss -Hulnp`. If another proxy owns 80/443, configure `AVEN_HTTP_PORT` and `AVEN_HTTPS_PORT` on a free pair and set `AVEN_PROXY_BIND=127.0.0.1`. If that proxy terminates TLS, set `AVEN_TLS=off` and forward to the ports you chose. Restart `aven-server`.
- **DNS has not propagated, or a certificate is not issued.** After a first install the installer resolves the dashboard host and a random name under the base domain, then, if the dashboard host resolves, requests `https://<host>/api/cli/downloads` for up to 90 seconds, which starts issuance. It reports which part failed and never fails the install for it. A check from the server itself can fail behind NAT without hairpin routing; try the URL in a browser. After DNS points at this server, the first HTTPS request for a concrete name triggers issuance. `docker logs aven-proxy` shows ACME errors. Ports 80 and 443 have to be reachable from the internet, not only from the host. A name that resolves to the wrong address, or an AAAA that this host does not answer, fails the challenge for clients that use that address. There is no wildcard certificate for `*.example.com` itself.
- **Docker permission or a stopped daemon.** The installer runs `docker info` as root. A permission failure says `cannot use its socket` and includes the `docker info` text. A stopped daemon says `not running` and the same text. `systemctl status docker` distinguishes "inactive" from a socket error. The unit runs `aven-server` as root. Starting the binary yourself as another user fails with `docker is not reachable` and `may this user use its socket?` unless that user can open the Docker socket. Rootless Docker is not what the unit file sets up.
- **Firewall or IPv6.** Publishing a port with Docker does not pass through ufw's INPUT chain. The env example says the same about TCP-proxy ports: a rule has to go in the `DOCKER-USER` chain if you want the host firewall to see it. A cloud security group in front of the machine is separate and does block 80/443. The default publish is `80:80` and `443:443` plus `443/udp`, on every interface Docker binds. If the host has no working public IPv6, do not advertise an AAAA for it. Per-domain IPv6 addresses are optional (`AVEN_IPV6_POOL`) and are not required for the first certificate.
- **The agent does not connect.** On the new machine, `systemctl status aven-agent` and `journalctl -u aven-agent`. The installer exits with `the agent did not join within 60s` when `/var/lib/aven-agent/credentials.json` never appears, and says the token may be invalid or expired. The agent log shows `enrollment HTTP 401`. The API body for that status is `invalid join token` (the token is not 64 characters) or `invalid or expired join token`. The agent records the status code, not that body. Create a new token. The main server must be reachable from the agent at the `https://` URL you passed (`curl -fsSI https://aven.example.com/install-agent.sh` from that machine). A redirect is not followed. Docker on the agent machine has to answer `docker info`. After enrollment, a later disconnect is logged as `disconnected from server; containers keep running` and the agent retries. The node is shown offline until that WebSocket is back. No inbound port is required on the agent machine for this connection.
- **`AVEN_ADMIN_PASSWORD must be set to at least 8 characters`:** set that in `/etc/aven/aven.env` and restart. The installer rejects a password shorter than 8 characters, and rejects tabs, line breaks, quotes, backslashes, `$`, backticks, and spaces, because the value is one line of the env file.
- **Builds fail with `railpack을 찾을 수 없습니다 (AVEN_RAILPACK_BIN)`:** install Railpack to `/usr/local/bin/railpack` or set `AVEN_RAILPACK_BIN`.
- **A domain with basic auth answers `503 authentication is misconfigured`** (or refuses every password on a node with an older agent): its stored password is missing or unreadable, so Aven blocks the domain. `journalctl -u aven-server` shows `basic auth has no usable password` with the host. The dashboard marks the domain under the service's networking settings. Save the basic auth password again, or remove basic auth to make the domain public. Earlier versions served such a domain without a password, so check who could reach it before the upgrade.
- **Signing in over plain HTTP on a LAN** (evaluation only): set `AVEN_INSECURE_COOKIE=1`. Session cookies are `Secure` by default. The installer sets this itself when the dashboard URL is `http://localhost`.

## Known limitations

These match the code and the [feature stability](feature-stability.md) table.

- The control plane is one SQLite database on the main server. There is no second control-plane replica in this tree.
- This tree has no git receive-pack server. Push deploys use webhooks from GitHub, GitLab, Gitea or Forgejo.
- App sleeping, cron schedules, the web dashboard, Cloudflare Tunnel ingress, and the AI assistant are experimental. The table says why. The dashboard is the UI you install. It has no component or end-to-end tests under `web/`.
- Certificate alerts (`domain.cert_expiring`, `domain.cert_invalid`) cover custom domains whose DNS points straight at a node, and generated domains served by several nodes. Domains behind the Cloudflare proxy or a tunnel, wildcard domains, generated domains on a single node, domains with TLS `off` or `internal`, stopped services, and the dashboard's own address are not covered. Add those to your own monitoring. Details are in [the API reference](api-v1.md#notifications-metric-alerts-and-usage).
- Off-host server backups cover the control plane only, and they do not run until an instance owner turns them on.
- Logical backups and PITR do not run until you turn them on. PITR here is Postgres WAL and MySQL binlog, not every database.
- The installer can only tell whether a DNS name resolves to an address on this server's own network interfaces. Behind NAT or a cloud public IP it cannot confirm it and only says so.
- Certificates are issued on the first handshake for each hostname, and only if 80 and 443 are reachable. The installer sends that first request for the dashboard name only.
- `aven-server` on Aven (the self-upgrade container) is privileged and mounts the Docker socket. That path is documented in [Aven on Aven](aven-on-aven.md), and it is optional.
