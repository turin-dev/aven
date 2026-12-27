# FAQ

[Documentation index](overview.md) · [한국어](faq.ko.md)

## Does it need Kubernetes?

No. Docker remains the default, and Aven works without a cluster. Kubernetes is an optional target: clusters can run Aven services and databases and also manage cluster resources, Helm releases, and CRDs. A few features, such as cross-node private networking and sandboxes, are not available on clusters yet. See the [Kubernetes support guide](kubernetes-support.md).

## Is it production-ready?

It runs real workloads for its authors, but it is young: expect rough edges and read the release notes before upgrading. Back up the data directory (`AVEN_DATA`, normally `/var/lib/aven`), which holds the database and the key that encrypts variables and secrets. See [Feature stability](feature-stability.md) for what the tests in this tree cover.

## Do I need GitHub?

No. You can deploy Docker images, Compose files, templates and local directories (`aven up`). Push-to-deploy works with GitHub, GitLab, Gitea and Forgejo ([setup](git-webhooks.md)). Preview environments need GitHub.

## How do I upgrade?

Before upgrading to 0.5.0, check the main server and every region node against the [Keel migration steps](self-hosting.md#upgrading-from-keel). For a systemd install, rerun the installer. It keeps `/etc/aven/aven.env`, stops the server and copies `aven.db` and any `-wal` and `-shm` files into `backups/` under `AVEN_DATA`. The previous binary is kept as `/usr/local/bin/aven-server.prev`. Back up `master.key` separately: variables and secrets in the database cannot be read without it. To roll back, restore the matching database, server binary and agent downloads in `AVEN_AGENT_BIN_DIR`. If the server runs on its own canvas, deploy the `aven-server` service from [Aven on Aven](aven-on-aven.md). For agent self-updates and rollback steps, see [Backups and upgrades](self-hosting.md#8-backups-and-upgrades).

## Can I move from Railway or Dokploy?

Aven reads `railway.json` / `railway.toml` and answers Railway-shaped GraphQL queries, and `aven import dokploy` recreates a Dokploy installation's services, variables, domains and volumes. Data is not copied: move database contents with your usual dump and restore tools.

## Why AGPL?

So that improvements to a hosted Aven stay open. Running Aven for your own apps, at any scale, has no extra obligations; offering a modified Aven to others over a network means sharing those modifications.
