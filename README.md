<picture>
  <source media="(prefers-color-scheme: dark)" srcset="website/public/img/logo-dark.svg">
  <img src="website/public/img/logo.svg" alt="Aven" height="48">
</picture>

# Aven

[English](README.md) · [한국어](README.ko.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [日本語](README.ja.md)

Deploy apps and databases on your own server from one dashboard. Runs on Docker, no Kubernetes required.

![Aven demo: add an environment variable and watch the new deployment go live](docs/assets/demo.gif)

[Quick start](#quick-start) · [Live dashboard demo](https://aven.turin.my) · [Docs](docs/overview.md)

- **Deploy** from a Git repository, Docker image, Compose file, or local directory.
- **Connect** Postgres or Redis and add HTTPS to your domains from the same dashboard.
- **Roll back** a deployment from its history after checking the build and runtime logs.

## Quick start

For Linux, use an amd64 or arm64 server with systemd and Docker. Without a domain, open `http://localhost:7070` on the server. For public HTTPS, point DNS at the server and open ports 80 and 443.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh   # read it first
sh install-server.sh
```

Run it as a normal user. The script asks for `sudo` itself and shows a summary to confirm before it installs.

On a first main-server install, the [installer](install-server.sh) checks the proxy ports, memory, free disk space and Docker version. The [install guide](docs/self-hosting.md) covers privileges, the files it changes and how `--uninstall` preserves the main server’s settings and data.

[Linux installation walkthrough](docs/quick-start.md) · [Windows host](docs/windows-native.md) · [CLI reference](docs/cli.md)

## Documentation

- [Comparison](#comparison) · [Feature stability](#feature-stability) · [FAQ](docs/faq.md)
- [HTTP API](docs/api-v1.md) · [GraphQL](docs/graphql.md) · [avenQL](docs/avenql.md) · [Permissions](docs/permissions.md)
- [Aven on Aven](docs/aven-on-aven.md) · [Kubernetes support](docs/kubernetes-support.md) · [Changelog and upgrade notes](CHANGELOG.md)

### Comparison

[Compare with Railway, Coolify, and Dokploy](docs/comparison.md). Aven is independent: it isn't affiliated with Railway and contains no Railway source code. [Relationship to Railway](docs/comparison.md#relationship-to-railway)

### Feature stability

Aven is still early. Check the [feature stability table](docs/feature-stability.md) before relying on a feature, and [back up the data and encryption key](docs/self-hosting.md#8-backups-and-upgrades) before upgrading. For 0.5.0, check the main server and each region node against the [Keel migration steps](docs/self-hosting.md#upgrading-from-keel).

[Contribute](CONTRIBUTING.md) · [Report a security issue](SECURITY.md) · [AGPL-3.0-only](LICENSE)
