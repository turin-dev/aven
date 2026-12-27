---
title: Add servers
description: Connect other servers as nodes and spread your services across them.
---

The first server you installed runs the dashboard. Other servers join it as nodes. A node only gets `aven-agent`, which makes the connection to the main server itself.

```try /nodes/
# Create a join command
- Select **Add node**, then **Create install command**. You get the command to run on the new server. => call POST /nodes/join-tokens
```

No node really joins in the example. On your own server, the new node appears in the list shortly after you run the command.

## What you need

- The dashboard address of the main server has to start with https://.
- The new server has to be amd64 or arm64 Linux with Docker and systemd.
- Ports 80 and 443 of the new server have to be free.

## The join token

The command contains ==a token that works once==. It is valid for one hour by default. Do not share it.

## Place a service on the new node

Choose the node in the **Scaling** section of the service settings and deploy.

> ==Back up your data before you move a service== that has a volume. The Add node window lists what does not work on remote nodes yet.

## If the node does not appear

Read the agent log on the new server.

```sh
journalctl -u aven-agent -n 50 --no-pager
```

If the token has expired, create a new command. For private networks and Windows servers, see the [self-hosting guide](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.md).
