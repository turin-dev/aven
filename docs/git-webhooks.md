# Git push deploys and deploy webhooks

[Documentation index](overview.md) · [한국어](git-webhooks.ko.md)

Aven can deploy a service in two ways besides the dashboard, the CLI and [GitHub](self-hosting.md#5-configure):

- **Git connections** deploy the exact commit you push to GitLab, Gitea or Forgejo, on hosted or self-hosted servers.
- **Deploy webhooks** are secret URLs that deploy a service's current configuration when something sends a POST request.

Your Git server must be able to reach Aven at `AVEN_PUBLIC_URL`.

## Connect GitLab, Gitea or Forgejo

A project admin adds the connection once per Git server and project.

1. Open **Settings → GitHub and webhooks → GitLab · Gitea · Forgejo** and choose **Add connection**.
2. Pick the provider and enter the **instance URL**. This is the part of a repository URL before the owner, including any port and subpath:

   | Repository | Instance URL |
   | --- | --- |
   | `https://gitlab.com/acme/app` | `https://gitlab.com` |
   | `https://git.example.com:8443/acme/app` | `https://git.example.com:8443` |
   | `https://example.com/gitea/acme/app` | `https://example.com/gitea` |

3. Fill in **SSH host** only if SSH repository URLs use another host, for example `ssh.example.com:2222`.
4. Copy the webhook URL and the secret. The secret is shown once. Rotate it if you lose it.

Then register the webhook on the Git server.

### GitLab

1. Open the project's (or group's) **Settings → Webhooks → Add new webhook**.
2. Paste the URL, and the secret into **Secret token**.
3. Select **Push events**. Add **Pipeline events** if a service uses *Wait for CI*.
4. A self-managed GitLab blocks webhooks to private addresses by default. If Aven is on your LAN, an administrator must allow it under **Admin → Settings → Network → Outbound requests**.

GitLab's **Test → Push events** sends the latest commits as a normal push, so it can deploy.

### Gitea

1. Open the repository's **Settings → Webhooks → Add webhook → Gitea**.
2. Paste the URL into **Target URL** and the secret into **Secret**. Keep **POST** and **application/json**.
3. Select **Push events**. For *Wait for CI*, choose custom events and add **Workflow Run**. This needs a Gitea version that offers the event.
4. If Aven has a private address, allow it in Gitea's `[webhook] ALLOWED_HOST_LIST`.

**Test delivery** confirms the connection and does not deploy.

### Forgejo

Follow the Gitea steps and choose **Forgejo** as the webhook type. *Wait for CI* is not supported: Aven skips the push and says so on the deployment. Turn the setting off, or call a [deploy webhook](#deploy-webhooks) as the last step of your workflow.

### Set up the service

1. Set the service's repository URL and branch, and keep auto deploy on.
2. For a private repository, use the SSH URL (`git@git.example.com:acme/app.git` or `ssh://git@git.example.com:2222/acme/app.git`). Create an **SSH deploy key** in the service's Source settings and add its public key to the repository as a read-only deploy key. Aven records the server's host key on the first clone and rejects a different one later.

### Wait for CI

With *Wait for CI* on, a push waits until every pipeline (GitLab) or workflow run (Gitea) that Aven knows for that commit in that repository has finished without a failure. One failed or cancelled run skips the deployment. A GitLab pipeline that waits for a manual job has not finished.

Aven learns about runs only from the webhook, so the pipeline or workflow run events must be selected. Results count for the project of the connection that received them, and they are kept if they arrive before the push. If a result was lost, redeliver it from the Git server.

All pipelines of the commit count, including child, tag and merge request pipelines. To repeat a failed GitLab pipeline, retry its jobs. A new pipeline does not replace the failed one.

### What a push does

- Aven deploys every running service in the connection's project whose repository and branch match and that has auto deploy on. PR preview environments and stopped services are left alone.
- The deployment uses the pushed commit even if the branch has moved on. A push without a full commit SHA is rejected.
- [Watch paths](api-v1.md#config-as-code) apply when the push lists all its commits. GitLab and Gitea shorten the list for large pushes. If the list is missing or shortened, Aven deploys, because it cannot tell which files changed.
- Tags and deleted branches are ignored. A repeated delivery is ignored for 30 days if the first one created a deployment. To deploy the same commit again, use **Redeploy**.
- A push is not deployed while the service or project is suspended, its deploys are blocked, or the [deployment source policy](api-v1.md#guardrails) is on. That policy only allows approved GitHub organizations. Redeliver the webhook after the block is lifted.
- If the environment has [deploy protection](deploy-protection.md), the deployment waits for the approval or the end of the freeze window and then deploys the pushed commit.
- During maintenance with webhooks paused, pushes are answered but not deployed. Redeliver them afterwards. CI results are still recorded, and deployments that were already waiting continue after the maintenance.

The connection list shows the result of the last request. A connection's secret works only for its own project, but it covers every matching repository on that server. Use separate projects for teams that should not be able to deploy each other's services.

## Deploy webhooks

Each service has at most one deploy webhook per environment. Create it in the service's **Settings → Deploy → Deploy webhook**, or with the CLI:

```sh
aven deploy-hook create -s web -e production
```

The URL is shown once. Send a POST request to deploy:

```sh
curl -fsS -X POST "$AVEN_DEPLOY_HOOK"
```

The response is `202 {"id": "dep_…", "status": "queued"}`. Repository services build the latest commit of their branch, and image services pull their image again. The request body is ignored.

With [deploy protection](deploy-protection.md) the status can be `waiting`. If an approval is required, the deployment is pinned to the head of the branch at the time of the request. A new request replaces a deployment that is still waiting.

| Status | Meaning |
| --- | --- |
| `202` | Deployment created |
| `403` | Blocked by the deployment source policy |
| `404` | Unknown, rotated or revoked URL |
| `409` | The service is stopped, suspended, blocked, over its workspace's resource limit or has no source |
| `429` | More than 10 requests in a minute, or too many wrong URLs from this address. See `Retry-After` |
| `503` | Maintenance with webhooks paused |

Anyone with the URL can deploy, so keep it in your CI's secret store. **Rotate** replaces it and **Revoke** removes it, both immediately. Creating, rotating and revoking need a login session, because a scoped API token must not be able to create a credential that outlives it.

Aven stores only a hash of the URL's token and hides the token in its own logs and in `aven-proxy`'s logs. If another reverse proxy or a CDN sits in front of Aven, its access logs can still contain the full URL. Requests that reach the service are written to the audit log with the source address.
