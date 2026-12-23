---
title: Members and permissions
description: Invite your team and decide what each person can do.
---

Workspaces and projects have separate roles. A member of the workspace cannot see a project without access to it.

```try /settings/?section=members
# Invite a teammate
- Select **Invite**, enter `teammate@example.com` and select **Create invite link**. => call POST /invites
```

An invite link works once and expires after 7 days. If email is not set up on the server, send the link yourself.

## Project roles

| Role | Can do |
| --- | --- |
| Viewer | See status and logs. Secrets are hidden. |
| Member | Run services, including deployments, variables and domains |
| Admin | Also manage members and project settings |

Owners and admins of a workspace manage every project in it.

## Give out access

- ==Start people as Viewer and raise the role when they need it==.
- [Restrict the production environment](environments.md) so only project admins can work with it.
- ==Do not share accounts==. The activity log could no longer tell who changed something.

## Protect accounts

Everyone should add an authenticator app or a passkey under **Account settings → Security**. You can also require two-factor authentication for a whole workspace.

When someone leaves, remove them and change the secrets they knew. For automation, use an [API token](api-tokens.md) instead of a personal account.

The full rules are in [Permissions and workspaces](https://github.com/turin-dev/aven/blob/main/docs/permissions.md).
