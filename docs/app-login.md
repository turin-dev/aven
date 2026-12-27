# Require Aven login for an app

[Documentation index](overview.md)

A domain can require an Aven sign-in before anyone reaches the app behind it. Use it for internal tools, staging sites and dashboards that have no login of their own.

Turn it on in the service's **Settings → Networking**, edit the domain, then **Require Aven login**. It applies at once, without a redeploy.

## Who gets in

Everyone signs in on the normal Aven login page, so passwords, SAML SSO, passkeys and two-factor authentication all apply. After that, a user needs at least **viewer** access to the project. In a [restricted environment](permissions.md) only project admins get in.

A signed-in user stays signed in to the app for 24 hours. After that the browser goes through the dashboard again, which is silent while the dashboard session is valid.

Aven checks the session, the account and the project access again on every request and remembers a positive answer for 10 seconds. Signing out of the dashboard, disabling a user, removing them from the project or restricting the environment therefore takes effect within about 10 seconds. WebSockets are checked when they connect and are closed after one hour at most. Other long responses, such as server-sent events, run until they end.

## What visitors see

| Request without a valid login | Response |
| --- | --- |
| A page opened in a browser | Redirect to the Aven login, then back to the same address |
| Any other method, `fetch`/XHR, a WebSocket, a command-line client | `401` |
| Signed in, but no access to the project | `403` |
| Aven cannot check the login | `503` or `502` |

Aven also refuses writes and WebSockets that a page on another origin starts (`403`), including pages on a sibling subdomain. Cross-origin preflight (`OPTIONS`) requests carry no cookies and get `401`. API tokens do not open the app. The `Authorization` header is passed to the app untouched.

## Paths without a login

Webhooks and health checks cannot sign in. List their paths under the switch, one per line, up to 20:

- `/healthz` opens that path only.
- `/webhooks/*` opens `/webhooks` and everything below it.

Anyone on the internet can call these paths with any method, so the app must verify webhook signatures itself. Only letters, digits and `- . _ /` or a tilde are allowed, and `/*` is refused. A request matches only when its path is written plainly. If it contains percent-encoding, a semicolon, a backslash, a double slash or dot segments, it needs a login, because the app could read it as a different path. Matching is case-sensitive and happens before path rules and edge rewrites. On a domain with such paths, Aven also removes the `X-Original-URL`, `X-Rewrite-URL` and `X-Override-URL` headers that visitors send, because some frameworks use them as the request path.

## What the app receives

Aven removes its own cookies and every `X-Aven-*` header the visitor sent, on all paths. With **Send user details to the app** on, it adds these headers:

| Header | Value |
| --- | --- |
| `X-Aven-User-Id` | Aven user ID |
| `X-Aven-User-Email` | Email address |
| `X-Aven-User-Name` | Display name, percent-encoded UTF-8 |
| `X-Aven-User-Role` | Role in the project: `viewer`, `member` or `admin` |

On public paths the headers are empty. Trust them only on requests that arrive through the protected domain. Other services in the same environment, a TCP proxy, or a second domain without the login reach the app directly and can send any header.

## Requirements

- HTTPS. A domain with TLS mode **HTTP only** is refused unless a proxy in front terminates TLS and **trust X-Forwarded-Proto** is on.
- `AVEN_PUBLIC_URL`, so visitors can be sent to the dashboard. They must be able to reach it.
- A supported node. Remote nodes need an up-to-date `aven-agent`. Turning the switch on, or moving a protected service, is refused while the node is offline or its agent is too old. If an old agent ends up serving a protected domain anyway, Aven locks the domain on that node, and visitors see a password prompt nobody can pass until the agent is upgraded.
- A redirect domain and the Aven dashboard itself cannot require a login.

## How it behaves with other features

- **Failure.** If `aven-server` is down, or a remote node's agent is down or disconnected, protected apps are unavailable. They are never opened. Public paths also close while the server or agent process on that node is stopped.
- **CDN and edge rules.** The login comes first. Responses of a protected domain are never stored in Aven's CDN cache, and they carry headers that tell a CDN in front, such as Cloudflare, not to store them.
- **Sleeping services.** A visitor who is not signed in does not wake the service. Their requests still count as traffic, so they can delay it from falling asleep.
- **Certificates.** ACME challenges and Aven's domain check are answered without a login.
- **Basic auth** can be used together with the login. It is checked first.
- **Wildcard domains** ask for a login on each host name separately.
- **Other domains.** The switch is per domain. A second domain of the same service stays open until you turn it on there too.
- **Copies.** Duplicated and PR preview environments keep the login on the domains generated for them. Environment sync never changes domains.
- **Downgrades.** An Aven version without this feature ignores the setting and serves the app openly. Remove protected domains before you downgrade.

## API and Infrastructure as Code

```json
{ "login": { "enabled": true, "public_paths": ["/webhooks/*"], "identity_headers": false } }
```

Send it to `PATCH /api/services/{sid}/instances/{eid}/domains/{host}`, or put the same `login` object on a custom domain in the project config. The object replaces the previous one and must contain `enabled`. `{"enabled": false}` turns the login off, and so does `null` on this endpoint. When a list of domains omits `login`, the current setting stays, so older clients and config files cannot open an app by accident.

Turning the login on or off and changing its paths are recorded in the project activity and the audit log. Each sign-in to an app is recorded in the audit log as `auth.app_login`.
