---
title: Domains and HTTPS
description: Give a service a generated address or your own domain.
---

When you add a domain, Aven's proxy ==obtains and renews the certificate==. There is no web server to configure.

```try /?project=prj_demo&env=env_prod&svc=svc_store
# Add both kinds of domain
- Open the **Settings** tab. => open tab=settings
- Under Public networking, select **Generate domain**, then select it again in the form that opens. => call POST /domains
- Select **Custom domain**, enter `shop.example.com` and select **Add domain**. => call POST /domains
```

## Generated addresses

**Generate domain** creates an address under the base domain of the server. It needs two things.

- `AVEN_BASE_DOMAIN` in the server settings
- A wildcard DNS record for that domain. For example, `*.example.com` has to point at the server.

If you installed without a base domain you get the error "`AVEN_BASE_DOMAIN` is not set". Add the value to `/etc/aven/aven.env` on the main server and restart it.

```sh
sudo systemctl restart aven-server
```

## Your own domain

1. Enter the address under **Custom domain**.
2. Add the records shown on the page at your DNS provider.
3. Once DNS has spread, the certificate is issued and the status changes.

You can also add a domain and check its status with the CLI.

```sh
aven domain shop.example.com
aven domain status shop.example.com
```

## If it does not connect

- Ports 80 and 443 of the server ==have to be reachable from the internet== to get a certificate.
- Do not create an AAAA record if the server does not answer over IPv6. Visitors who prefer IPv6 would fail to connect.
- For a 502, check that the port of the domain matches the port your app uses.
