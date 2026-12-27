# How it works

[Documentation index](overview.md) · [한국어](architecture.ko.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.svg">
  <img alt="Aven architecture: the Internet reaches aven-proxy on each server; aven-server on the first server configures the proxy and runs services through the Docker API; aven-agent on extra servers connects back over mTLS, and services talk over a private mesh" src="assets/architecture-light.svg" width="900">
</picture>

- `aven-server` is a single Go binary with the dashboard embedded. It keeps its state in SQLite (`/var/lib/aven`), builds images with Docker and Railpack, and runs containers through the Docker API.
- `aven-proxy` is a Caddy container that Aven configures. It terminates TLS, routes domains to replicas on its own node and serves the edge features.
- `aven-agent` runs on additional servers, connects back to the server with a certificate and runs the same Docker operations there. Services on different nodes reach each other through an mTLS mesh on the private addresses you provide.

## Highlights

**Deploy**
- Services from GitHub repositories (Dockerfile or [Railpack](https://github.com/railwayapp/railpack), no Dockerfile needed), Docker images, Docker Compose files, templates, single-file functions or a local directory (`aven up`).
- Push-to-deploy with watch paths, wait-for-CI, commit statuses and pull request preview environments. Preview environments can post their status and URLs in a pull request comment.
- [Deploy protection](deploy-protection.md) per environment, with approvals and weekly freeze windows.
- Environments with variable references (`${{ db.DATABASE_URL }}`), shared and sealed variables, a raw editor and config as code (`railway.json`, `aven.json`).
- Pre-deploy commands, health checks, zero-downtime overlap, rollbacks, and image auto-updates. Cron schedules and app sleeping are implemented and marked experimental in the [feature stability table](feature-stability.md).

**Data**
- One-click PostgreSQL, MySQL, MariaDB, Redis, MongoDB and S3-compatible buckets, with volumes, a data browser and logical backups to S3.
- Point-in-time recovery, PgBouncer pooling, major version upgrades and high-availability clusters for PostgreSQL.

**Networking**
- Generated and custom domains with automatic TLS through a managed Caddy proxy, path rules, redirects, basic auth, [Aven login](app-login.md) and wildcard domains.
- IPv6 first: optional per-domain public IPv6 addresses, outbound IPv6 control and TCP proxies for databases and other raw TCP services, with an optional client IP allowlist per proxy.
- Private DNS names between services, also across servers over an encrypted mesh (Tailscale or WireGuard addresses).
- Edge caching, WAF rules and Cloudflare Tunnel ingress.

**Multiple servers**
- Add servers with a one-line agent install. Place services on a node, spread replicas across nodes, autoscale on CPU, memory or requests per second, and move services with their volumes.

**Observability**
- Build, deploy and runtime logs, HTTP and network flow logs, metrics, OpenTelemetry tracing, dashboards, metric alerts and notifications (webhooks, Slack, Discord, Telegram, email).

**Teams and security**
- Workspaces, projects and environments with roles, access groups, restricted environments and guardrails for allowed sources.
- Passkeys, TOTP, enforced 2FA, SAML SSO, an OAuth 2.0 / OpenID Connect provider ("Login with Aven"), API tokens, audit logs, usage and resource limits.

**Automation**
- `aven` CLI, REST and GraphQL APIs, an MCP server for AI tools, an optional AI assistant (bring your own model), infrastructure as code for whole projects, sandboxes and a feature flags SDK.
- `aven import dokploy` moves an existing Dokploy installation.

**Aven on Aven**
- The server manages itself: `aven-server` appears on the server owner's canvas, checks its repository for updates and upgrades itself from a deployment, with an automatic rollback if the new version is not healthy. Server settings are edited from the same panel. See [Aven on Aven](aven-on-aven.md).

## How this was built

Aven continues an earlier project named Keel. This public repository starts at the first Aven release (`755a737`, 2026-10-25) and does not include Keel's history.

Aven 0.5.0 retired the Keel settings, resource names and private DNS aliases. It uses `AVEN_*` settings, `aven.*` Docker labels and `<service>.<env>.aven.internal` for private DNS. Before upgrading an existing installation, follow the [Keel migration steps](self-hosting.md#upgrading-from-keel) on the main server and each region node.

AI coding agents were used substantially in development. Changes went through human review and testing.
