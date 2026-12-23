# Writing docs pages

Each file in `en/` and `ko/` is a page on [aven.turin.my/docs](https://aven.turin.my/docs). Reference material for operators and API users stays in the repository's [`docs/`](../../docs/overview.md), and pages here link to it.

## Add a page

1. Write `en/<slug>.md` and `ko/<slug>.md`.
2. Add the slug to a group in `config/docs.php`. The order there is the order in the sidebar.
3. Run `php artisan test --filter DocsTest`.

A file starts with a title and a description.

```markdown
---
title: Variables and secrets
description: Add environment variables and refer to values from other services.
---
```

Link to other pages by file name, as in `[Variables](variables.md)`.

**Every page needs an exercise or a video.** The tests fail for a page that has neither. They also check that both languages exist, that the exercise steps match and that links work.

Mark the one or two sentences a reader must not miss with `==two equals signs==`, which draws a highlighter behind them. With more than that, nothing stands out.

## Exercises

A `try` block shows steps next to the example dashboard from [`tools/canvas-demo`](../tools/canvas-demo/README.md). The page shows its first exercise or video full width below the title, and the text before it as the introduction, so keep that to a few sentences. The first line gives the dashboard page to open.

````markdown
```try /?project=prj_demo&env=env_prod&svc=svc_api
# Add a variable and deploy it
- Open the **Variables** tab. => open tab=variables
- Select **New variable** and fill in the form.
- Select **Deploy** in the bar that shows your change. => call PATCH /instances/*?deploy=1
- Wait for the deployment to finish. => live
```
````

The part after `=>` says when the step is done.

| Rule | The step is done when |
| --- | --- |
| `open tab=variables` or `open /nodes/` | The dashboard's address has these parameters or this path |
| `call POST /domains` | The dashboard sent a request whose path ends like this. `*` stands for one path segment. Add `?…` to compare the query too |
| `live` | A deployment started in the exercise is live |
| none | A later `call` step is done, or the reader selects its number |

If the dashboard shows an empty answer, add a route to `tools/canvas-demo/mock.cjs`. After changing the dashboard, the example server or an exercise, do every exercise in a browser with the check described in [`tools/docs-media`](../tools/docs-media/README.md).

## Videos

A `video` block plays `public/media/docs/<name>-<locale>.mp4`, or `<name>.mp4` when one recording serves both languages. A `.jpg` poster with the same name is required. Chapters are optional and jump to their time.

````markdown
```video install
# From an empty server to a dashboard address
0:01 Open a root shell
0:17 Review the checks and the summary
```
````
