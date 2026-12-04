#!/usr/bin/env bash
# Builds the live demo: the dashboard in web/ as a static export under /demo/app, with the in-browser example server
# (mock.cjs + shim.js) loaded first on every page. Output: website/public/demo/app/. See README.md.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
web="$here/../../../web"
out="$here/../../public/demo/app"

(cd "$web" && AVEN_WEB_BASE_PATH=/demo/app npx next build)
rm -rf "$out"
cp -r "$web/out" "$out"
# web/out now holds a build for the sub-path; `make web` rebuilds it for the server, so don't leave this one around.
rm -rf "$web/out"

cp "$here/mock.cjs" "$out/_mock.js"
cp "$here/shim.js" "$out/_shim.js"
v="$(cat "$out/_mock.js" "$out/_shim.js" | sha256sum | cut -c1-10)"
tags="<meta name=\"robots\" content=\"noindex\"><script src=\"/demo/app/_mock.js?v=$v\"></script><script src=\"/demo/app/_shim.js?v=$v\"></script>"
find "$out" -name '*.html' -print0 | xargs -0 sed -i "s#<head>#<head>$tags#"
echo "demo app: $(du -sh "$out" | cut -f1), $(find "$out" -name '*.html' | wc -l) pages"
