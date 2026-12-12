// Runs before the dashboard in the website's live demo (public/demo/app/, added to every page by build-app.sh).
// It points the dashboard's API traffic at the in-browser example server (mock.cjs, loaded just before this file):
// fetch and EventSource for /api, and the service shell's WebSocket, which gets a small pretend terminal.
/* eslint-disable */
(() => {
    'use strict';
    const params = new URLSearchParams(location.search);
    // The website passes ?lang=; the dashboard reads its language and theme from localStorage at startup.
    const lang = params.get('lang') || localStorage.getItem('aven.demo.lang') || ((navigator.language || '').startsWith('ko') ? 'ko' : 'en');
    try {
        localStorage.setItem('aven.demo.lang', lang);
        localStorage.setItem('aven.locale', lang);
        if (!localStorage.getItem('theme')) localStorage.setItem('theme', 'dark');
    } catch (e) { /* storage blocked: the dashboard falls back to its defaults */ }

    const mock = self.createAvenMock({ lang });
    self.__avenDemo = mock;
    const isApi = (u) => {
        try { return new URL(u, location.href).pathname.startsWith('/api/'); } catch (e) { return false; }
    };
    const pathOf = (u) => { const x = new URL(u, location.href); return x.pathname + x.search; };

    /* fetch */
    const realFetch = self.fetch.bind(self);
    self.fetch = async (input, init) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
        if (!isApi(url)) return realFetch(input, init);
        const method = ((init && init.method) || (input && input.method) || 'GET').toUpperCase();
        let body = init?.body;
        if (body == null && input?.body) body = await input.text();
        if (typeof body === 'string') { try { body = JSON.parse(body); } catch (e) { /* not JSON */ } }
        const res = await mock.handle(method, pathOf(url), body, init?.headers ?? input?.headers);
        if (res.stream) {
            const ctl = new AbortController();
            const signal = init?.signal ?? input?.signal;
            const it = res.stream(ctl.signal);
            const enc = new TextEncoder();
            const stream = new ReadableStream({
                start(c) {
                    const disconnect = () => {
                        c.close();
                        ctl.abort();
                        void it.return();
                    };
                    if (signal?.aborted) disconnect();
                    else signal?.addEventListener('abort', disconnect, { once: true, signal: ctl.signal });
                },
                async pull(c) {
                    const { value, done } = await it.next();
                    if (ctl.signal.aborted) return;
                    if (done) { c.close(); ctl.abort(); }
                    else c.enqueue(enc.encode(mock.sseText(value)));
                },
                cancel() { ctl.abort(); return it.return(); },
            });
            return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
        }
        if (res.status === 204 || res.json === undefined) return new Response(null, { status: res.status === 200 ? 204 : res.status });
        return new Response(JSON.stringify(res.json), { status: res.status, headers: { 'Content-Type': 'application/json' } });
    };

    /* EventSource */
    const RealES = self.EventSource;
    class DemoEventSource extends EventTarget {
        constructor(url, opts) {
            super();
            if (!isApi(url)) return new RealES(url, opts);
            this.url = new URL(url, location.href).href;
            this.withCredentials = !!(opts && opts.withCredentials);
            this.readyState = 0;
            this.onopen = this.onmessage = this.onerror = null;
            this._ctl = new AbortController();
            this._run(pathOf(url));
        }
        async _run(path) {
            const res = await mock.handle('GET', path);
            if (this.readyState === 2) return;
            this.readyState = 1;
            const open = new Event('open');
            this.dispatchEvent(open);
            if (this.onopen) this.onopen(open);
            if (!res.stream) return;
            let lastEventId = '';
            for await (const ev of res.stream(this._ctl.signal)) {
                if (this.readyState === 2) return;
                if (ev.id != null) lastEventId = String(ev.id);
                const m = new MessageEvent(ev.event, { data: String(ev.data), lastEventId });
                this.dispatchEvent(m);
                if (ev.event === 'message' && this.onmessage) this.onmessage(m);
            }
        }
        close() { this.readyState = 2; this._ctl.abort(); }
    }
    DemoEventSource.CONNECTING = 0; DemoEventSource.OPEN = 1; DemoEventSource.CLOSED = 2;
    self.EventSource = DemoEventSource;

    /* WebSocket: the service shell */
    const RealWS = self.WebSocket;
    const FILES = {
        api: ['Dockerfile', 'package.json', 'package-lock.json', 'dist', 'node_modules', 'src'],
        storefront: ['Dockerfile', 'next.config.js', 'package.json', '.next', 'node_modules', 'public', 'src'],
        worker: ['worker', 'config.yaml'],
        postgres: ['bin', 'data', 'etc', 'usr', 'var'],
        redis: ['bin', 'data', 'etc', 'usr'],
    };
    class DemoShell extends EventTarget {
        constructor(url) {
            super();
            const u = new URL(url, location.href);
            const m = /\/services\/([^/]+)\/instances\//.exec(u.pathname);
            const sv = m && mock.state.services.find((s) => s.id === m[1]);
            this.url = u.href;
            this.readyState = 0;
            this.binaryType = 'blob';
            this.protocol = '';
            this.onopen = this.onmessage = this.onclose = this.onerror = null;
            this._name = sv ? sv.name : 'app';
            this._sv = sv;
            this._line = '';
            this._enc = new TextEncoder();
            setTimeout(() => {
                this.readyState = 1;
                const e = new Event('open');
                this.dispatchEvent(e);
                if (this.onopen) this.onopen(e);
                this._out(`\x1b[2m${lang === 'ko' ? '예시 셸입니다. ls, env, ps, df -h, uptime, exit를 입력해 보세요.' : 'An example shell. Try ls, env, ps, df -h, uptime or exit.'}\x1b[0m\r\n`);
                this._prompt();
            }, 350);
        }
        _out(s) {
            const data = this._enc.encode(s).buffer;
            const e = new MessageEvent('message', { data });
            this.dispatchEvent(e);
            if (this.onmessage) this.onmessage(e);
        }
        _prompt() { this._out(`\x1b[32mroot@${this._name}-1\x1b[0m:\x1b[34m/app\x1b[0m# `); }
        _run(cmd) {
            const c = cmd.trim();
            const vars = this._sv ? this._sv.instance.variables : {};
            if (!c) return;
            if (c === 'ls' || c === 'ls -la' || c === 'ls -l') this._out((FILES[this._name] || ['data']).join('  ') + '\r\n');
            else if (c === 'pwd') this._out('/app\r\n');
            else if (c === 'whoami') this._out('root\r\n');
            else if (c === 'hostname') this._out(`${this._name}-1\r\n`);
            else if (c === 'uptime') this._out(' 05:12:44 up 41 days,  3:02,  0 users,  load average: 0.21, 0.18, 0.12\r\n');
            else if (c === 'env' || c === 'printenv') {
                const all = { ...vars, PORT: '8080', AVEN_SERVICE_NAME: this._name, AVEN_ENVIRONMENT_NAME: 'production', AVEN_PRIVATE_DOMAIN: `${this._name}.production.aven.internal`, HOSTNAME: `${this._name}-1` };
                this._out(Object.entries(all).map(([k, v]) => `${k}=${/PASSWORD|SECRET/.test(k) ? '********' : v}`).join('\r\n') + '\r\n');
            } else if (c === 'ps' || c === 'ps aux') this._out('PID   USER     TIME  COMMAND\r\n    1 root      2:41 ' + ({ postgres: 'postgres', redis: 'redis-server *:6379', worker: '/app/worker --cron "*/5 * * * *"' }[this._name] || 'node dist/server.js') + '\r\n  214 root      0:00 /bin/sh\r\n  231 root      0:00 ps\r\n');
            else if (c === 'df -h' || c === 'df') this._out('Filesystem      Size  Used Avail Use% Mounted on\r\noverlay         240G   61G  180G  26% /\r\n' + (this._sv && this._sv.volumes.length ? `/dev/sdb1        20G  1.2G   19G   6% /data\r\n` : ''));
            else if (c === 'exit') { this._out('exit\r\n'); this._close(); return 'closed'; }
            else if (c === 'clear') this._out('\x1b[2J\x1b[H');
            else this._out(`sh: ${c.split(/\s+/)[0]}: ${lang === 'ko' ? '예시 셸에는 없는 명령입니다' : 'not available in the example shell'}\r\n`);
        }
        send(data) {
            if (this.readyState !== 1 || typeof data === 'string') return; // resize messages are JSON text
            const s = new TextDecoder().decode(data);
            for (const ch of s) {
                if (ch === '\r') {
                    this._out('\r\n');
                    const r = this._run(this._line);
                    this._line = '';
                    if (r === 'closed') return;
                    this._prompt();
                } else if (ch === '\x7f') {
                    if (this._line) { this._line = this._line.slice(0, -1); this._out('\b \b'); }
                } else if (ch === '\x03') { this._out('^C\r\n'); this._line = ''; this._prompt(); }
                else if (ch >= ' ') { this._line += ch; this._out(ch); }
            }
        }
        _close() {
            const ctl = new MessageEvent('message', { data: JSON.stringify({ type: 'exit', code: 0 }) });
            this.dispatchEvent(ctl);
            if (this.onmessage) this.onmessage(ctl);
            this.readyState = 3;
            const e = new CloseEvent('close', { code: 1000 });
            this.dispatchEvent(e);
            if (this.onclose) this.onclose(e);
        }
        close() { if (this.readyState < 2) this._close(); }
    }
    DemoShell.CONNECTING = 0; DemoShell.OPEN = 1; DemoShell.CLOSING = 2; DemoShell.CLOSED = 3;
    self.WebSocket = function (url, protocols) {
        return isApi(String(url).replace(/^ws/, 'http')) ? new DemoShell(String(url).replace(/^ws/, 'http')) : new RealWS(url, protocols);
    };
    Object.assign(self.WebSocket, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3, prototype: RealWS.prototype });
})();
