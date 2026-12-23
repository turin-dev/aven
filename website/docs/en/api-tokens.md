---
title: API tokens and automation
description: Use Aven safely from CI and scripts.
---

An API token takes the place of a password. It has its own scope, role and expiry date, which makes it a good fit for automation.

```try /account/?section=tokens
# Create a token for CI
- Enter ci as the name and change the role to **Member**.
- Select **Create token**. The token is shown only this once. => call POST /tokens
```

## Deploy from GitHub Actions

Store the token as the repository secret `AVEN_TOKEN` and create a workflow. Replace the address and names with your own.

```yaml
name: deploy
on:
  push:
    branches: [main]
jobs:
  deploy:
    runs-on: ubuntu-latest
    env:
      AVEN_URL: https://aven.example.com
      AVEN_TOKEN: ${{ secrets.AVEN_TOKEN }}
    steps:
      - uses: actions/checkout@v4
      - run: curl -fsSL $AVEN_URL/install.sh | sh -s -- --server $AVEN_URL
      - run: ~/.local/bin/aven link -p hello -e production -s web
      - run: ~/.local/bin/aven up
```

If you only need to deploy on push, [Deploy from GitHub](github.md) is simpler. Use this when tests or a build have to run first.

## Choose a scope

| Scope | Can reach |
| --- | --- |
| Environment | One environment. Recommended for CI. |
| Project | All environments of one project |
| Workspace | The projects you can see in a workspace |
| Instance | Server operations, without access to projects |

==A token never has more access than the person who created it==. If that person loses access to a project, so does the token.

## Call the API

```sh
curl -H "Authorization: Bearer $AVEN_TOKEN" https://aven.example.com/api/projects
```

All requests are in the [HTTP API](https://github.com/turin-dev/aven/blob/main/docs/api-v1.md) and [GraphQL](https://github.com/turin-dev/aven/blob/main/docs/graphql.md) references.

## Stay safe

- ==Set an expiry date and create a separate token for each use==.
- If a token leaks, revoke it on the same page right away.
- Never commit a token to a repository.
