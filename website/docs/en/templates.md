---
title: Deploy a template
description: Start a popular app together with its database.
---

A template is a set of services that are already connected. ==Passwords are generated anew for every deployment==.

```try /templates/
# Start a status monitor
- Select **Uptime Kuma**, review the services it creates and select **Deploy**. => call POST /templates/uptime-kuma
- Wait for the first deployment to finish. => live
- Go to the **Settings** tab of the service. => open tab=settings
- To make it reachable, select **Generate domain**, then select it again in the form that opens. => call POST /domains
```

## Before you deploy

- Check the services and images the template will create.
- Some templates have required inputs that you must fill in.
- Afterwards they are ordinary services. You can change their variables, domains and volumes freely.

## Turn an environment into a template

Publish it from the environment menu, or export it with the CLI.

```sh
aven templates export-env > my-stack.json
aven templates publish my-stack.json
```

Values that look like secrets are replaced with ones generated at deploy time. Open the file before publishing and ==make sure no secret is left in it==.
