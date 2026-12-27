# Aven website

The website for Aven, a self-hosted PaaS. It runs at [aven.turin.my](https://aven.turin.my) and also serves the installer at `install.aven.turin.my`.

It is a small Laravel 13 app with no database or build step (only the admin host uses sessions): Blade views, plain CSS and JS in `public/`, and self-hosted fonts.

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
| `app/Http/Controllers/AdminController.php`, `resources/views/admin/`, `public/css/admin.css` | `admin.aven.turin.my`: lists those reports with counts by cause, step, version and distribution, behind Basic sign-in or Turin Auth (`app/Http/Middleware/AdminAccess.php`) |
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

In the default `AVEN_ADMIN_AUTH=basic` mode, `admin.aven.turin.my` answers 404 until `AVEN_ADMIN_PASSWORD_HASH` is set to a `password_hash()` value, for example the output of `php -r 'echo password_hash("your password", PASSWORD_DEFAULT), PHP_EOL;'`. The user name is `admin` (`AVEN_ADMIN_USER`) and times are shown in `Asia/Seoul` (`AVEN_ADMIN_TIMEZONE`). Reports and the admin site read the same `storage/app/private/install-reports` volume.

### Turin Auth sign-in

The official admin site can use the central authentication server instead of Basic auth. In Turin Auth, add the `reports:read` permission for the domain `admin.aven.turin.my`, create a role containing it, and grant that role to the administrators before switching modes.

Set all three variables explicitly, then redeploy with a stable `APP_KEY`:

```env
AVEN_ADMIN_AUTH=turin
SESSION_DRIVER=file
SESSION_ENCRYPT=true
```

Existing installations may still have `SESSION_DRIVER=array` or `SESSION_ENCRYPT=false` from the previous defaults. The admin host returns 503 before starting a session if Turin mode has a non-persistent driver or encryption is disabled. Other supported server-side drivers are `database`, `redis`, `memcached` and `dynamodb` when properly configured. Public routes and Basic mode are unaffected. No client secret or global management API key is needed. The client ID is the configured admin hostname, and the HTTPS callback is `/auth/callback` on that host. The issuer is pinned to `https://auth.turin.my`.

Only the admin host uses encrypted file sessions (the public site, installer and report receiver remain session-free). Keep the admin on HTTPS; the session cookie is host-only, Secure, HttpOnly and SameSite=Lax. Run one website replica or provide shared session storage. The authorization flow uses state, issuer binding and S256 PKCE; the access token is checked with Turin's introspection endpoint for every protected report request. Account disable and central session termination take effect immediately; permission changes may take up to the access token lifetime. No ID or refresh token is used or retained. When an access token expires, the browser goes through the authorization flow again, using the central SSO session if it is still active.

The admin login fails closed when Turin Auth is unavailable, and never falls back to Basic automatically. To roll back, explicitly set `AVEN_ADMIN_AUTH=basic` and keep the configured Basic password hash. Logout clears the local session and requests central logout.

## Contributing

Corrections are welcome, especially to the comparison table: every cell links to its source, so please include a link when you change one. Use the same issues and pull requests as the rest of the repository; see [CONTRIBUTING.md](../CONTRIBUTING.md).

## License

[AGPL-3.0-only](../LICENSE), like the rest of Aven. Fonts and other bundled third-party files are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
