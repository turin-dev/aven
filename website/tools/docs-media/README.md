# Docs videos and exercise check

Tools for the videos and exercises in [`docs/`](../../docs/README.md). They need Node.js 24, Python 3 with `pexpect`, `ffmpeg` and a Chromium or Chrome executable in `CHROME`.

```sh
npm ci --prefix website/tools/docs-media
```

## Record a terminal video

`record.py` types a scenario into a real shell and saves what the terminal printed. `render.mjs` turns that into a video and a poster, shortens long waits and prints the chapter times for the page.

```sh
cd website/tools/docs-media
python3 record.py scenarios/install-en.json /tmp/install-en.json -- ssh -tt you@my-server
CHROME=/path/to/chrome node render.mjs /tmp/install-en.json install-en
```

Record on a throwaway virtual machine, because the scenarios install Docker and Aven and show a generated password. The scenarios expect this state.

| Scenario | The machine before recording |
| --- | --- |
| `install-*` | A new Ubuntu 24.04 named `my-server`, a user with passwordless `sudo`, no Docker |
| `upgrade-*` | The previous Aven release with one running service |
| `cli` | Aven with a project `hello` and an empty service `web`, a small Node.js app in `~/hello` that prints `Hello from $GREETING`, and `AVEN_PASSWORD` set in the shell |

## Pictures on the docs home page

`start-images.mjs` takes them from the example dashboard and the installer recording. Run it with the same variables as the check below after either one changes.

## Check the exercises

`check-try.mjs` does every exercise in both languages the way a reader would, and fails unless each step ticks itself off. Start the website from its Docker image first (see the [website README](../../README.md)), since `php artisan serve` does not serve the example dashboard's directories.

```sh
CHROME=/path/to/chrome SITE=http://127.0.0.1:8080 node check-try.mjs
```
