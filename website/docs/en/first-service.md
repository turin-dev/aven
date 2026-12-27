---
title: Deploy your first service
description: Deploy a Docker image and give it an address.
---

Aven ==starts the first deployment as soon as you create a service==. Try the whole process with the nginx image.

```try /?project=prj_demo&env=env_prod
# Deploy nginx and give it an address
- Select **Add** at the top right of the canvas. => open new=1
- Choose **Docker image**. => open new=image
- Choose **nginx:alpine** from the list. => call POST /projects/*/services
- Wait a few seconds until the deployment is **Active**. => live
- Go to the **Settings** tab. => open tab=settings
- Under Public networking, select **Generate domain**, then select it again in the form that opens. => call POST /domains
```

## Deploy your own code

Pick a source in the **Add** menu.

| Source | Choose it when |
| --- | --- |
| GitHub repository | You want every push to deploy |
| Docker image | You already have an image |
| Docker Compose | You want to import the services of a compose file |
| Template | You want a popular app running quickly. See [Templates](templates.md). |
| Empty service | You want to upload a folder from your computer. See [CLI](cli.md). |

For a GitHub repository, Aven builds with your Dockerfile if there is one. Otherwise Railpack detects the language and builds the app.

## What your app has to do

==The app must accept requests on the port== in the `PORT` environment variable, which is 8080 by default. If it uses another port, enter it in **Settings → Networking → Port**.

```js
http.createServer(handler).listen(process.env.PORT)
```
