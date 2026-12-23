# Aven website

The website for Aven, a self-hosted PaaS. It runs at [aven.turin.my](https://aven.turin.my) and also serves the installer at `install.aven.turin.my`.

It is a small Laravel 13 app with no database, sessions or build step: Blade views, plain CSS and JS in `public/`, and self-hosted fonts.

## Layout

| Path | What it holds |
| --- | --- |
| `lang/en/site.php`, `lang/ko/site.php` | All page copy, English (`/`) and Korean (`/ko`) |
| `config/compare.php` | The Aven vs Railway / Coolify / Dokploy table, with a source link per cell |
| `config/site.php` | Install host, fallback release and the `aven up` transcript shown on the page |
| `resources/views/home.blade.php` | The landing page |
| `docs/`, `config/docs.php` | The documentation at `/docs` and `/ko/docs`, one Markdown file per page. [How to write a page](docs/README.md) |
| `app/Support/DocsMarkdown.php`, `resources/views/docs/`, `public/js/docs.js` | Markdown rendering, with `try` and `video` blocks |
| `app/Http/Controllers/InstallController.php` | `install.aven.turin.my`: serves `install-server.sh` from Aven's `main` (cached for 5 minutes, last good copy kept as a fallback) and an HTML preview for link crawlers |
| `app/Http/Controllers/ReportController.php` | `report.aven.turin.my`: receives failed-install reports into `storage/app/private/install-reports` |
| `app/Http/Controllers/AdminController.php`, `resources/views/admin/` | `admin.aven.turin.my`: lists those reports with counts by cause, step, version and distribution, behind HTTP Basic sign-in (`app/Http/Middleware/AdminBasicAuth.php`) |
| `app/Support/DiscordEmbed.php`, `app/Support/StructuredData.php` | Discord link embeds and JSON-LD |
| `resources/views/llms*.blade.php`, `sitemap.blade.php` | `/llms.txt`, `/llms-full.txt`, `/sitemap.xml` |
| `public/` | CSS, JS, fonts, images, the live dashboard demo and videos |
| `Dockerfile`, `docker/Caddyfile` | FrankenPHP image listening on `:8080` |

## Run it locally

With PHP 8.4+ and Composer:

```sh
composer install
cp .env.example .env
php artisan key:generate
php artisan serve
```

Without PHP on the host, use Docker:

```sh
docker build -t aven-site .
docker run --rm -p 8080:8080 -e APP_KEY=base64:$(openssl rand -base64 32) aven-site
```

Run these from `website/`. Then open http://localhost:8080 (or http://localhost:8080/ko).

## Deploy

The production site runs on Aven itself and is deployed with `aven up` from this directory. It needs one variable, `APP_KEY`; everything else has defaults in the `Dockerfile`.

`admin.aven.turin.my` answers 404 until `AVEN_ADMIN_PASSWORD_HASH` is set to a `password_hash()` value, for example the output of `php -r 'echo password_hash("your password", PASSWORD_DEFAULT), PHP_EOL;'`. The user name is `admin` (`AVEN_ADMIN_USER`) and times are shown in `Asia/Seoul` (`AVEN_ADMIN_TIMEZONE`). Reports and the admin site read the same `storage/app/private/install-reports` volume.

## Contributing

Corrections are welcome, especially to the comparison table: every cell links to its source, so please include a link when you change one. Use the same issues and pull requests as the rest of the repository; see [CONTRIBUTING.md](../CONTRIBUTING.md).

## License

[AGPL-3.0-only](../LICENSE), like the rest of Aven. Fonts and other bundled third-party files are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
