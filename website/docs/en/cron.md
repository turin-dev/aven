---
title: Scheduled jobs
description: Run a service at set times.
---

With a cron schedule, a service starts at the set time, does its work and exits. Use it for cleanup, reports and synchronisation.

```try /?project=prj_demo&env=env_prod&svc=svc_worker&tab=settings
# Run worker every night
- Scroll down to **Cron schedule** and select the `0 3 * * *` button. You see the next run times.
- Select **Deploy** in the bar that shows your staged change. => call PATCH /instances/*?deploy=1
- Wait for the deployment to finish. => live
```

## Write a schedule

The fields are minute, hour, day, month and weekday.

| Schedule | Meaning |
| --- | --- |
| `*/15 * * * *` | Every 15 minutes |
| `0 3 * * *` | Every day at 03:00 |
| `0 9 * * 1-5` | On weekdays at 09:00 |

> ==Times are in UTC==. Convert them from your local time.

## Write a job

- ==The process has to exit when it is done==. Do not put a schedule on a web server that keeps running.
- Exit with code 0 on success and another code on failure.
- A run is skipped while the previous one is still going. One run can take up to 24 hours.
- Make the job safe to run twice, so a retry does no harm.

If the job shares code with a web service, create a second service from the same repository and change only its start command.

To hear about failures, choose the **Cron failed** event in your [alerts](alerts.md). This feature is still experimental, so check that important jobs really ran.
