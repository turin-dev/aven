# Comparison

[Documentation index](overview.md) · [한국어](comparison.ko.md)

Railway, Coolify, and Dokploy are trademarks of their respective owners. Aven is not affiliated with these projects.

Aven cells come from this repository. Competitor cells come from the official pages linked under the table, checked on 2026-10-27. “Not documented” means those pages did not describe the feature. It is not a claim that the feature is missing.

| | Aven | Railway | Coolify | Dokploy |
| --- | --- | --- | --- | --- |
| Self-hosted | Yes. `aven-server` on your Linux host; more hosts run `aven-agent`. [^aven] | Hosted plans from Free through Enterprise. Enterprise adds Railway-managed dedicated hosts. An installer for your own servers is not documented. [^r-price] [^r-ent] | Yes. Self-hosted is the free edition. [^c-price] | Yes. Self-Hosted (OSS). [^d-diff] |
| Pricing model | No usage fees and no paid-feature gate in this repository. You pay for your own machines. [^aven] | Per-second CPU, memory, and volume usage, plus a plan fee. The Free plan is $0 with $1 of usage credit per month. [^r-price] | Self-hosted is free and includes all current and upcoming features. Cloud is $5/month for two servers, then $3/month per extra server. [^c-price] | Self-Hosted (OSS) is free. Cloud starts at $4.50/month per server. Enterprise is a license (contact). [^d-diff] |
| License | AGPL-3.0-only. [^a-lic] | The platform source is not published. The CLI is open source. [^r-cli] | Apache-2.0. [^c-lic] | Apache-2.0, except a `/proprietary` directory if present, which `LICENSE.MD` places under a separate proprietary license. [^d-lic] |
| SSO in the free tier | Yes. SAML SSO is in the core. [^a-sso] | No on the Free plan. SSO is listed for Enterprise and for committed spend. [^r-price] | Yes on self-hosted (the free edition), from v4.3.0. Coolify Cloud manages its own sign-in. [^c-sso] | No. SSO is Enterprise only. The OSS and non-Enterprise Cloud editions do not include it. [^d-diff] |
| Passkeys | Yes. WebAuthn passkeys for dashboard sign-in. [^a-pk] | Yes, as account MFA. The MFA page names no plan restriction. [^r-mfa] | Not documented for Coolify's own sign-in (2FA and SSO are). [^c-pk] | Yes, for panel sign-in. The Cloud plan table does not list them for Hobby. [^d-pk] |
| Multi-node | Yes. Additional servers join with `aven-agent`. [^a-nodes] | Horizontal replicas (plan limits) and geographic regions, on Railway's platform. Attaching your own servers is not documented. [^r-nodes] | Yes. Self-hosted can connect unlimited servers. [^c-price] | Yes. Multi-server / remote servers on the OSS edition. [^d-diff] |
| Preview environments | Yes. Pull-request environments. [^a-prev] | Yes. PR environments, created when a pull request opens and removed when it merges or closes. [^r-prev] | Yes. Pull-request and merge-request previews. [^c-prev] | Yes. GitHub pull-request previews, off by default. [^d-prev] |
| Managed databases | One-click Postgres, MySQL, MariaDB, Redis, MongoDB, and an S3-compatible bucket, on your servers. [^a-db] | Postgres, MySQL, Redis, and MongoDB templates. Railway provisions each one. HA is a conversion you turn on. [^r-db] | One-click Postgres, MySQL, MariaDB, MongoDB, Redis, Dragonfly, KeyDB, and ClickHouse, plus SQLite marked experimental, on your servers. [^c-db] | MySQL, PostgreSQL, MongoDB, Redis, and MariaDB, on your servers. [^d-feat] |
| PITR / backups | Postgres WAL and MySQL binlog PITR to backup storage, logical database backups, and a copy of Aven's own SQLite database. [^a-pitr] | Volume backups, and PITR for Postgres and MySQL, which you turn on. [^r-pitr] | Scheduled dumps (Postgres uses `pg_dump` / `pg_dumpall`) with optional S3. The Postgres guide says PITR is continuous WAL archiving you set up separately. [^c-pitr] | Manual and scheduled database backups. PITR is not documented. [^d-feat] |
| Git push deploy | Push webhooks for GitHub, GitLab, Gitea and Forgejo. This tree has no git receive-pack server. [^a-git] | GitHub autodeploy when the connected branch is pushed. [^r-git] | Deploy on push through a GitHub App, GitLab, or a repository webhook. [^c-git] | GitHub autodeploy on push. Webhooks for GitHub, GitLab, Bitbucket, and Gitea. [^d-git] |
| Dockerfile / buildpack / Nixpacks | Dockerfile and Railpack. Unknown `railway.json` keys such as `nixpacksPlan` are ignored. A Dokploy nixpacks build is imported as Railpack. [^a-build] | Railpack and Dockerfile. Heroku and Paketo buildpacks were retired in 2025, and the build docs no longer mention Nixpacks. [^r-build] [^r-bp] | Nixpacks, Dockerfile, Docker Compose, and static. Buildpacks are not among the documented build packs. [^c-build] | Nixpacks (the default), Railpack, Dockerfile, Heroku buildpacks, Paketo buildpacks, and static. [^d-build] |
| Web UI | Yes. Embedded dashboard, English and Korean. [^aven] | Yes. Project canvas and service settings. [^r-ui] | Yes. Dashboard. [^c-price] | Yes. Dashboard. [^d-diff] |
| CLI | Yes. `aven`. [^a-cli] | Yes. Railway CLI, documented as open source. [^r-cli] | Yes. `coolify`. [^c-cli] | Yes. `@dokploy/cli`. [^d-cli] |

[^aven]: This repository: [README.md](../README.md), [docs/self-hosting.md](self-hosting.md), [install-server.sh](../install-server.sh). A search of the Go sources and docs found no billing, price, or license-key gate.
[^a-lic]: [LICENSE](../LICENSE) and [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) (AGPL-3.0-only).
[^a-sso]: SAML routes in `internal/api/api.go`, [docs/permissions.md](permissions.md), [docs/cli.md](cli.md), tests in `internal/api/saml_test.go`.
[^a-pk]: `internal/api/auth.go`, `internal/api/mfa_test.go`, `internal/store/mfa_test.go`.
[^a-nodes]: [docs/self-hosting.md](self-hosting.md) (“Adding servers”), `internal/store/nodes_test.go`, `internal/deploy/mesh_test.go`.
[^a-prev]: `internal/api/github_preview_test.go`, `internal/store/preview_test.go`.
[^a-db]: `internal/catalog/catalog.go` (Postgres, MySQL, Redis, MongoDB), `internal/catalog/mariadb.go`, and the bucket service in [docs/cli.md](cli.md).
[^a-pitr]: `aven pitr` in [docs/cli.md](cli.md) (Postgres WAL, MySQL binlog), `internal/api/dbpitr_test.go`, `internal/agent/dbbackup_test.go`, and the server database backup in [docs/self-hosting.md](self-hosting.md).
[^a-git]: GitHub webhook setup in [docs/self-hosting.md](self-hosting.md), the others in [docs/git-webhooks.md](git-webhooks.md). No git receive-pack server showed up in the Go tree.
[^a-build]: [docs/self-hosting.md](self-hosting.md), `internal/config/config.go` (unknown keys including `nixpacksPlan` are ignored), `internal/dokploy/translate.go` (a nixpacks build is replaced by Railpack).
[^a-cli]: [docs/cli.md](cli.md), `cmd/aven`.

[^r-price]: [railway.com/pricing](https://railway.com/pricing) and [railway.com/enterprise](https://railway.com/enterprise), fetched 2026-10-27. The pricing page lists Free through Enterprise, per-second usage rates, and SSO under Enterprise and committed spend.
[^r-cli]: [docs.railway.com/cli](https://docs.railway.com/cli) (“The Railway CLI is open source”), fetched 2026-10-27.
[^r-mfa]: [docs.railway.com/access/multi-factor-authentication](https://docs.railway.com/access/multi-factor-authentication), fetched 2026-10-27. The page documents passkeys and does not name a plan.
[^r-nodes]: Replica limits on [railway.com/pricing](https://railway.com/pricing). Regions are listed on [docs.railway.com/deployments](https://docs.railway.com/deployments) (“Deploy to specific geographic regions”). Neither page describes attaching your own server.
[^r-prev]: [docs.railway.com/guides/preview-deployments-with-pr-environments](https://docs.railway.com/guides/preview-deployments-with-pr-environments), fetched 2026-10-27.
[^r-db]: [Postgres](https://docs.railway.com/databases/postgresql), [MySQL](https://docs.railway.com/databases/mysql), [Redis](https://docs.railway.com/databases/redis), and [MongoDB](https://docs.railway.com/databases/mongodb), fetched 2026-10-27.
[^r-pitr]: [docs.railway.com/volumes/point-in-time-recovery](https://docs.railway.com/volumes/point-in-time-recovery) (Postgres and MySQL) and the backup sections of the Postgres and MySQL pages above, fetched 2026-10-27.
[^r-git]: [docs.railway.com/deployments/github-autodeploys](https://docs.railway.com/deployments/github-autodeploys), fetched 2026-10-27.
[^r-bp]: [Heroku Buildpacks & Paketo deprecation notice](https://station.railway.com/feedback/important-heroku-buildpacks-paketo-de-8e60f54d), posted by Railway staff on 2025-01-13, fetched 2026-10-27. Railway retired both builders on 2025-02-21.
[^r-ent]: [docs.railway.com/maturity/enterprise](https://docs.railway.com/maturity/enterprise), fetched 2026-10-27 (“Your workloads run on dedicated Railway hosts for complete resource isolation”).
[^r-build]: [docs.railway.com/builds](https://docs.railway.com/builds), fetched 2026-10-27. The page documents Railpack and Dockerfiles. It does not mention Nixpacks or buildpacks.
[^r-ui]: Project canvas on the Postgres page and service settings on the autodeploy page, same fetches as above.

[^c-price]: [coolify.io/pricing](https://coolify.io/pricing), fetched 2026-10-27. Self-hosted is “Free forever” with “Full access to all features” and unlimited connected servers. Cloud is “$5 /month base price (connect 2 servers)” plus “$3 /month per additional server”.
[^c-lic]: [github.com/coollabsio/coolify `LICENSE`](https://github.com/coollabsio/coolify/blob/main/LICENSE) (Apache License 2.0), fetched 2026-10-27.
[^c-sso]: [coolify.io/docs/core/security/authentication/sso/overview](https://coolify.io/docs/core/security/authentication/sso/overview), fetched 2026-10-27. SSO is for self-hosted Coolify (v4.3.0+). The page says Coolify Cloud manages its own authentication.
[^c-pk]: Searched Coolify’s docs on 2026-10-27. Dashboard docs describe two-factor authentication ([disable 2FA manually](https://coolify.io/docs/troubleshoot/dashboard/disable-2fa-manually)) and SSO. [Pocket ID](https://coolify.io/docs/services/pocket-id) is a separate app you can deploy. No page was found that adds passkeys to Coolify’s own sign-in.
[^c-db]: [coolify.io/docs/databases](https://coolify.io/docs/databases), fetched 2026-10-27. The page lists the engines above and marks SQLite experimental.
[^c-pitr]: [coolify.io/self-host-postgres-with-backups](https://coolify.io/self-host-postgres-with-backups), fetched 2026-10-27. Scheduled backups are `pg_dump` / `pg_dumpall`. The page’s PITR question says that is a separate WAL-archiving setup.
[^c-prev]: [coolify.io/docs/applications/deployments/preview-deployments](https://coolify.io/docs/applications/deployments/preview-deployments), fetched 2026-10-27.
[^c-git]: [Automatic deployments](https://coolify.io/docs/applications/deployments/automatic-deployments), fetched 2026-10-27. Deploy on push is documented for a GitHub App, GitLab, and a repository webhook.
[^c-build]: [Deploy with Nixpacks](https://coolify.io/docs/applications/builds/nixpacks/deploy) and the `coolify` CLI `--build-pack` values `nixpacks`, `static`, `dockerfile`, `dockercompose` on [create deploy key](https://coolify.io/docs/cli/command-reference/commands/app/create-deploy-key), fetched 2026-10-27. Those pages do not list a buildpack builder.
[^c-cli]: [coolify app create deploy-key](https://coolify.io/docs/cli/command-reference/commands/app/create-deploy-key), fetched 2026-10-27.

[^d-diff]: [docs.dokploy.com/docs/core/differences](https://docs.dokploy.com/docs/core/differences), fetched 2026-10-27. Self-Hosted (OSS) is free and includes multi-server. SSO is marked off for OSS and for non-Enterprise Cloud, and on for Enterprise.
[^d-lic]: [github.com/Dokploy/dokploy `LICENSE.MD`](https://github.com/Dokploy/dokploy/blob/canary/LICENSE.MD) on the default branch (`canary`), fetched 2026-10-27.
[^d-pk]: [docs.dokploy.com/docs/core/account-security](https://docs.dokploy.com/docs/core/account-security), fetched 2026-10-27. The Cloud plan table on the differences page lists 2FA as unavailable on Hobby and does not mention passkeys.
[^d-prev]: [docs.dokploy.com/docs/core/applications/preview-deployments](https://docs.dokploy.com/docs/core/applications/preview-deployments), fetched 2026-10-27.
[^d-feat]: [docs.dokploy.com/docs/core/features](https://docs.dokploy.com/docs/core/features) (MySQL, PostgreSQL, MongoDB, Redis, MariaDB; manual and scheduled backups), fetched 2026-10-27. A search of the published docs corpus found no Dokploy PITR page. A template such as Databasus that mentions PITR is a separate app, not Dokploy’s database backups.
[^d-git]: [docs.dokploy.com/docs/core/auto-deploy](https://docs.dokploy.com/docs/core/auto-deploy), fetched 2026-10-27.
[^d-build]: [docs.dokploy.com/docs/core/applications/build-type](https://docs.dokploy.com/docs/core/applications/build-type), fetched 2026-10-27.
[^d-cli]: [docs.dokploy.com/docs/cli](https://docs.dokploy.com/docs/cli) (`npm install -g @dokploy/cli`), fetched 2026-10-27.

## Relationship to Railway

Aven is an independent implementation. This repository contains none of Railway's source code: the server, agents, CLI, proxy configuration and dashboard were written for Aven.

What Aven shares with Railway is on the surface:

- **Look and workflow.** The canvas, service panel and settings follow Railway's dashboard, because many people already know that workflow.
- **Compatibility.** Aven accepts `railway.json` / `railway.toml` config files and offers a GraphQL endpoint shaped like Railway's public API, so existing configuration and scripts keep working when you move.
- **Railpack.** Builds without a Dockerfile use [Railpack](https://github.com/railwayapp/railpack), an open-source builder published by Railway (MIT, [license](https://github.com/railwayapp/railpack/blob/main/LICENSE)), run as a separate program.

Railway is a trademark of its owner and is used here only to describe compatibility. The [comparison](#comparison) records what the Railway docs say, and notes that Railway has not published the platform's source.
