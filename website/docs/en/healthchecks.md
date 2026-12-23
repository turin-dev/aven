---
title: Health checks and zero downtime
description: Send traffic to a new version only when it is ready.
---

Aven sends requests to the health check path of a new container and ==moves traffic after it answers correctly==. A path that succeeds only when the app is really ready means fewer errors during a deployment.

```try /?project=prj_demo&env=env_prod&svc=svc_api&tab=settings
# Change the health check path
- Scroll down and change the **Healthcheck path** to `/health`.
- Select **Deploy** in the bar that shows your staged change. => call PATCH /instances/*?deploy=1
- Wait until it passes the check and is **Active**. => live
```

## Write a health check

Return 200 when the app can handle requests.

```js
app.get('/health', async (req, res) => {
  await db.query('SELECT 1')
  res.send('ok')
})
```

==Leave out things you cannot fix==, such as an external payment service. If it went down, your deployments would fail too.

For a service that does not speak HTTP, change the type to TCP. Aven then only checks that the port is open.

## Apps that start slowly

The time limit is 60 seconds by default. Raise it if your app needs longer. During the check a container may restart twice. The third restart fails the deployment.

Put database migrations in **Add a pre-deploy command**. The command runs once before the app starts.

## Finish open requests

The previous container receives a signal before it stops. Let your app finish the requests it is working on.

```js
process.on('SIGTERM', () => server.close(() => process.exit(0)))
```

> A service with a volume is briefly unavailable during a deployment, because the old container stops first. This keeps two containers from opening the same data at once.
