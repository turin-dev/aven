---
title: AI agent
description: Ask about your services and hand over tasks you confirm.
---

The agent reads services, deployments, logs and metrics with your permissions and answers your questions. ==It always asks before it changes anything==.

```try /?project=prj_demo&env=env_prod
# Ask the agent
- Open **Agent** at the top right and select **Summarize the service status**. => call POST /ai/runs
- When the answer appears, type **Find recent error logs**. => call POST /ai/runs
```

The answers in this example are prepared. On your server, the model you connect answers.

## Connect a model

Aven does not include a model. A server admin enters the address, model name and key of an OpenAI-compatible API. The model has to support tool calls. You pay the model provider.

> ==Logs are sent to the model without redaction==. If they contain personal data or secrets, clean them up before you connect one. You can also connect a model you run yourself.

## What it can do

| Kind | Examples |
| --- | --- |
| Right away | Read service status, deployments, logs, metrics and variable names |
| After you confirm | Restart, redeploy, change variables, roll back |
| Not available | Create services, open pull requests, read variable values |

## Ask good questions

Name the service and the time to get a better answer.

- "Find out why api has been slow since yesterday evening"
- "Look in the logs for the reason the last deployment of web failed"

## In the terminal

```sh
aven agent -p "Summarize recent errors in api"
```

It asks before it makes a change. The feature is experimental, so check its answers against the logs and metrics.
