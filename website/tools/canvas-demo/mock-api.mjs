// The example server (mock.cjs) over HTTP on 127.0.0.1:7171, for `next dev` in web/:
//   node website/tools/canvas-demo/mock-api.mjs &
//   (cd web && AVEN_DEV_API_URL=http://127.0.0.1:7171 npx next dev -p 3990 -H 127.0.0.1)
// features.mjs uses this to capture the feature screenshots. The live demo runs mock.cjs in the browser instead.
import http from 'node:http';
import { createRequire } from 'node:module';

const createAvenMock = createRequire(import.meta.url)('./mock.cjs');
const PORT = Number(process.env.PORT ?? 7171);
let mock = createAvenMock({ lang: 'en' });

http.createServer(async (req, res) => {
    // POST /__reset?lang=ko starts over with a fresh example project.
    if (req.url.startsWith('/__reset')) {
        mock = createAvenMock({ lang: new URL(req.url, 'http://x').searchParams.get('lang') ?? 'en' });
        res.end('ok');
        return;
    }
    let raw = '';
    for await (const chunk of req) raw += chunk;
    let body;
    try { body = raw ? JSON.parse(raw) : undefined; } catch { body = undefined; }
    const out = await mock.handle(req.method, req.url, body);
    if (out.stream) {
        if (res.destroyed) return;
        const ctl = new AbortController();
        const onClose = () => ctl.abort();
        res.once('close', onClose);
        try {
            res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
            res.flushHeaders();
            for await (const ev of out.stream(ctl.signal)) {
                if (ctl.signal.aborted) break;
                res.write(`event: ${ev.event}\ndata: ${ev.data}\n\n`);
            }
        } finally {
            res.removeListener('close', onClose);
            if (!res.destroyed) res.end();
        }
        return;
    }
    if (out.json === undefined) { res.writeHead(out.status === 200 ? 204 : out.status).end(); return; }
    res.writeHead(out.status, { 'content-type': 'application/json' }).end(JSON.stringify(out.json));
}).listen(PORT, '127.0.0.1', () => console.log(`example Aven API on http://127.0.0.1:${PORT}`));
