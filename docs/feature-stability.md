# Feature stability

[Documentation index](overview.md) · [한국어](feature-stability.ko.md)

**Stable** means the feature is described for operators in this repository and has dedicated tests here. **Experimental** means that bar was not met. The reason is in the last column. Either label can change, and a Stable feature can still move between releases.

| Feature | Label | Why |
| --- | --- | --- |
| Single-server install (`aven-server`, Docker, Caddy proxy) | Stable | [`install-server.sh`](../install-server.sh), [docs/self-hosting.md](self-hosting.md), `internal/selfhost/*_test.go` |
| Extra servers (`aven-agent`) and the private mesh | Stable | Self-hosting guide, “Adding servers”; `internal/agent/*_test.go`, `internal/deploy/mesh_test.go` |
| GitHub push-to-deploy and pull-request previews | Stable | `internal/api/github_preview_test.go`, `internal/watch/watch_test.go` |
| GitLab, Gitea and Forgejo push-to-deploy, deploy webhooks | Experimental | Handlers, policies and commit pinning are tested in `internal/api/gitforges_test.go` and `internal/deploy/gitpush_test.go` with constructed payloads. No test runs against a real Git server. |
| Dockerfile and Railpack builds | Stable | `internal/node/railpack_test.go`, `internal/config/config_test.go` |
| Image services, Compose, templates, functions, `aven up` | Stable | `internal/compose/compose_test.go`, `internal/api/templates_test.go`, `internal/api/functions_test.go`, `internal/agent/extra_test.go` (`TestSourceUploadExtractsSafely`) |
| Environments, variable references, sealed variables, config as code | Stable | `internal/vars/vars_test.go`, `internal/api/sealed_test.go`, `internal/config/config_test.go` |
| One-click Postgres, MySQL, MariaDB, Redis, MongoDB, and S3-compatible buckets | Stable | `internal/catalog/catalog.go` and its tests, `internal/api/bucket_test.go` |
| Data browser | Stable | `internal/api/dbdata_test.go`, `internal/api/dbdata_edit_test.go` |
| Restore verification of logical backups (main server only) | Experimental | [docs/api-v1.md](api-v1.md#restore-verification-restore-history-and-missing-backup-alerts); `internal/deploy/dbverify_test.go` |
| Off-host server backups and offline restore | Experimental | `internal/serverbackup/serverbackup_test.go`, `internal/api/serverbackups_test.go` and `cmd/aven-server/restore_test.go` cover backup, restore and failures against a fake S3. Nothing tests a real S3 service or a full server loss. |
| Logical backups and PITR (Postgres WAL, MySQL binlog) | Stable | [docs/cli.md](cli.md) `aven pitr`; `internal/agent/dbbackup_test.go`, `internal/api/dbpitr_test.go` |
| PgBouncer, Postgres major upgrades, database HA | Stable | `internal/api/postgres_test.go`, `internal/catalog/ha_test.go`, `cmd/aven/ha_test.go` |
| Domains, automatic TLS, path rules, redirects, basic auth, wildcards | Stable | `internal/proxy/caddy_test.go` (`TestPathRulesOrdering`, `TestRedirectAndAuthAndTrust`, `TestBuildWildcardAutoTLS`) |
| [Aven login in front of a domain](app-login.md) | Experimental | `internal/applogin/gate_test.go`, `internal/api/applogin_test.go`, `internal/proxy/applogin_test.go`. The test against a running Caddy needs `AVEN_CADDY_BIN`. |
| Per-domain IPv6 and TCP proxies | Stable | `internal/deploy/ipv6addr_test.go`, `internal/deploy/ports_test.go` |
| Private DNS between services | Stable | `internal/deploy/privatedns_test.go` |
| Edge cache and WAF rules | Stable | `internal/api/edge_test.go`, `internal/proxy/edge_test.go` |
| Cloudflare Tunnel ingress | Experimental | The ingress mode is stored and validated in `internal/api/domainstate_test.go`. No test starts a tunnel. |
| Replicas, autoscaling, rollbacks, deploy overlap | Stable | `internal/deploy/scale_test.go`, overlap settings in `internal/api/batch2_test.go` |
| NVIDIA GPUs for services (`gpu_count`, `gpu_memory_mb`, `gpu_percent`) | Experimental | `internal/deploy/gpu_test.go`, `internal/compose/gpu_test.go`. No test starts a container on a real GPU. |
| Continuous health checks of running replicas | Experimental | `internal/deploy/liveness_test.go` covers detection, recovery and the restart limit with fake nodes. No test runs against real containers. |
| Moving a volume onto another node | Stable | `internal/deploy/remote_test.go` (`TestCopyVolumesCopiesDataAndReportsOldLocation`) |
| App sleeping (wake on the next request) | Experimental | Implemented in `internal/deploy/sleep.go`. Config parsing is tested. No test covers the idle-sleep and wake path. |
| Cron schedules | Experimental | Expressions are parsed and stored (`internal/cronx/cron_test.go`, API tests). No test was found that fires a scheduled run. |
| Image auto-updates | Stable | `internal/deploy/imageupdates_test.go` |
| Logs, metrics, tracing, alerts | Stable | `internal/tracing/tracing_test.go`, `internal/alerts/alerts_test.go`, `internal/metrics/` |
| Workspaces, roles, access groups, audit log | Stable | [docs/permissions.md](permissions.md), `internal/store/permissions_test.go`, `internal/api/access_controls_test.go` |
| Passkeys, TOTP, enforced 2FA | Stable | `internal/api/mfa_test.go`, `internal/store/mfa_test.go` |
| SAML SSO | Stable | `internal/api/saml_test.go` |
| OAuth 2.0 / OpenID Connect provider | Stable | [docs/api-v1.md](api-v1.md), `internal/store/oauth_test.go`, `internal/api/oauth_test.go` |
| CLI, HTTP API, GraphQL, MCP | Stable | [docs/cli.md](cli.md), [docs/api-v1.md](api-v1.md), `internal/api/graphql_test.go`, `cmd/aven/mcp_test.go` |
| Infrastructure as code | Stable | `internal/deploy/configapply_test.go`, `internal/iac/` |
| Feature flags | Stable | `internal/api/featureflags_test.go`, `sdk/index.test.ts` |
| Sandboxes | Stable | `internal/api/sandboxes_test.go` |
| Dokploy import | Stable | `cmd/aven/importdokploy_test.go` |
| Aven on Aven (self-upgrade) | Stable | [docs/aven-on-aven.md](aven-on-aven.md), `internal/deploy/selfhost_test.go`, `internal/api/selfservice_test.go` |
| AI assistant (bring your own model) | Experimental | Settings and tool calls are documented in [docs/api-v1.md](api-v1.md). That page lists limits. Secrets are redacted from logs and other text sent to the model on a best-effort basis, so some can still get through. There is no service creation. |
| Web dashboard | Experimental | English and Korean UI sources and the [screenshots](screenshots.md) are in the tree. `web/` has no automated component or end-to-end tests. |
