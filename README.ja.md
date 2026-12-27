# Aven

[English](README.md) · [한국어](README.ko.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [日本語](README.ja.md)

自分のサーバーにアプリとデータベースをデプロイし、ひとつのダッシュボードで管理できます。Docker で動作し、Kubernetes は不要です。

![Aven のデモ：環境変数を追加し、新しいデプロイが稼働するまでを確認](docs/assets/demo.gif)

[クイックスタート](#クイックスタート) · [公式サイト](https://aven.turin.my) · [ドキュメント（英語）](docs/overview.md)

- **デプロイ：** Git リポジトリ、Docker イメージ、Compose ファイル、ローカルディレクトリから開始できます。
- **接続：** 同じ画面で Postgres や Redis を追加し、独自ドメインで HTTPS を有効にできます。
- **切り戻し：** ビルドと実行時のログを確認し、必要に応じてデプロイ履歴から以前のバージョンに戻せます。

## クイックスタート

Linux へのインストールには、systemd と Docker が使える amd64 または arm64 サーバーが必要です。ドメインなしでもローカルで試せます。公開 HTTPS には DNS の設定と必要なポートへのアクセスが必要です。[インストールガイド（英語）](docs/self-hosting.md)で変更内容と必要な権限を確認できます。

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh   # 先に内容を確認
sh install-server.sh
```

一般ユーザーで実行してください。必要な `sudo` 権限はスクリプトが要求します。

[Linux へのインストール](docs/quick-start.md) · [Windows ホスト](docs/windows-native.md) · [CLI リファレンス](docs/cli.md)

## ドキュメント

- [他サービスとの比較](docs/comparison.md) · [機能の安定性](docs/feature-stability.md) · [よくある質問](docs/faq.md)
- [HTTP API](docs/api-v1.md) · [GraphQL](docs/graphql.md) · [avenQL](docs/avenql.md) · [権限](docs/permissions.md)

Aven は独立したプロジェクトで、Railway との提携はなく、Railway のソースコードも含みません。まだ開発初期のため、本番運用前に検証済みの機能を確認し、更新前には[データと暗号鍵をバックアップ](docs/self-hosting.md#8-backups-and-upgrades)してください。詳しいガイドは英語と一部韓国語で提供しています。

[貢献方法](CONTRIBUTING.md) · [セキュリティの報告](SECURITY.md) · [AGPL-3.0-only](LICENSE)
