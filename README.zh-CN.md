# Aven

[English](README.md) · [한국어](README.ko.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [日本語](README.ja.md)

在自己的服务器上部署应用和数据库，用一个控制面板统一管理。基于 Docker，无需 Kubernetes。

![Aven 演示：添加环境变量并查看新版本上线](docs/assets/demo.gif)

[快速开始](#快速开始) · [官网](https://aven.turin.my) · [文档（英文）](docs/overview.md)

- **部署：** 从 Git 仓库、Docker 镜像、Compose 文件或本地目录开始。
- **连接：** 在同一个控制面板添加 Postgres 或 Redis，并为域名启用 HTTPS。
- **回滚：** 查看构建和运行日志，需要时从部署历史回滚。

## 快速开始

Linux 安装需要支持 systemd 和 Docker 的 amd64 或 arm64 服务器。可先在本地运行，无需域名；公开提供 HTTPS 则需要配置 DNS，并确保相关端口可访问。[安装指南（英文）](docs/self-hosting.md)说明脚本会修改哪些内容，以及需要哪些权限。

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh   # 先查看脚本内容
sh install-server.sh
```

请以普通用户运行，脚本会自行请求 `sudo` 权限。

[Linux 安装步骤](docs/quick-start.md) · [Windows 主机](docs/windows-native.md) · [CLI 参考](docs/cli.md)

## 文档

- [平台对比](docs/comparison.md) · [功能稳定性](docs/feature-stability.md) · [常见问题](docs/faq.md)
- [HTTP API](docs/api-v1.md) · [GraphQL](docs/graphql.md) · [avenQL](docs/avenql.md) · [权限](docs/permissions.md)

Aven 是独立项目，与 Railway 无关联，也不包含 Railway 的源代码。Aven 仍处于早期阶段；用于生产环境前请查看功能验证范围，并在升级前[备份数据和加密密钥](docs/self-hosting.md#8-backups-and-upgrades)。详细文档提供英语和部分韩语版本。

[参与贡献](CONTRIBUTING.md) · [安全问题报告](SECURITY.md) · [AGPL-3.0-only](LICENSE)
