# Security policy

## Supported versions

Aven is before 1.0. Security fixes go into `main` and ship in the next release. Only the latest release gets fixes; there are no backports to older minor versions.

| Version | Security fixes |
| --- | --- |
| latest release (currently 0.4.x) | yes |
| older releases | no, upgrade to the latest release |
| `main` | yes, fixed first |

## Reporting a vulnerability

Do not report vulnerabilities in public issues, discussions or pull requests.

Use GitHub's private vulnerability reporting: [Security → Report a vulnerability](https://github.com/turin-dev/aven/security/advisories/new). Include:

- the affected version or commit,
- what an attacker can do and what access they need first (anonymous, project member, server admin, a node on the mesh),
- steps or a proof of concept to reproduce it.

Do not include real credentials, private keys or user data. Do not test against servers you do not operate.

## What to expect

Aven is maintained by a small team, so these are targets rather than guarantees:

- acknowledgement within 3 days,
- a first assessment (confirmed or not, severity) within 7 days,
- a fix for critical and high-severity issues within 30 days, with progress updates in the advisory.

Once a fix is released, we publish a GitHub security advisory (with a CVE where it applies) and a **Security** entry in [CHANGELOG.md](CHANGELOG.md), and credit the reporter unless they ask not to be named. Please keep the details private until the advisory is published, or until 90 days after the report if no fix has shipped by then.

## Scope

In scope: `aven-server`, `aven-agent`, the `aven` CLI, the installers and scripts in this repository, the web dashboard, and the container and proxy configuration Aven generates.

Out of scope: vulnerabilities in the applications you deploy on Aven, in Docker, Caddy or other upstream software (report those upstream; tell us if Aven's configuration makes them worse), and findings that need root on the host Aven runs on. Aven runs as root and manages Docker, so root on the host already controls it.
