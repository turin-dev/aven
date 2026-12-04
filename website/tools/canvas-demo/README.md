# Live dashboard demo

The hero of the website embeds `public/demo/app/`: a static build of the real dashboard in `web/`, served under `/demo/app/`. It has no server behind it. Two scripts load first on every page of that build:

- `mock.cjs` (as `_mock.js`): an example Aven server kept in memory. It answers the dashboard's `/api` requests for one project (`acme-shop`, environment `production`, five services on three nodes) and keeps the changes the dashboard makes: deploys move through their stages on a clock, new services and databases appear on the canvas, cards keep their positions, variables are staged until the next deploy, SQL queries return rows, logs stream, and the agent answers from the current state.
- `shim.js` (as `_shim.js`): routes `fetch` and `EventSource` for `/api` to that server and gives the service shell a small pretend terminal. It also sets the dashboard's language from `?lang=` and its theme to dark.

Everything resets when the page reloads. The pages carry `noindex`, and `robots.txt` disallows `/demo/`.

## Rebuild

After changing the dashboard, `mock.cjs` or `shim.js`:

```sh
website/tools/canvas-demo/build-app.sh
```

It runs `next build` in `web/` with `AVEN_WEB_BASE_PATH=/demo/app` (the only use of that setting), copies the export to `public/demo/app/`, adds the two scripts to every page and removes `web/out` so a later `make web` does not pick up the sub-path build. Commit `public/demo/app/`.

When the dashboard calls an endpoint `mock.cjs` does not know, it gets an empty answer (`[]` or `null` for reads, the request body for writes). Add a route to `mock.cjs` when a screen needs real data.

## Feature screenshots

The screens next to each feature (`public/img/features/`) come from the same example server over HTTP. From the repository root, install the locked tooling dependency and the dashboard dependencies first. Use Node.js 24 and set `CHROME` to a compatible installed Chromium or Chrome executable:

```sh
npm ci --prefix website/tools/canvas-demo
npm ci --prefix web
node website/tools/canvas-demo/mock-api.mjs &
(cd web && AVEN_DEV_API_URL=http://127.0.0.1:7171 npx next dev -p 3990 -H 127.0.0.1) &
CHROME=/path/to/chrome node website/tools/canvas-demo/features.mjs
# PNG at 2x → WebP, the format the page loads
python3 -c "import os,PIL.Image as I;d='website/public/img/features';[(I.open(f'{d}/{f}').save(f'{d}/{f[:-4]}.webp','WEBP',quality=88,method=6),os.remove(f'{d}/{f}')) for f in os.listdir(d) if f.endswith('.png')]"
```

If a crop changes size, update the width and height map in `resources/views/home.blade.php`.
