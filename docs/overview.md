# Aven documentation

[README](../README.md) · [한국어](overview.ko.md)

## Get started

| Document | What it covers |
| --- | --- |
| [Quick start](quick-start.md) | Requirements, the Linux installer and the first sign-in |
| [Screenshots](screenshots.md) | The canvas, deployments, variables and networking |
| [Comparison](comparison.md) | Aven next to Railway, Coolify and Dokploy |
| [Feature stability](feature-stability.md) | Which features are stable or experimental, and why |
| [FAQ](faq.md) | Kubernetes, GitHub, upgrades, migration and the license |

## Install and operate

| Document | What it covers |
| --- | --- |
| [Self-hosting guide](self-hosting.md) | DNS, installer options, backups and restore, upgrades, extra servers, uninstall and troubleshooting |
| [Git push deploys and deploy webhooks](git-webhooks.md) | Connecting GitLab, Gitea and Forgejo, and secret URLs that deploy a service |
| [Native Windows host](windows-native.md) | Running the server as a service on Windows 10 or 11 |
| [Windows PC as a node](windows-node.md) | Adding a Windows 10 or 11 PC as a node with Docker Desktop |
| [Hyper-V region node](windows-hyperv-region.md) | Adding a Windows Server as a node through an Ubuntu VM |
| [Aven on Aven](aven-on-aven.md) | Managing and upgrading the server from its own canvas |
| [Changelog and upgrade notes](../CHANGELOG.md) | What changed in each release and what to do before upgrading |

## Reference

| Document | What it covers |
| --- | --- |
| [CLI](cli.md) | The `aven` command, its configuration and exit codes |
| [HTTP API](api-v1.md) | Endpoints, authentication and errors |
| [GraphQL API](graphql.md) | The endpoint shaped like Railway's Public API |
| [avenQL](avenql.md) | The query language for metrics, logs, requests and traces |
| [Require Aven login](app-login.md) | Putting Aven sign-in in front of a deployed app |
| [Permissions and workspaces](permissions.md) | Instance roles, workspace roles and access groups |
| [Feature flags SDK](../sdk/README.md) | Reading feature flags from your app |

## Development

| Document | What it covers |
| --- | --- |
| [How it works](architecture.md) | The server, agents and proxy, and how they fit together |
| [Build from source](build-from-source.md) | Building the binaries and running a local instance |
| [Website](../website/README.md) | The source of [aven.turin.my](https://aven.turin.my) and the installer host |

## Project policies

- [Console design and interaction checks](design-system.md)

[Contributing](../CONTRIBUTING.md) · [Code of conduct](../CODE_OF_CONDUCT.md) · [Security](../SECURITY.md) · [License](../LICENSE) · [Third-party notices](../THIRD_PARTY_NOTICES.md)
