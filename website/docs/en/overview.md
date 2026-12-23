---
title: A tour of Aven
description: What Aven does and how the dashboard is laid out, in five minutes.
---

Aven is a deployment platform you install on your own server. It runs apps and databases as Docker containers and puts domains, HTTPS certificates, logs and backups in one dashboard. ==You pay for the server and nothing else==.

```try /?project=prj_demo&env=env_prod
# Look around an example project
- Select the **api** card on the canvas. The service panel opens. => open svc=svc_api
- Open the **Variables** tab. `DATABASE_URL` refers to postgres. => open tab=variables
- See CPU and memory in the **Metrics** tab. => open tab=metrics
- Select the server icon in the left menu to open **Nodes**. => open /nodes/
```

## Words to know

| Word | Meaning |
| --- | --- |
| Project | A group of services that belong together. In the example it is acme-shop. |
| Environment | A separate space inside a project, such as production or a test copy. |
| Service | One app or database. Each card on the canvas is a service. |
| Deployment | One version of a service, built and started. |
| Node | A server that runs the containers. |

The dashed lines between cards are variable references. When api refers to the address of postgres, the two cards are connected.

## Where to go next

1. [Install Aven](install.md) on a server.
2. [Deploy your first service](first-service.md).
3. Connect [variables](variables.md) and [databases](databases.md).

The [feature stability table](https://github.com/turin-dev/aven/blob/main/docs/feature-stability.md) shows how mature each feature is.
