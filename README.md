# Aven

[English](README.md) · [한국어](README.ko.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [日本語](README.ja.md)

Deploy apps and databases on your own server from one dashboard. Runs on Docker, no Kubernetes required.

![Aven demo: add an environment variable and watch the new deployment go live](docs/assets/demo.gif)

[Quick start](#quick-start) · [Website](https://aven.turin.my) · [Docs](docs/overview.md)

- **Deploy** from a Git repository, Docker image, Compose file, or local directory.
- **Connect** Postgres or Redis and add HTTPS to your domains from the same dashboard.
- **Roll back** a deployment from its history after checking the build and runtime logs.

## Quick start

For Linux, start with an amd64 or arm64 server with systemd and Docker. You can start locally without a domain; public HTTPS needs DNS and reachable ports. The [install guide](docs/self-hosting.md) explains what the installer changes and the privileges it needs.

[Linux installation walkthrough](docs/quick-start.md) · [Windows host](docs/windows-native.md) · [CLI reference](docs/cli.md)

## Documentation

- [Comparison](#comparison) · [Feature stability](#feature-stability) · [FAQ](docs/faq.md)
- [HTTP API](docs/api-v1.md) · [GraphQL](docs/graphql.md) · [Permissions](docs/permissions.md)

### Comparison

[Compare with Railway, Coolify, and Dokploy](docs/comparison.md). Aven is independent: it isn't affiliated with Railway and contains no Railway source code. [Relationship to Railway](docs/comparison.md#relationship-to-railway)

### Feature stability

Aven is still early. Check the [feature stability table](docs/feature-stability.md) before relying on a feature, and [back up the data and encryption key](docs/self-hosting.md#8-backups-and-upgrades) before upgrading.

[Contribute](CONTRIBUTING.md) · [Report a security issue](SECURITY.md) · [AGPL-3.0-only](LICENSE)
