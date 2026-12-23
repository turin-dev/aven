---
title: Variables and secrets
description: Add environment variables and refer to values from other services.
---

==A changed variable is staged first==. You can edit several and deploy them together.

```try /?project=prj_demo&env=env_prod&svc=svc_api
# Add a variable and deploy it
- Open the **Variables** tab. => open tab=variables
- Select **New variable**, enter `FEATURE_X` as the name and on as the value, then select **Add**.
- Select **Deploy** in the bar that shows your staged change. => call PATCH /instances/*?deploy=1
- Wait for the deployment to finish. The new container now uses the value. => live
```

## Refer to another service

A reference is replaced with the real value at deploy time, so you never have to copy a password.

```
DATABASE_URL=${{postgres.DATABASE_URL}}
API_URL=http://${{api.AVEN_PRIVATE_DOMAIN}}:8080
```

Type a dollar sign and two opening braces in the value field to choose from the available variables.

## Add many at once

Open the **RAW editor** and paste the contents of a `.env` file. The CLI can do it too.

```sh
aven variables --import .env
aven redeploy
```

## Seal a secret

A sealed variable is used at deploy time and never shown again in the dashboard, API or CLI. ==Sealing cannot be undone==. To see a value again you have to delete the variable and create it anew.

```sh
aven variables --seal SESSION_SECRET
```

If several services need the same value, store it once under **Shared variables**.
