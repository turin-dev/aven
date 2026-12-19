# Quick start

[Documentation index](overview.md) · [한국어](quick-start.ko.md)

The Linux installer is [`install-server.sh`](../install-server.sh). One command starts the install. It still needs a machine you operate, Docker, and, for automatic TLS, a domain whose DNS you control. You pay for the server and for the domain. This repository does not charge a usage fee.

A native Windows service on Windows 10/11 is a different path: [Windows host guide](windows-native.md). Windows Server editions are not supported by Docker Desktop. The steps below are the Linux path.

To use Windows Server as a region host, run an Ubuntu VM under Hyper-V and follow the [Windows Server region guide](windows-hyperv-region.md).

### What you need

On a first install, a failed preflight check stops setup by default. On a terminal you can choose to continue. `--skip-checks` lets an unattended install continue and still prints the findings. `--yes` alone keeps the checks in force.

- **Machine.** Linux, amd64 (`x86_64`) or arm64 (`aarch64`), with systemd (`systemctl`, and `/run/systemd/system`). `curl`, `tar`, and `sha256sum` or `openssl`.
- **Docker.** The daemon must answer `docker info` as root. The systemd unit runs `aven-server` as root. If Docker is missing, confirm the offer to install it from get.docker.com or pass `--install-docker`. An unknown Docker Engine version or one identified as older than 20.10 produces a warning.
- **Memory and disk.** Preflight fails below 512 MiB of total RAM or 2 GiB of free space on the filesystem containing `/var/lib` or the Docker data root, when available. At or above those minimums, less than about 1 GiB of RAM or 10 GiB of free space triggers a warning. Allow space for app images, builds and database volumes.
- **Main-server ports.** The `caddy:2-alpine` proxy needs 80/tcp, 443/tcp and 443/udp (HTTP/3). When `ss` is available, a listener other than a recognized `aven-proxy` fails preflight. Without `ss`, the installer warns that the ports could not be checked. The dashboard API listens on `127.0.0.1:7070` by default.
- **A name and DNS, for automatic TLS.** An `https://` name for the dashboard, for example `aven.example.com`. For generated service hostnames, a base domain such as `apps.example.com`. Point them at this server before the first request that needs a certificate:

  | Name | Type | Value |
  | --- | --- | --- |
  | `aven.example.com` | A and/or AAAA | this server's public address |
  | `*.apps.example.com` | A and/or AAAA | the same address |

  Each concrete hostname gets its own certificate on the first TLS handshake (HTTP-01 or TLS-ALPN). Aven does not request one certificate for the wildcard name itself. Ports 80 and 443 have to be reachable from the public internet. The base domain you type becomes `AVEN_BASE_DOMAIN`.

  With no domain, the installer can serve the dashboard only at `http://localhost:7070` on that machine.

More than one server is optional. Extra machines need Docker and must reach the main server over HTTPS. For traffic between services on different machines, the mesh listens on each configured private address on port 7443 by default (for example over Tailscale or WireGuard).

Before upgrading to 0.5.0, follow the [Keel migration steps](self-hosting.md#upgrading-from-keel) on the main server and each region node. On any host still running `keel-proxy`, run `docker stop keel-proxy` before starting the new server or agent. Keep its certificate volume. If it uses `keel-caddy-data`, copy the contents to `aven-caddy-data` with ownership and permissions intact.

### Read the script, then run it

To install this checkout on the main server, [build it with `make all`](build-from-source.md), review `install-server.sh` and run `sh ./install-server.sh --from-dir "$PWD"` from the repository root. For the published release, use the following commands in a separate directory.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh          # or: sh install-server.sh --help
sh install-server.sh
```

Run that as a normal user. The script starts itself again with `sudo`. Piped into `sudo sh`, sudo-rs (the default sudo since Ubuntu 25.10) keeps the script in the background of the terminal, where it cannot ask questions, and it stops unless `--yes` is set.

On a terminal, choose English or Korean first, or set `--lang en` or `--lang ko`. Then choose the main server (dashboard and API) or a region server. For the main server, enter a dashboard URL or press Enter for localhost. With a public URL, choose the base domain and optionally provide a Let’s Encrypt email. Set the `admin@local` password or press Enter to generate one. Review the checks and the install summary before confirming. When downloading a release, the installer verifies its checksum before installing the files below.

For an unattended main-server install, use the same script. Add `--from-dir "$PWD"` when using the local build.

```sh
sudo sh install-server.sh --yes \
  --public-url https://aven.example.com \
  --base-domain apps.example.com \
  --acme-email you@example.com
```

### What a main-server install changes

- `/usr/local/bin/aven-server` and `/usr/local/bin/aven`
- Railpack at `/usr/local/bin/railpack`, unless you pass `--no-railpack` or `railpack` is already on `PATH` (the script's default Railpack release is v0.42.0)
- agent and CLI downloads in `/usr/local/lib/aven/`
- `/etc/systemd/system/aven-server.service`
- `/etc/aven/aven.env` (mode 0600) and `/etc/aven/aven.env.example`
- on first start, `/var/lib/aven` (`aven.db`, `master.key`, `session.key`, `logs/`), a Docker network named `aven`, and the `aven-proxy` container with volumes `aven-caddy-data`, `aven-caddy-config`, and `aven-proxy-wake`

A new region server asks for the main server’s HTTPS URL, a single-use join token and an optional private address. It checks memory, disk and Docker, then runs the main server’s `install-agent.sh`. This installs `/usr/local/bin/aven-agent`, writes `AVEN_*` settings to `/etc/aven-agent/agent.env` and enables `aven-agent.service`. The node credential goes in `/var/lib/aven-agent/credentials.json`.

If you upgrade the main server first, a node still running `keel-agent.service` keeps its installed binary. After migrating the unit, settings, CA and credentials on that node, download `install-agent.sh` from the upgraded main server and run `sudo sh ./install-agent.sh --server https://aven.example.com` once. It reuses the saved credentials and starts `aven-agent.service`.

### Check that it started

```sh
systemctl is-active aven-server
curl -fsS -o /dev/null http://127.0.0.1:7070/api/cli/downloads
docker ps --filter name=aven-proxy --format '{{.Names}} {{.Status}}'
```

The installer waits until that URL answers, then prints the dashboard URL and the password if it generated one. Sign in as `admin@local`. The English UI label is **Admin → Owner · Setup** (`/admin/?section=setup`). The Korean UI label is **어드민 → Owner · 초기 설정**.

Open a project, press **Add** on the canvas, and deploy a service. The [self-hosting guide](self-hosting.md) is the long version: every installer option, a manual install, backups and restore (including PITR), upgrades, uninstall, and the failure modes below.

### If it does not come up

- **Port 80 or 443 is taken.** The main-server preflight identifies the listener when possible. Free the port before retrying. If you override the check and the port stays occupied, the proxy can fail to start. Check `journalctl -u aven-server` for the error.
- **DNS or TLS warning.** After a first public install, the installer resolves the dashboard name and a random name under the base domain. If the dashboard name resolves, it requests HTTPS for up to 90 seconds to trigger and verify the certificate. A failed public check leaves the installation in place. Check DNS, inbound ports and `docker logs aven-proxy`.
- **Docker.** `docker info` has to succeed as root. "not running" and "cannot use its socket" are different errors. The second one is a permissions failure.
- **Firewall or IPv6.** Docker-published ports are not filtered by ufw's INPUT chain. A cloud firewall in front of the host still is. An AAAA record for an address this host does not answer on makes clients that prefer IPv6 fail while IPv4 works.
- **The agent does not join.** `journalctl -u aven-agent`. The join token is single-use. The default lifetime is 1 hour (the API accepts 60 seconds to 24 hours). `AVEN_PUBLIC_URL` on the main server has to be an `https://` URL.

If an installation step fails after changes begin, the installer checks local logs and saves a private error report to `/var/log/aven-install-*.log` when possible. It has the versions, role, failed step, check results, the error and the last lines of the logs, with passwords, tokens, keys, e-mail and IP addresses and host names removed. On a terminal you can inspect the report and choose whether to send it to `report.aven.turin.my`. `--report` opts in without prompting. `--no-report` keeps it local, which is also the unattended default. See [Troubleshooting](self-hosting.md#troubleshooting).

### Install by hand, or remove it

For a manual install, follow [steps 3–6 of the self-hosting guide](self-hosting.md#3-build). To remove a 0.5 server or agent, run `sh install-server.sh --uninstall` on that host using the 0.5 installer. It removes the service, binaries and `aven-proxy`. Main-server settings, data and proxy volumes are kept. On a region server, the agent credentials are removed and the node must enroll again. App containers and volumes, Docker and Railpack are kept even with `--purge`.

For a full main-server removal, first back up the database and `master.key` outside the data directory. `sh install-server.sh --uninstall --purge` also removes Aven settings and requests removal of the proxy volumes and `aven` network. The only eligible data directory is the physical `/var/lib/aven`, with a regular, non-symlink `aven.db`. If `keel.db`, `keel.db-wal` or `keel.db-shm` is present, the directory is kept. `/var/lib/keel`, custom data paths and symlinked directories are preserved. Only installer-owned binaries are removed from custom download directories.

On a terminal, confirm the uninstall. A main-server purge also requires typing `delete`. Without a terminal, uninstall requires `--yes`. Supplying `--yes` skips both prompts, even on a terminal. For upgrade rollback, restore the matching database, server binary and agent downloads as described in [Backups and upgrades](self-hosting.md#8-backups-and-upgrades).
