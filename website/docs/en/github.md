---
title: Deploy from GitHub
description: Connect a repository and deploy on every push.
---

Once a repository is connected, ==every push to the chosen branch starts a new deployment==.

```try /?project=prj_demo&env=env_prod&svc=svc_api&tab=settings
# Deploy only commits that pass CI
- Turn on **Wait for CI** in the Source section.
- Select **Deploy** in the bar that shows your staged change. => call PATCH /instances/*?deploy=1
- Wait for the deployment to finish. => live
```

## 1. Prepare the server

A server admin does this once. Create an app in GitHub under **Settings → Developer settings → OAuth Apps** with this callback URL. Replace the address with your own dashboard address.

```
https://aven.example.com/api/github/oauth/callback
```

Add the values you receive to `/etc/aven/aven.env` on the main server and restart it. The installer has already generated a webhook secret.

```
AVEN_GITHUB_CLIENT_ID=your_id
AVEN_GITHUB_CLIENT_SECRET=your_secret
```

```sh
sudo systemctl restart aven-server
```

## 2. Deploy a repository

Select **Add → GitHub repository** on the canvas and choose the repository. Then check the branch under **Source** in the service settings.

## Control automatic deployments

| Setting | What it does |
| --- | --- |
| Wait for CI | Deploys only commits that pass GitHub CI |
| Root directory | Sets the folder of this service in a monorepo |
| Watch paths | Deploys only when a push touches these paths |

In a monorepo, ==set both the root directory and the watch paths==. A push that only changes another service then does not redeploy this one.

## When a push does not deploy

- Check that you pushed the branch connected to the service.
- In the GitHub repository, look at recent deliveries under **Settings → Webhooks**.
- If you set watch paths, check that the changed files are inside them.

To get a preview for every pull request, see [Environments and PR previews](environments.md).
