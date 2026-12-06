# FAQ

[Documentation index](overview.md) · [한국어](faq.ko.md)

**Does it need Kubernetes?** No. Aven runs containers with plain Docker on each server and keeps its own state in SQLite. There is no cluster to install or operate.

**Is it production-ready?** It runs real workloads for its authors, but it is young: expect rough edges and read the release notes before upgrading. Back up the data directory (`/var/lib/aven`, or `/var/lib/keel` on installs that started as Keel), which holds the database and the key that encrypts secrets. See [Feature stability](feature-stability.md) for what the tests in this tree cover.

**Do I need GitHub?** No. You can deploy Docker images, Compose files, templates and local directories (`aven up`). GitHub is needed for push-to-deploy and preview environments.

**How do I upgrade?** Run the install script again, or let Aven upgrade itself from its own canvas ([Aven on Aven](selfhost.md)). The script keeps `/etc/aven/aven.env`, copies `aven.db` (and `keel.db` if that file is still the database) to `/var/lib/aven/backups/` after stopping the server, and keeps the old binary as `/usr/local/bin/aven-server.prev`. Migrations run on start. Copy `master.key` somewhere else yourself: the script does not. Putting the previous binary back without the database copy can fail if a migration already ran. The steps are in the [self-hosting guide](self-hosting.md#8-backups-and-upgrades).

**Can I move from Railway or Dokploy?** Aven reads `railway.json` / `railway.toml` and answers Railway-shaped GraphQL queries, and `aven import dokploy` recreates a Dokploy installation's services, variables, domains and volumes. Data is not copied: move database contents with your usual dump and restore tools.

**Why AGPL?** So that improvements to a hosted Aven stay open. Running Aven for your own apps, at any scale, has no extra obligations; offering a modified Aven to others over a network means sharing those modifications.
