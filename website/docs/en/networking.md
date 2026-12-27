---
title: Connect services
description: Let services talk to each other without exposing them.
---

Services in the same environment share a private network. ==The name of a service is its address==.

```try /?project=prj_demo&env=env_prod&svc=svc_store
# See how storefront calls api
- Open the **Variables** tab of storefront. Select the eye icon next to `API_URL` to see how it refers to api. => open tab=variables
- Close the panel and open the **api** card. => open svc=svc_api
- In the **Settings** tab, open **Connection examples** under Private networking. => open tab=settings
```

## Addresses

| Address | Use it |
| --- | --- |
| `http://api:8080` | From services in the same environment |
| `http://api.production.aven.internal:8080` | When you need the full name |
| A variable reference | When the value has to follow a changed name or port |

==We recommend the reference==. If you rename the service, the next deployment picks it up.

```
API_URL=http://${{api.AVEN_PRIVATE_DOMAIN}}:8080
```

Inside the private network, use http and leave out https.

## When a connection fails

The app has to listen on `0.0.0.0` or ::. If it listens on `localhost` only, other containers cannot reach it.

You can test a name and a port from inside a running container.

```sh
aven netdiag api 8080
```

Private addresses do not cross environments. A service in staging cannot reach one in production by name.

## TCP from outside

To open a protocol other than HTTP to the outside, turn on the TCP proxy. The node that runs the service needs a public IP.

```sh
aven tcp-proxy enable --port 5432
```

> Open a database to the internet only when you have to, and close it afterwards with `aven tcp-proxy disable`.
