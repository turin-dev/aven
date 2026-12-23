---
title: Traces
description: See where a slow request spent its time.
---

A trace shows the steps of one request in order. It helps you find slow database queries and external calls that are hard to see in logs.

```try /traces/
# Look into a checkout request
- Select **Errors only** to keep the failed requests.
- Select a **POST /api/checkout** row. The bars show the time of each step. => call GET /traces/*
```

==Start with the longest bar==. In this example, the database query `SELECT orders` takes a large share.

## Turn it on

Turn on a service in **Tracing settings** on the **Traces** page. Requests to its public domain are recorded right away.

To see the steps inside your app, add OpenTelemetry to it and deploy again. Aven provides the address to send to as a variable. For Node.js you can start with these packages.

```sh
npm install @opentelemetry/api @opentelemetry/auto-instrumentations-node
```

Change the start command like this.

```
node --require @opentelemetry/auto-instrumentations-node/register server.js
```

## Filters

| Filter | Finds |
| --- | --- |
| `@status:error` | Failed requests |
| `@http.route:/api` | Requests to a route |
| `@duration:>500` | Requests that took longer than 500 ms |

If you have a trace ID, paste it into the field at the top left to open it. When your app writes the trace ID to its logs, you can go from a log line to its trace.
