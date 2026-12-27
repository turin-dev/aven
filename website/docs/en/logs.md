---
title: Logs and metrics
description: Find the request that went wrong and see what a service uses.
---

Everything your app writes to standard output and standard error ends up in the logs. ==You can search all services of an environment on one page==.

```try /logs/
# Find the checkout requests
- Enter checkout in the log filter. Only the checkout requests of api remain. => call GET /environments/*/logs?q=checkout
- Select the top icon in the left menu to return to the canvas and open the **api** card. => open svc=svc_api
- In the **Metrics** tab, look at CPU and memory for the same time. => open tab=metrics
```

## Filters

| Enter | To find |
| --- | --- |
| `checkout` | Lines with the word |
| `"payment failed"` | Lines with the exact phrase |
| `checkout -200` | Lines with checkout and without 200 |

The CLI uses the same syntax.

```sh
aven logs --filter 'checkout -200'
aven logs --errors
```

## Where to look first

- **A deployment failed.** Read its [build and deploy logs](deployments.md).
- **The app is slow.** See whether CPU reaches its limit in the metrics. If it does, [add replicas](scaling.md).
- **The app restarts now and then.** See whether memory climbs to its limit.

To combine conditions and count results, use [avenQL](https://github.com/turin-dev/aven/blob/main/docs/avenql.md) on the **Query** page.
