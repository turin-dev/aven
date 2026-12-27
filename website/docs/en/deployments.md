---
title: Deployments and rollback
description: Read deployment logs and return to an earlier version when something breaks.
---

A deployment is built, started and health-checked before it becomes active. Traffic moves only after the new containers pass the check, so ==a failed deployment does not replace the version that is running==.

Services with a volume are the exception. Their old container stops first, so they are briefly unavailable, and it starts again if the new deployment fails. See [Health checks and zero downtime](healthchecks.md).

```try /?project=prj_demo&env=env_prod&svc=svc_api
# Return to an earlier version
- Select **View logs** on the active deployment. The build log opens. => call GET /build-logs
- Close the deployment. Under **History**, open the three-dot menu of an earlier deployment, choose **Rollback** and confirm. => call POST /rollback
- Wait until the new deployment is **Active**. => live
```

## What starts a deployment

- A push to the connected GitHub branch
- **Deploy** on staged changes in the dashboard
- `aven up` or `aven redeploy` in the CLI

## Redeploy or rollback

| Action | Image | Use it to |
| --- | --- | --- |
| Redeploy | The chosen deployment's image, no build | Restart with changed variables |
| Rollback | An earlier deployment's image, no build | Undo a bad release |
| Deploy latest commit | A new build | Deploy the newest code without a push |

A rollback returns the container image. ==The contents of your database stay as they are==, so check your [backups](backups.md) too if the release changed the schema.

## When a deployment fails

1. Read the build log under **View logs**. Errors from build commands are here.
2. If the build succeeded, read the **Deploy logs**. They show why an app exited while starting.
3. If it stopped at the health check, make sure the app accepts requests on the port in `PORT`.
