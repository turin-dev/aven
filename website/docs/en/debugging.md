---
title: Troubleshooting
description: Narrow down a problem with logs, a shell and network checks.
---

When a service misbehaves, ==look before you change anything==. You can open a shell in a running container and see the values your app really receives.

```try /?project=prj_demo&env=env_prod&svc=svc_api&tab=shell
# Look inside a container
- Select **Connect** to open a shell.
- Type `env` and press Enter. You see the variables the app received.
- Go to the **Deploy** tab and select **View logs**. => call GET /build-logs
```

The example shell imitates a few commands only. Opening a real shell is recorded in the activity log. The commands you type are not.

## Find it by symptom

### You get a 502

The proxy cannot reach your app.

1. See whether the service is online.
2. Check in the logs that the app listens on the port in `PORT`.
3. If it listens on `localhost` only, change it to `0.0.0.0`.

### It keeps restarting

Read the last lines of the [logs](logs.md). If it ends without an error, it may have reached its memory limit. Check the metrics.

### A changed variable has no effect

Check that you deployed the change. If `env` in the shell does not show the new value, the previous deployment is still running.

### It cannot reach another service

Test the name and the port.

```sh
aven netdiag postgres 5432
```

## From your terminal

```sh
aven ssh
aven ssh -- env
aven logs --errors
```

> ==Files you change in the shell are gone after the next deployment==. Once you know the cause, fix the code or the settings and deploy again.

For problems with Aven itself, see [Troubleshooting in the self-hosting guide](https://github.com/turin-dev/aven/blob/main/docs/self-hosting.md#troubleshooting).
