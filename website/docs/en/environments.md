---
title: Environments and PR previews
description: Create a staging environment and preview every pull request.
---

An environment runs the same project in a separate space. Each has its own variables, domains and volumes, so ==a change you are testing does not affect production==.

```try /settings/?section=environments
# Turn on PR previews
- Select **Turn on PR environments**.
- Turn on **Use PR environments** and select **Save**. => call PATCH /projects/*
```

## Create staging

Under **Settings → Environments**, select **New environment** and copy production. The CLI can do it too.

```sh
aven environment new staging --copy-from production
```

Settings and variables are copied. The data in volumes is not. In staging, replace production values such as payment keys with test ones.

## Bring tested changes to production

This shows how the two environments differ and stages the changes after you confirm.

```sh
aven environment sync production --from staging
```

The staged changes take effect when you select **Deploy** in the change bar of the dashboard. Domains and node placement are left alone.

## How PR environments work

| In the pull request | What Aven does |
| --- | --- |
| You open it | Copies the base environment to one named after the pull request number and deploys it |
| You push a commit | Deploys the new commit |
| You close it | Deletes the environment with its containers and volumes |

This needs a [GitHub connection](github.md), and the repository webhook has to receive Pull requests events.

> A PR environment copies the variables of its base environment. ==Choose staging as the base== so code in a pull request never sees production secrets. Pull requests from forks are off by default.

## Protect production

Turn on **Restricted** for an environment to let only project admins reach its variables, logs and settings. Automatic deployments continue.
