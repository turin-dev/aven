---
title: Scaling
description: Run more replicas and let Aven adjust them to the load.
---

Replicas are the number of containers that run the same service. With more than one, the proxy spreads requests between them.

```try /?project=prj_demo&env=env_prod&svc=svc_api
# Add a replica
- Open the **Settings** tab. => open tab=settings
- Under **Scaling**, change the replicas to 2 and select **Apply now without redeploying**. => call POST /scale
```

## Check before you scale

- Sessions and uploads stored inside a container differ between replicas. ==Keep sessions in Redis and files in a bucket or another external store==.
- A scheduled job inside the app runs once per replica. Move it to its own service.
- Every replica opens its own database connections. Check the connection limit.

## Autoscaling

Turn on **Settings → Scaling → Autoscaling** and set the minimum, the maximum and a target. Aven adds replicas when the load passes the target and removes them slowly when it drops.

```sh
aven scale 3
aven scale --auto --min 1 --max 5 --cpu 70
aven scale --off
```

## Make one replica bigger

For work that cannot run in parallel, raise the CPU and memory limits of the replica on the same page. If one server is not enough, [add another](servers.md).
