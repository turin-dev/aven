# Changelog

All notable changes to Aven are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Before 1.0, a minor version (0.x.0) can contain breaking changes; they are listed under **Upgrade notes**.

Each release on GitHub uses its section here as the release notes. Pull requests that change behavior add a line under **Unreleased**.

## [Unreleased]

**Before you upgrade:** copy `master.key` from the data directory (`/var/lib/aven` by default) to a place outside the server. This version encrypts all stored variables with that key. If you lose it, they cannot be recovered, and database backups do not include it. Older versions cannot open the encrypted database, so going back needs a copy from before the upgrade and loses every later change. Details are under **Upgrade notes**.

### Added

- Continuous health checks. Aven keeps checking every running replica with the service's healthcheck each 30 seconds. After three failures in a row it shows the replica as unhealthy and sends `service.unhealthy`, and `service.recovered` when it answers again. This is on for every service with a healthcheck. Under Settings → Deploy a service can also restart unhealthy replicas, or turn the checks off (`liveness_check`). Existing notification channels need `service.unhealthy` added to their events.
- Workspace admins can review every API token bound to their workspace, with its creator and last use, and revoke it, under Settings → Workspace members → API tokens. Until now only the creator and server admins could.
- Alerts for low disk space on nodes: `node.disk_low` below 10 GB free and `node.disk_critical` below 2 GB, sent to the projects with services on the node. New notification channels include `node.disk_critical`; add `node.disk_*` to existing ones.
- Documentation on the website at [aven.turin.my/docs](https://aven.turin.my/docs), in English and Korean. Its 26 pages cover installing, deploying and operating Aven, and each has an exercise in the example dashboard or a recorded video.
- avenQL, a query language for an environment's metrics, runtime and build logs, HTTP requests, DNS lookups, network flows, spans and traces, modeled on Railway's RailQL: filters with `@` fields of structured logs and span attributes, rollups into time series with windows, stages such as `rate`, percentiles and `to <unit>`, and arithmetic between queries. Run it on the dashboard's new **쿼리 (Query)** page, with `aven observability` (`aven o11y`), or through `POST /api/environments/{eid}/avenql/query`. See [docs/avenql.md](docs/avenql.md).
- Deploy protection per environment: required approvals and weekly freeze windows, with `aven approve` and `aven reject`. Every way to start a deployment respects them. See [deploy protection](docs/deploy-protection.md).
- Push-to-deploy for GitLab, Gitea and Forgejo, including self-hosted servers, and deploy webhooks, a secret URL per service and environment that deploys on POST (also `aven deploy-hook`). See [Git webhooks](docs/git-webhooks.md).
- *Require Aven login* per domain puts Aven sign-in (including SAML, passkeys and 2FA) in front of an app and admits only users who can view the project. Public paths and `X-Aven-User-*` headers are optional. See [app login](docs/app-login.md).
- Scheduled, encrypted off-host backups of the Aven server to S3 with retention, history and overdue warnings, and `aven-server restore` for verified offline recovery from S3 or a file.
- Restore verification for database backups on the main server, on demand or on a schedule. It loads a backup into a temporary isolated database and reads it back. An alert is sent when a database with scheduled backups has no recent successful backup.
- MariaDB as a one-click database with logical backups, the data browser, CLI and infrastructure as code support. `aven import dokploy` imports MariaDB databases.
- Telegram notification channels, alerts for expiring and invalid certificates, and alerts when a scheduled backup cannot start.
- Pull request previews can keep one pull request comment up to date with service status, preview URLs and log links. It is off by default, and the token needs write access to Issues or Pull requests.
- Kubernetes clusters as Aven nodes. Install the `aven-kubernetes-agent` Helm chart with a join token from *Admin → Server nodes → Add node*. A cluster runs Aven services, databases, cron jobs and functions as Deployments, Jobs and PVCs, with health checks, logs, exec, metrics, database backups and PITR helpers, private DNS inside the cluster, HTTP(S) domains through a Caddy sidecar, and TCP proxies. Source builds for a cluster are pushed to a project registry. Instance admins can also apply YAML manifests and CRDs, keep persistent manifest stacks, and manage Helm releases on the cluster. See [docs/kubernetes-support.md](docs/kubernetes-support.md).
- Kubernetes nodes report their StorageClasses with volume expansion, snapshot and known `ReadWriteMany` support, shown in the node list and returned as `storage_classes` by the node API. Raising the size limit of a deployed volume whose StorageClass cannot expand returns `409`.
- Image auto-updates for databases. Postgres, MySQL, Redis and MongoDB services can install patch releases and security rebuilds of their image in a maintenance window. The database is stopped while its volume is backed up first. Off by default; set it under Settings → Source. High availability clusters are not supported yet.
- The Aven control plane can run on Kubernetes. The new `aven-server` Helm chart runs aven-server with `AVEN_LOCAL_RUNTIME=none`, a mode without Docker or aven-proxy in which services run only on connected clusters and nodes. Services on the server's local node move to the first node that can run workloads when they are deployed. The chart needs an Ingress with `ingress.trustedProxies` or a TLS Secret, and keeps its data volume on uninstall. Release images are published as `ghcr.io/turin-dev/aven-server`. See [docs/kubernetes-support.md](docs/kubernetes-support.md#install-the-control-plane-on-kubernetes).
- The Kubernetes agent chart can trust a private CA for the server with `serverCASecretName`.
- Kubernetes clusters can record connection (flow) logs with the agent chart's `flowLogs.enabled=true`, which runs a packet-capture DaemonSet with host networking and `CAP_NET_RAW`. Flows appear in the network logs like those of Docker nodes.
- A Docker node's CPUs can be divided between image builds and services, so builds do not slow running services down: *Admin → Server nodes → Divide CPUs*, or `cpu_plan` in the node API. Remote nodes need an updated agent.
- Servers with two or more physical CPUs: Docker nodes report their CPU sockets (`cpu_sockets` in the node API, shown in the node list), and a service can be pinned to one of them with `cpu_socket`, in its Settings under Scale. Remote nodes need an updated agent.
- The Kubernetes controller runs with two replicas (`controller.replicas`). One leads through a Lease and talks to the Aven server; a standby takes over within about 15 seconds when it stops. The node credentials moved from the controller's PVC to a Secret.
- Each project gets its own namespace on Kubernetes clusters (`workloads.projectNamespaces.enabled`, on by default), with a Pod Security level, an optional ResourceQuota and LimitRange, and a RoleBinding that limits the controller's write access to that namespace. The private DNS answers private names only with the querying workload's environment, so services of two projects with the same environment and service names no longer resolve to each other.
- The Kubernetes agent chart runs ingress, private DNS, TCP proxies and the mesh gateway as their own Pods, separate from the controller, with two replicas each (`ingress.replicas`, `dns.replicas`, `tcp.replicas`, `mesh.replicas`), topology spread and a PodDisruptionBudget. They serve from the settings the controller saved in the cluster, so deployed services keep receiving traffic and resolving private names while the controller or the Aven server is down. Ingress Pods keep separate certificates and relay ACME HTTP-01 requests to each other.
- Image services on Kubernetes nodes without a port setting use the image's `EXPOSE` port, read from the registry, as on Docker nodes.
- Volumes on Kubernetes nodes can be backed up as VolumeSnapshots: set the backup method to `snapshot` in the volume's backup schedule (`PUT /volumes/{vid}/backup-schedule {method}`). It needs a VolumeSnapshotClass for the volume's StorageClass. Snapshot backups stay in the cluster; the default `archive` method still keeps a copy on the Aven server.
- Volume restores on Docker and Kubernetes nodes extract into a staging directory first and swap it in only after the archive extracted completely. A broken or partial archive no longer leaves an empty volume, and a restore interrupted while swapping is rolled back by the next restore. The volume needs free space for the archive while it restores.
- Kubernetes clusters can build source images themselves. Install the agent chart with `builds.enabled=true` to run a rootless BuildKit with a layer cache in the cluster. Repository, upload and function builds for that cluster then run there and push to the project's build registry instead of building on the Aven server. BuildKit needs the `Unconfined` seccomp and AppArmor profiles, so it is off by default.
- Per-domain IPv6 pools work on Kubernetes nodes installed with the agent chart's `ingress.domainIPv6.enabled=true`: each domain address gets its own LoadBalancer Service, which needs a load balancer that assigns requested IPv6 addresses.
- Sandboxes can run on Kubernetes nodes. Isolated sandboxes get a NetworkPolicy that allows only public egress and DNS. Forks and checkpoints need the agent chart's `builds.enabled=true` and push the snapshot to the project's build registry.
- Kubernetes clusters in the node mesh can hold database HA members.
- A service can place replicas on a Kubernetes cluster and other nodes together once all of them joined the node mesh. The other nodes pull the build image from the project's build registry.
- Kubernetes clusters can join the node mesh. With the agent chart's `mesh.enabled=true` and `mesh.address`, services on a cluster and on other nodes reach each other by their private names.
- Edge settings (CDN cache, WAF and edge rules) apply to domains on Kubernetes nodes. The agent runs the edge engine next to the Caddy sidecar.
- Network logs show the DNS queries of workloads on Kubernetes nodes, recorded by the agent's private DNS server. Connection logs stay Docker-only.
- Workloads on Kubernetes nodes report network traffic when the agent chart is installed with `rbac.kubeletStats=true`.
- Helm releases on Kubernetes nodes can install `oci://` charts from registries that need a username and password.
- Services on Kubernetes clusters can set node labels and tolerations (`scheduling`), in the service's Settings under Scale. Replicas on a cluster spread over nodes.
- Services can use NVIDIA GPUs. Click **Add GPU** under **Settings → Replica limits** and choose the number per replica, with `gpu_count` in the API or `gpuCount` in `aven.ts`. The node page lists each node's GPUs, and Compose GPU requests are imported. VRAM and GPU usage (%) can be limited per service on nodes that run NVIDIA MPS (`gpu_memory_mb`, `gpu_percent`). On Kubernetes, `gpu_count` becomes a GPU resource limit, and the VRAM and usage limits and "all GPUs" are not available. GPU servers need the NVIDIA Container Toolkit; see [GPU nodes](docs/self-hosting.md#gpu-nodes).
- Windows: `install-server.ps1 -Uninstall` removes the Aven server and keeps its settings and data. See [docs/windows-native.md](docs/windows-native.md#uninstall).
- Windows: a PowerShell command on the dashboard's CLI page installs the `aven` CLI and adds it to your PATH (`GET /install.ps1`).
- Windows computers as nodes: *Add node* has **Windows (Docker Desktop)** for Windows 10 and 11, where one PowerShell command runs the agent as a container, and **Windows Server (Hyper-V VM)**, which creates an Ubuntu VM. See [docs/windows-node.md](docs/windows-node.md) and [docs/windows-hyperv-region.md](docs/windows-hyperv-region.md).
- Native Windows servers detect the ports apps listen on and report the host's network traffic.

### Changed

- Buckets and the MinIO template use `pgsty/silo:RELEASE.2026-12-26T00-00-00Z`. The `pgsty/minio` image has had no new versions since August, and later releases fix critical vulnerabilities such as [SN-2026-020](https://silo.pgsty.com/blog/security/20261110-bulk-delete-path-traversal/).
- The install-report console at admin.aven.turin.my has a new design in the olive brand colour, with dark mode and a phone layout. The list adds counts for the last 24 hours and 7 days, the most common cause and a 30-day chart. A report shows its error first, and its log has line numbers and links to each section.
- The website and link previews use the new olive brand colour. The web console has an SVG favicon, a cobalt accent in Aven Classic and improved secondary text contrast in Railway.
- Projects opens in list view on first use. Search for a service or domain, filter by failures, or open recent deployments directly. The command palette shares these shortcuts. Saved layout and theme preferences are preserved.
- The console loads large panels on demand and limits simultaneous list reads. Charts support keyboard and touch selection. Narrow service panes show paths and response times on two lines.
- The console downloads the English dictionary only when English is selected. If it fails to load, you can retry or continue in Korean without losing your preference.
- The creation dialog shows the target project, environment and services before deploying a template, including templates without required inputs.
- The canvas has more depth: service cards cast a shadow, references between services are drawn a little heavier, and the cards and references around the hovered or selected service are highlighted in the theme's accent colour.
- Server administration and account settings use the same layout as project settings, without the separate page header, so the whole section list fits on screen. Settings and Admin sit at the bottom of the dashboard's left rail, and its icons show their names on hover.
- `install-agent.sh` and `install-server.sh` (region role) now move an agent that earlier Aven installers set up as `keel-agent.service` to `aven-agent.service` instead of stopping with manual steps. The node keeps its credentials, containers and the proxy keep running, and a failed start restores `keel-agent.service`. Nodes with Keel containers, `keel-proxy` or only the `keel` bridge network still need the [manual migration](docs/self-hosting.md#upgrading-from-keel).
- Dashboard text and icons in the accent colour are lighter in dark mode, so links, selected options and labels are easier to read.
- In the dashboard, the arrow keys, Home and End now move between options in the project view, log level, network log type, chart layout, group colour and server location pickers, and between dashboard and raw variable editor tabs. The project view switch and the account menu show a clear keyboard focus ring.
- On touch screens, the dashboard now always shows actions that used to appear only on mouse hover: deployment logs, deleting a table row, copying or revealing variables, deleting an agent conversation, and copying or editing a private address.
- The documentation index groups every guide with a short description, and the READMEs show the install commands.
- The installer's failure report also has first install or upgrade, Linux distribution, server check results, codes for the causes found in the logs, the error and the last lines of the logs. Passwords, tokens, keys, e-mail and IP addresses and host names are removed before it is saved, and *Show the report first* prints it before you decide to send it. `report.aven.turin.my` still accepts reports from earlier installers.
- Restore status and history survive a restart, and interrupted restores are marked. A backup that is being restored or verified, and a destination used by server backups, cannot be deleted.
- The installers warn before an upgrade that encrypts stored variables. On a terminal, `install-server.sh` asks whether `master.key` is stored outside the server. The dashboard reminds server owners after the upgrade.
- Aven Agent refuses to save variable values that contain `[redacted]`. Set secrets on the variables page.
- `install-server.ps1` backs up the database before an upgrade, restores the previous version when a step fails before the new one starts, waits until Aven answers, and verifies the Railpack download.
- The log of the native Windows server is rotated at 20 MB, with five older files kept.

### Fixed

- *Wait for CI* waits for all of a commit's workflows and check suites. It used to deploy after the first one succeeded.
- A deployment that waits for CI no longer starts after deploys were blocked or the project was suspended.
- Pushes whose changed files are unknown are no longer skipped by watch paths.
- "Backup failed" notifications now include volume and database backup failures, and new channels include `usage.limit_reached`.
- A failed settings change no longer removes or replaces a domain's basic auth password, and changing only the password takes effect immediately.
- Containers are kept when their deployment record cannot be read.
- A new repo service gets the GitHub push webhook automatically when its creator has GitHub connected. Before, push-to-deploy needed the webhook to be added by hand under Account › GitHub.
- The branch card suggests connecting GitHub when your account is not connected, so that Aven can add the push webhook.
- A deployment that failed before building or pulling (for example, a missing image tag) no longer shows the GitHub mark.
- The installer's final summary lists only DNS names that do not resolve yet.
- A failed deployment explains the common causes in words (image or branch not found, repository not reachable, no way to build the app, app exited on start, healthcheck timeout, disk full) next to the raw error, and a build failure's error keeps the line that says why (`fatal:`, `ERROR:`) instead of only the last lines of output.
- "View logs" opens the log that matters: the deploy log for running or crashed deployments, the build log for failed builds.
- Deploy logs list platform and app lines in time order; "Listening on 8080" no longer appears after "Deploy complete".
- Variables staged while a deployment was running no longer stay in the "unapplied changes" bar after that deployment picks them up.
- The staged changes bar no longer wraps its title on narrow panels, and the first-run onboarding no longer jumps between steps while GitHub connection status loads.
- A live service with only a private address offers "Make it public" on its deployments tab.
- The traces page opens tracing setup by itself only on the first visit to an environment.
- The web shell and the sandbox terminal accept Korean and other IME input, phone keyboards and dictation. Before, only text that arrived as single key presses reached the shell.
- The web shell starts with `LANG=C.UTF-8` when the image sets no locale, so Korean and other non-ASCII text you type is shown as text instead of octal escapes such as `\353\252\250`.
- When only variables changed on a service built from a repository, the changes bar offers "Deploy without building", which starts the current image again with the new values. A normal deploy still rebuilds, because Railpack passes every variable to the build.
- The changes bar is no longer cut off when the service panel leaves only a narrow strip of canvas, or on phones.
- The command palette finds services by what you want to do with them: typing "deploy", "variables", "domain", "shell", "logs" or "restart" (or 배포, 변수, 도메인, 셸, 로그, 재시작) lists actions such as "web › Deploy" and "web › Domain", and "postgres" or "database" finds "Add service".
- The GitHub connection page links to GitHub's "New OAuth App" form and says where the settings go on an installer-made server.
- The admin audit log says what it records and that deploys and variable changes are under Activity.
- The deployments tab no longer points phone users to a changes banner "above the canvas"; on phones it is at the bottom.
- The trace receiver on port 4318 refuses connections from public addresses unless `AVEN_OTLP_ENDPOINT` points apps at a public address or `AVEN_OTLP_ALLOW_PUBLIC=1` is set.
- A project's Nodes page shows service counts from the environments you can open and says when restricted environments are left out.
- Database tables preserve the original row when filtering and sorting staged changes. Empty log search terms no longer stall highlighting.
- Back now restores filters after opening deployment, template and trace details. Stale environment links ask for a selection, and empty workspaces offer next steps.
- Settings warn before navigation or sign-out discards edits. Failed sign-out, clipboard and partial list requests now expose recovery actions. Running a new avenQL query no longer sends the previous query again.
- Short-lived Docker Engine API requests now close their connections after the request, rather than leaving idle connections behind during terminal and one-off container exec operations.
- The install command works again for a regular user on Ubuntu 24.04. The installer stopped before its first question with "the installer runs in the background of this terminal", also when it was piped into `sudo sh`. (#107)
- Setting a CPU or memory limit and then taking it back no longer leaves an empty unsaved change on the service.
- `install-server.ps1` keeps waiting while Docker Desktop starts. In Windows PowerShell 5.1, an error message from `docker` could stop the installation. It also warns when Git, which repository deployments need, is missing.
- Native Windows servers can clone private repositories over SSH with a deploy key.
- On Windows, `aven` commands that save their settings at the same time no longer fail with "Access is denied".

### Security

- Variables, deployment snapshots and other stored variable values are encrypted at rest with `master.key`.
- A domain with basic auth but no usable stored password is blocked. It used to be served publicly.
- Aven Agent masks stored secrets and common secret formats in prompts, logs, tool results and saved threads before it sends them to the model. This is best effort.

### Upgrade notes

- Back up `master.key` before you upgrade, and keep it. The server does not start with a missing or different key.
- The first start keeps a plaintext copy of the database as `backups/aven-pre-encryption-*.db` and then encrypts it. Older versions cannot open the encrypted database, so a downgrade needs that copy or another backup from before the upgrade. Delete the copy once you no longer need it.
- Domains that were open because their basic auth password was missing now answer `503`. Save the password again to reopen them.
- For *Wait for CI*, subscribe the GitHub webhook to Workflow runs as well, and give the token read access to Actions and Checks.
- Update remote agents before you turn on *Require Aven login* for services on them. Downgrading Aven makes these apps public again.
- Buckets with the default image show a pending change to the new image after the upgrade. Back up the volume, then deploy the bucket to apply it; it is briefly unavailable. Services made from the MinIO template keep their image. To update one, set the image to `pgsty/silo:RELEASE.2026-12-26T00-00-00Z` and replace `minio` with `silo` in the start command.

## [0.5.1] - 2026-12-13

### Added

- Choose Aven Classic or Railway under **Account → Theme and language**. The theme and light, dark or system mode follow your account across devices. (#76)

### Changed

- Project settings and server administration have searchable, grouped sections and a section picker on small screens. (#76)
- Pull requests target `preview`. `main` changes only through promotions from `preview` and hotfixes, promotions and back-merges use a merge commit, and both branches are protected the same way. Only the owner and maintainers can push `v*` tags, which cannot be moved or deleted afterwards. See [CONTRIBUTING.md](CONTRIBUTING.md). (#77)

### Security

- Remote nodes no longer build from repository symbolic links that point outside the repository. A committed link used as the root directory, Dockerfile or config-as-code file let any signed-in user read files on a remote node host, including the node credentials in `/var/lib/aven-agent/credentials.json`. aven-agent now resolves links like the main server does, and railpack builds drop links that point outside the repository. Builds on the main server were not affected. ([GHSA-j86x-cjqc-5f62](https://github.com/turin-dev/aven/security/advisories/GHSA-j86x-cjqc-5f62), #82)

### Upgrade notes

- Update every remote node's aven-agent to 0.5.1. Agents running under `aven-agent.service` with auto-update on replace themselves when they reconnect to the upgraded server, but they keep the old binary if the update fails or times out. After the server upgrade, check the agent version of every remote node and re-run `install-agent.sh` on any node that is not on 0.5.1, including nodes with `AVEN_AGENT_AUTO_UPDATE=off` and agents installed before 0.5.0. See [Backups and upgrades](docs/self-hosting.md#8-backups-and-upgrades). (#82)

## [0.5.0] - 2026-12-12

### Added

- Agents update themselves to the main server's agent binary before they reconnect (under systemd; `AVEN_AGENT_AUTO_UPDATE=off` turns it off). (#55)
- `install-server.sh` checks ports, memory, disk and the Docker version before it changes anything, explains common failures, and checks DNS and the certificate after a first install with a domain. `--skip-checks` continues past failed checks. (#57)
- On failure the installer saves a short summary (versions, role, failed step, CPU architecture; no logs or host details) to `/var/log/aven-install-*.log` and asks before sending it to `report.aven.turin.my`, which answers with an ID to quote in an issue. `--report` and `--no-report` skip the question. (#57)
- `install-server.sh --uninstall` removes aven-server or aven-agent. App containers and volumes are never touched. On a main server, `--purge` also deletes the Aven settings files, the default data directory (`/var/lib/aven`, only when it holds `aven.db`), the proxy volumes and the `aven` network; a custom data directory is kept. Run on a terminal without `--yes`, it asks for confirmation and for `delete` to be typed. With `--yes` (required without a terminal) it deletes without asking. (#57)
- The installer speaks English or Korean (`--lang`) and shows numbered steps and progress bars. (#57)
- The website (aven.turin.my) leads with a live demo of the dashboard that runs in the browser. (#51)

### Changed

- The dashboard AI assistant and `aven agent` now share durable runs. Close a client and reconnect to review completed steps, approve a pending change or stop the run. Existing conversations and pending approvals migrate automatically. (#67)
- Aven on Aven follows published GitHub releases. Owners choose a stable or prerelease channel in server settings, review the release notes and deploy the selected tag. Deploy and a settings save with deploy rebuild the installed release; a new release is installed only from the review. The settings form groups common controls by purpose. (#69, #71)
- Pull request branches are named `dev/YYYY-MM-feature-name` (epic branches `epic/YYYY[-MM]-name` for the owner and maintainers), titles follow Conventional Commits, and pull requests are squash-merged. CI checks the branch name and title. See [CONTRIBUTING.md](CONTRIBUTING.md). (#52)
- `docs/selfhost.md` is now [`docs/aven-on-aven.md`](docs/aven-on-aven.md); the old path points to it. The obsolete v0 API document `docs/api.md` is removed; [`docs/api-v1.md`](docs/api-v1.md) is the HTTP API reference.
- Dependency updates for Go, the web UI and the website. (#48, #50, #53, #54)
- Service Settings tab: on/off settings show their switch on the title row, descriptions are one line, the connection examples under Private networking stay folded until you open them, and Skip builds sits in the Build section. Database dump backups moved to the Backups tab. (#64)
- On/off settings look the same across the dashboard: PR environments, guardrails, 2FA and SAML enforcement, maintenance mode and announcements, Cloudflare, node details, high availability, the firewall and dialogs use the Settings tab's row, with the switch at the end of the title row and a one-line description. Options and notes that only apply while a setting is on, such as the maintenance message or the fork PR warning, appear once it is on. (#64)
- Backups tab: volume snapshots, point-in-time recovery and database dumps share one layout. Database dumps use the same schedule editor as volume backups (an empty cron turns the schedule off; the storage location is chosen there too) and the same backup list, with restore, restore into another database, download and delete in a ⋮ menu. (#64)
- Project, account and admin settings: descriptions are one line, and longer details are folded until opened, such as the manual GitHub webhook steps, the Infrastructure as Code apply rules and how resource limits are counted. The registry settings are one card. (#64)
- Settings → Integrations → GitHub webhook can create the webhook on a repository (with the GitHub connection from Account settings). The project notification webhook from before notification channels moved to Settings → Notification channels and only shows for projects that still have one. (#64)

### Removed

- 0.5.0 removes Keel compatibility across the server, agents, CLI, SDK and dashboard. Platform settings use `AVEN_*`, managed Docker resources use Aven names and labels, and services publish `<service>.<env>.aven.internal`. Use `aven_session`, `aven_` scoped tokens and `X-Aven-*` headers in integrations. (#66)
- The service name field in a service's Settings tab. Rename a service by clicking its name at the top of the service panel. (#64)
- The volume backup list and schedule under Settings → Volumes, which repeated the Backups tab, and the Feature flags section of the Settings tab (its only setting, Skip builds, is under Build). (#64)
- The GitHub connection card in project Settings → Integrations, which repeated Account settings → GitHub connection. (#64)

### Fixed

- New proxy containers use three 20 MB log files when Docker defaults to the json-file or local logging driver. Other logging drivers retain their daemon configuration. (#65, #70)
- Installer failure reports keep a release-candidate suffix on the Aven version (`v0.5.0-rc.3`), and a report counts as sent only when the receiver answers `201` with a report ID. (#63, #70)
- Dashboard canvas: opening a service pans its card into the part of the canvas the service panel leaves visible, instead of leaving it under the panel. Moving from one service to another keeps the panel in place (it no longer fades out and slides in again) and stays on the Variables, Metrics or Settings tab. The staged-changes banner fits the narrow canvas beside the panel and follows window resizes instead of being cut off. (#64)
- Project cards: the dot grid fades out above the status line at the bottom of a card, so the environment, service count and last deploy time are readable instead of sitting on the dots. (#64)

### Upgrade notes

- Before installing 0.5.0, back up the control plane and application volumes, move legacy state and credentials to the Aven paths, and update repo config, private DNS references and integrations. Earlier Aven installers also used `keel-agent.service` on region nodes. Follow the [migration steps](docs/self-hosting.md#upgrading-from-keel) for the server and every node.
- Open pre-upgrade AI conversations and pending approvals from the signed-in account. Each scoped API token gets its own agent thread history on upgrade.
- Agents installed before this release need one manual `install-agent.sh` run to get self-updates. (#55)
- aven-server and each agent recreate an unbounded json-file proxy on startup when Docker defaults to json-file or local. Existing rotating local proxies and other logging drivers are kept by the log migration. If the default driver is incompatible or cannot be detected, migration is skipped; configure retention separately. Sites served by a recreated proxy are briefly unreachable while Caddy restarts. Certificates are kept. The old proxy is kept until the new one answers and is restarted if the replacement fails; when the proxy image cannot be pulled, the migration is skipped. (#65, #70)

## [0.4.0] - 2026-11-27

### Added

- Hyper-V region nodes on Windows Server: `install-region-vm.ps1` creates an Ubuntu VM that joins as a region node, and the optional `aven-hyperv-host.ps1` controller lets the dashboard start and gracefully stop it. See [docs/windows-hyperv-region.md](docs/windows-hyperv-region.md). (#46)
- Node machine traits: cost estimates for electricity and network usage, data-cap alerts, and placement that keeps public workloads off nodes behind CGNAT or dynamic IPs. (#47)
- Cloudflare integration: keeps A/AAAA records of service domains pointed at the nodes that serve them, with a load balancer for hosts on several nodes; ACME HTTP-01 challenges are relayed between those nodes. (#45)
- Custom domains can be verified with a Cloudflare API token.
- TCP proxies take a client IP allowlist (`allow_cidrs`, server default `AVEN_TCP_PORT_ALLOW_CIDRS`). IPv4 only. (#27)
- Phone layout for the dashboard: tab bar, bottom-sheet menus, stacked log rows. (#44)

### Changed

- Login sessions end 90 days after sign-in, even when they keep being used. (#27)
- First-install documentation in the README and the self-hosting guides follows the installer step by step. (#28)
- Go 1.26.11, compose-go 2.17.0, crewjam/saml 0.6.3; the website requires PHP 8.4. (#41, #42, #43)

### Fixed

- A TCP allowlist entry written as an IPv4-mapped IPv6 prefix no longer collapses to allow-all. (#27)
- Security, reliability and accessibility fixes from an audit of the backend, dashboard and installers. (#27)

### Upgrade notes

- Migration 51 adds the Hyper-V tables. Back up the data directory first.
- Agents built before 0.4.0 refuse TCP proxy allowlists and ACME relay routes; the server answers `409` or falls back. Re-run `install-agent.sh` on each node to update them.
- Existing sessions older than 90 days are signed out.

## [0.3.0] - 2026-11-04

### Added

- Native Windows server: `aven-server` runs as a Windows service on Windows 10/11 with `install-server.ps1`. See [docs/windows-native.md](docs/windows-native.md).

## [0.2.0] - 2026-11-01

### Added

- Dashboard: new design system and login page, canvas zoom, snap and connections, a Cmd/Ctrl+K command palette, a virtualized log viewer, a database grid and query console, a PITR timeline, domain status, settings search and an admin health overview. (#25)
- CLI: per-command help, `--json`, shell completion, gitignore-aware `aven up`, reliable log streaming and exit codes. (#25)
- The installer asks whether the machine is the main server or a region server. (#21)
- The project website moved into this repository (`website/`). (#19)
- Optional `AVEN_PROXY_TRUSTED_PROXIES` for proxies in front of Aven other than Cloudflare. (#25)

### Changed

- `aven up` skips gitignored files; `--no-gitignore` restores the old behavior. (#25)
- Compose bind mounts need a server admin. (#25)
- `$${{ X }}` is a literal `${{ X }}`. (#25)
- The server settings editor rejects values with a backslash. (#25)
- GitHub user tokens that expire are refreshed instead of dropping the connection. (#17)

### Fixed

- Security: critical and high-severity fixes, including account takeover through invitations and admin resets, host bind mounts through compose, path traversal in uploads and builds, backup restores across projects, Caddy placeholder injection and WAF bypasses. (#25)
- Reliability: deploy engine races, sleep/wake, autoscaler cooldown, bounded build logs, SQLite transaction safety, ordered graceful shutdown, S3 retries and backup verification. (#25, #26)
- The installer runs `sudo` itself and no longer hangs under sudo-rs. (#22)
- The server finds its env file in the legacy `/etc/keel` location. (#18)

### Upgrade notes

- Two additive migrations (indexes, orphan cleanup). Back up the data directory before upgrading.

## [0.1.2] - 2026-10-29

### Added

- Interactive first install: `install-server.sh` asks for the dashboard URL, base domain, Let's Encrypt email and admin password and shows a summary before changing anything. `--yes` keeps the unattended install. (#15)

### Changed

- Settings, paths and labels use `AVEN_*`, `/etc/aven/aven.env` and `/var/lib/aven`. `KEEL_*` settings, `/etc/keel/aven.env`, `/var/lib/keel` and a running `keel-proxy` are still read, with a one-time warning. (#10)
- Go 1.26.10 and dependency updates. (#8)

### Fixed

- Fresh installs from `main` after #10 got v0.1.1, which read only `KEEL_*` settings; v0.1.2 reads the `AVEN_*` file the installer writes.
- Tar extraction is hardened against path traversal. (#7)

### Upgrade notes

- Upgrade the server before the agents.

## [0.1.1] - 2026-10-25

### Security

- `github.com/russellhaering/goxmldsig` 1.6.0 fixes a SAML signature validation bypass. Servers with SAML SSO configured should upgrade; servers without SAML are not affected.

## [0.1.0] - 2026-10-25

First public release of Aven, continuing the earlier Keel project.

[Unreleased]: https://github.com/turin-dev/aven/compare/v0.5.1...HEAD
[0.5.1]: https://github.com/turin-dev/aven/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/turin-dev/aven/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/turin-dev/aven/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/turin-dev/aven/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/turin-dev/aven/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/turin-dev/aven/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/turin-dev/aven/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/turin-dev/aven/releases/tag/v0.1.0
