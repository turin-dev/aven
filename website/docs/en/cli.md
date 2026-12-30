---
title: Deploy with the CLI
description: Send a folder from your computer to your server, without Git.
---

This recording signs in with the aven command, uploads a folder and changes a variable on a real server. The app had been built once before, so the build is quick, and waiting time has been shortened. This version prints some server log lines in Korean.

```video cli
# Deploy a folder with aven up
0:04 Sign in
0:07 Link the folder to a service
0:10 Deploy
0:18 Check the status
0:21 Change a variable and deploy again
0:27 See the new value in the logs
```

## 1. Install and sign in

The **CLI** page of your dashboard shows the install command for your server. On Linux and macOS it looks like this. Replace the address with your own dashboard address.

```sh
curl -fsSL https://aven.example.com/install.sh | sh -s -- --server https://aven.example.com
aven login --email you@example.com https://aven.example.com
```

On Windows, run this in PowerShell.

```powershell
& ([scriptblock]::Create((irm https://aven.example.com/install.ps1))) -Server https://aven.example.com
aven login --email you@example.com https://aven.example.com
```

Leave out `--email` to sign in as `admin@local`.

## 2. Create a service and link it

Open a project in the dashboard and create a service with **Add → Empty service**. Then link the folder that holds your code.

```sh
aven link -p hello -s web
```

> ==Use an empty service for this==. If you run `aven up` on a service created from an image, a later `aven variables --deploy` deploys the original image again and your uploaded code is gone.

## 3. Deploy

```sh
aven up
```

It uploads the folder and shows the build log. You are done when it prints `status: live`. It leaves out `.git`, `node_modules` and the files listed in `.gitignore`.

## Everyday commands

| Command | What it does |
| --- | --- |
| `aven status` | Shows the service and its latest deployment |
| `aven logs` | Follows the runtime log |
| `aven logs --build` | Shows the last build log |
| `aven variables --set KEY=value` | Changes a variable |
| `aven redeploy` | Deploys the same image with the changed variables |
| `aven ssh` | Opens a shell in a running container |

## Use it in CI

Create a token and store it as `AVEN_TOKEN` in your CI secrets. Set `AVEN_URL` to your dashboard address.

```sh
aven tokens create --name ci --project hello --role member --expires-days 90
```

The [CLI reference](https://github.com/turin-dev/aven/blob/main/docs/cli.md) lists every command.
