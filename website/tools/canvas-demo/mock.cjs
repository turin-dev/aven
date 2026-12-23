// Example Aven server for the website demo: answers the dashboard's /api requests from memory.
//
// One file, two users: mock-api.mjs serves it over HTTP to `next dev` (captures for the feature images), and the
// live demo loads it in the browser as public/demo/app/_mock.js, where shim.js routes fetch and EventSource to it.
// State changes the dashboard makes (deploys, new services, moved cards, variables, ...) stay until the page reloads.
//
// createAvenMock({ lang }).handle(method, url, body?, headers?) resolves to
//   { status, json }                          a JSON (or empty) response
//   { status, stream: (signal) => AsyncIterator<{ id?, event, data }> }   a server-sent event stream
/* eslint-disable */
'use strict';

function createAvenMock(opts) {
    const lang = (opts && opts.lang) === 'ko' ? 'ko' : 'en';
    const ko = lang === 'ko';
    const P = 'prj_demo', E = 'env_prod', N = 'node_local';
    const T0 = Date.now();
    const ago = (ms) => new Date(Date.now() - ms).toISOString();
    const iso = (ms) => new Date(ms).toISOString();
    const series = (n, f) => Array.from({ length: n }, (_, i) => f(i));
    const sleep = (ms, signal, onWait) => new Promise((resolve) => {
        if (signal?.aborted) { resolve(); return; }
        const finish = () => {
            clearTimeout(timer);
            signal?.removeEventListener('abort', finish);
            resolve();
        };
        const timer = setTimeout(finish, ms);
        signal?.addEventListener('abort', finish, { once: true });
        onWait?.(finish);
    });
    const hhmmss = (ms) => new Date(ms).toISOString().slice(11, 19);
    let seq = 1000;
    const id = (prefix) => `${prefix}_${(seq++).toString(36)}${Math.random().toString(36).slice(2, 6)}`;
    const sha = () => Math.random().toString(16).slice(2, 10) + Math.random().toString(16).slice(2, 10);

    /* ── state ─────────────────────────────────────────────────────────── */

    const created = ago(40 * 86400e3);
    const project = {
        id: P, name: 'acme-shop', description: '', created_at: created, workspace_id: 'ws_default', github_user_id: null,
        default_environment_id: E, notify_webhook_url: null, notify_events: [],
    };
    const env = { id: E, project_id: P, name: 'production', created_at: created, kind: 'standard' };
    const nodes = [
        ['node_local', 'eu1', true, '2001:db8:1943::1', '100.80.1.3', 8, 64],
        ['node_kr1', 'kr1', false, '2001:db8:4a7::2', '100.80.1.7', 4, 16],
        ['node_us1', 'us1', false, '2001:db8:9c::3', '100.80.1.9', 4, 8],
    ].map(([nid, name, local, v6, priv, cpu, gb]) => ({
        id: nid, name, is_local: local, status: 'online', schedulable: true, address: { ipv4: null, ipv6: v6, private: priv },
        version: 'v0.4.0', docker_version: '27.3.1', cpu_cores: cpu, memory_bytes: gb * 1073741824, disk_free_bytes: 180e9, labels: {},
        ingress_mode: 'direct', public_rank: 0, last_seen_at: iso(Date.now()), created_at: created,
        mesh: { enabled: true, listen: `${priv}:7443`, peers: [] },
    }));
    const me = {
        user: 'admin', id: 'usr_admin', email: 'admin@local', name: 'Admin', role: 'owner', totp_enabled: true, mfa_enabled: true,
        builtin: false, auth: 'session', token: null, instance_admin: true, instance_role: 'owner', workspace_admin: true,
        can_create_projects: true,
        workspaces: [{ id: 'ws_default', name: 'Team', personal: false, owner_id: null, created_at: created, default: true, role: 'admin' }],
        projects: { [P]: 'admin' }, instance_owner: true, admin_caps: [], github_app_configured: true, github_connected: true,
    };

    const IMAGES = { postgres: 'postgres:17', mysql: 'mysql:8.4', redis: 'redis:7', mongo: 'mongo:8' };
    const DB_VARS = {
        postgres: (h) => ({ POSTGRES_USER: 'postgres', POSTGRES_DB: 'app', POSTGRES_PASSWORD: 'demo-password', DATABASE_URL: `postgresql://postgres:demo-password@${h}:5432/app` }),
        mysql: (h) => ({ MYSQL_DATABASE: 'app', MYSQL_ROOT_PASSWORD: 'demo-password', DATABASE_URL: `mysql://root:demo-password@${h}:3306/app` }),
        redis: (h) => ({ REDIS_URL: `redis://${h}:6379` }),
        mongo: (h) => ({ MONGO_INITDB_ROOT_USERNAME: 'mongo', MONGO_INITDB_ROOT_PASSWORD: 'demo-password', MONGO_URL: `mongodb://mongo:demo-password@${h}:27017` }),
    };

    const services = [];
    const deployments = new Map(); // service id → Deployment[] (newest first)
    const events = [];
    const listeners = new Set(); // project event stream subscribers

    const instanceOf = (sv) => sv.instance;
    const newService = ({ sid, name, x, y, source, db, image, domain, vol, cron, icon, vars, repo }) => {
        const iid = `si_${sid}`;
        const host = `${name}.production.aven.internal`;
        const sv = {
            id: sid, project_id: P, name, icon: icon ?? null, source_type: source, database_kind: db ?? null, template: null, created_at: created,
            instance: {
                id: iid, service_id: sid, environment_id: E, repo_url: repo ?? null, branch: 'main', root_dir: '', image: image ?? null,
                builder: 'auto', dockerfile_path: 'Dockerfile', watch_paths: [], auto_deploy: true, start_command: null, pre_deploy_command: null,
                port: db ? null : 8080, healthcheck_type: db ? 'tcp' : 'http', healthcheck_path: '/', healthcheck_timeout_s: 60,
                restart_policy: 'on_failure', restart_max_retries: 10, replicas: 1, cron_schedule: cron ?? null, sleep_when_idle: false,
                sleep_after_s: 600, node_id: N,
                domains: domain ? [{ host: domain, kind: 'custom', target_port: null, dns: [], status: 'active' }] : [],
                private_domain: host, tcp_proxy: null, variables: vars ?? (db ? DB_VARS[db](host) : {}),
                status: 'idle', current_deployment_id: null, canvas: { x, y }, pending_changes: [], updated_at: created,
            },
            volumes: vol ? [{ id: `vol_${sid}`, project_id: P, environment_id: E, service_instance_id: iid, name: vol, mount_path: '/data', size_bytes: db === 'postgres' ? 1.2e9 : 2.4e8, size_limit_mb: null, created_at: created }] : [],
        };
        services.push(sv);
        deployments.set(sid, []);
        return sv;
    };
    const findSvc = (sid) => services.find((s) => s.id === sid);
    const byName = (name) => services.find((s) => s.name === name);

    // A deployment's status follows the clock from its start: no timers, read on every request.
    const PLAN_BUILD = [['initializing', 0], ['building', 1200], ['deploying', 7000], ['healthchecking', 8800], ['live', 10400]];
    const PLAN_IMAGE = [['initializing', 0], ['deploying', 1400], ['healthchecking', 3600], ['live', 5200]];
    const COMMITS = [
        ['fix: cache home page queries', 'acme'], ['feat: add order history endpoint', 'acme'], ['chore: bump dependencies', 'renovate'],
        ['feat: new product grid', 'acme'], ['fix: retry payment webhooks', 'acme'],
    ];
    const newDeployment = (sv, { at, trigger, message, live }) => {
        const inst = instanceOf(sv);
        const image = sv.source_type !== 'repo';
        const d = {
            id: id('dep'), service_id: sv.id, environment_id: E, service_instance_id: inst.id, status: live ? 'live' : 'initializing', trigger,
            commit_sha: image ? null : sha(), commit_message: image ? null : message, commit_author: image ? null : 'acme',
            branch: image ? null : 'main', image: image ? inst.image : null, builder_used: image ? 'image' : 'dockerfile',
            replicas: [{ name: `${sv.name}-1`, status: 'running', restarts: 0, node_id: N }], node_id: N, error: null,
            created_at: iso(at), started_at: iso(at), finished_at: live ? iso(at + (image ? 5200 : 10400)) : null,
            _start: at, _plan: image ? PLAN_IMAGE : PLAN_BUILD,
        };
        // A build leaves an image behind, which is what redeploy and rollback start from.
        if (!image) d.image = `aven/${sv.id}:${d.id}`.replaceAll('_', '-');
        deployments.get(sv.id).unshift(d);
        return d;
    };
    const pushEvent = (kind, sv, message, at = Date.now()) => {
        const ev = { id: id('ev'), project_id: P, environment_id: E, service_id: sv ? sv.id : null, kind, message, created_at: iso(at), actor: kind.startsWith('deploy') ? 'admin@local' : null, service_name: sv ? sv.name : null };
        events.unshift(ev);
        for (const fn of listeners) fn(ev);
        return ev;
    };
    // Advance every running deployment to where its clock says it is; make the newest live one current.
    const tick = () => {
        const t = Date.now();
        for (const sv of services) {
            const list = deployments.get(sv.id);
            for (const d of list) {
                if (!d._plan || ['live', 'removed', 'cancelled', 'failed', 'crashed'].includes(d.status)) continue;
                let next = d.status;
                for (const [s, off] of d._plan) if (t - d._start >= off) next = s;
                if (next === d.status) continue;
                d.status = next;
                if (next === 'live') {
                    d.finished_at = iso(t);
                    const inst = instanceOf(sv);
                    for (const o of list) if (o !== d && o.status === 'live') o.status = 'removed';
                    inst.current_deployment_id = d.id;
                    inst.status = 'online';
                    inst.pending_changes = [];
                    pushEvent('deploy.live', sv, `${sv.name} deployed${d.commit_message ? ` (${d.commit_message})` : d.image ? ` (${d.image})` : ''}`);
                }
            }
            const inst = instanceOf(sv);
            if (!inst.current_deployment_id) inst.status = list.some((d) => d.status !== 'removed') ? 'deploying' : 'idle';
        }
    };
    const deploy = (sv, trigger = 'redeploy') => {
        const prev = deployments.get(sv.id).find((d) => d.status === 'live');
        const d = newDeployment(sv, { at: Date.now(), trigger, message: prev ? prev.commit_message : COMMITS[0][0] });
        if (prev) { d.commit_sha = prev.commit_sha; d.commit_author = prev.commit_author; }
        pushEvent('deploy.started', sv, `${sv.name} deployment started`);
        return d;
    };

    // The project as it stands, with a history that reads like a few weeks of use.
    const seed = () => {
        const base = [
            { sid: 'svc_store', name: 'storefront', x: 0, y: 0, source: 'repo', repo: 'https://github.com/acme/storefront', domain: 'storefront.apps.example.com', vars: { API_URL: 'http://${{api.AVEN_PRIVATE_DOMAIN}}:8080', NEXT_PUBLIC_SITE: 'https://storefront.apps.example.com' } },
            { sid: 'svc_api', name: 'api', x: 408, y: 0, source: 'repo', repo: 'https://github.com/acme/api', domain: 'api.apps.example.com', vars: { DATABASE_URL: '${{postgres.DATABASE_URL}}', REDIS_URL: '${{redis.REDIS_URL}}', LOG_LEVEL: 'info', SESSION_SECRET: 'f3a9c1e0b7d24c6e9a1b' } },
            { sid: 'svc_worker', name: 'worker', x: 408, y: 264, source: 'image', image: 'ghcr.io/acme/worker:latest', icon: 'docker', cron: '*/5 * * * *', vars: { REDIS_URL: '${{redis.REDIS_URL}}', DATABASE_URL: '${{postgres.DATABASE_URL}}' } },
            { sid: 'svc_pg', name: 'postgres', x: 816, y: 0, source: 'database', db: 'postgres', image: 'postgres:17', vol: 'postgres-data' },
            { sid: 'svc_redis', name: 'redis', x: 816, y: 264, source: 'database', db: 'redis', image: 'redis:7', vol: 'redis-data' },
        ];
        for (const b of base) {
            const sv = newService(b);
            const n = sv.source_type === 'repo' ? 3 : 2;
            for (let i = n - 1; i >= 0; i--) {
                const at = Date.now() - (i * 2.3 + 0.05) * 86400e3 - (sv.name.length * 977e3);
                const d = newDeployment(sv, { at, trigger: i === 0 ? 'github' : 'github', message: COMMITS[(i + sv.name.length) % COMMITS.length][0], live: true });
                d.status = i === 0 ? 'live' : 'removed';
            }
            const cur = deployments.get(sv.id)[0];
            sv.instance.current_deployment_id = cur.id;
            sv.instance.status = 'online';
        }
        const hist = [
            ['domain.added', 'storefront', 'storefront.apps.example.com added', 27 * 3600e3],
            ['deploy.live', 'redis', 'redis deployed (redis:7)', 3 * 86400e3],
            ['deploy.live', 'worker', 'worker deployed (ghcr.io/acme/worker:latest)', 2 * 86400e3],
            ['deploy.live', 'storefront', 'storefront deployed (feat: new product grid)', 26 * 3600e3],
            ['backup.done', 'postgres', 'postgres backup finished (310 MB)', 7 * 3600e3],
            ['deploy.started', 'api', 'api deployment started', 3641e3],
            ['deploy.live', 'api', 'api deployed (fix: cache home page queries)', 3600e3],
            ['cron.succeeded', 'worker', 'worker cron run succeeded in 4.2s', 30 * 60e3],
        ];
        for (const [kind, name, message, ms] of hist) {
            const sv = byName(name);
            events.unshift({ id: id('ev'), project_id: P, environment_id: E, service_id: sv.id, kind, message, created_at: ago(ms), actor: kind.startsWith('deploy') ? 'admin@local' : null });
        }
    };
    seed();

    /* ── views ─────────────────────────────────────────────────────────── */

    const pub = (d) => { const { _start, _plan, ...rest } = d; return rest; };
    const canvasSvc = (sv) => ({ ...sv, latest_deployment: deployments.get(sv.id)[0] ? pub(deployments.get(sv.id)[0]) : null });
    const plainSvc = (sv) => { const { instance, volumes, ...rest } = sv; return rest; };
    const metrics = (k, n = 60, step = 60e3) => series(n, (i) => ({
        t: ago((n - 1 - i) * step), cpu_percent: Math.max(0.4, 3 + k * 2 + 3 * Math.sin((i + k * 7) / 5) + (i % 11 === 0 ? 4 : 0)),
        memory_bytes: (1.2 + k * 0.6) * 1e8 + 8e6 * Math.sin(i / 9), memory_limit_bytes: 1073741824,
        net_rx_bytes: 2e5 + 1e5 * Math.abs(Math.sin((i + k) / 4)), net_tx_bytes: 3e5 + 1.5e5 * Math.abs(Math.sin((i + k) / 3)), disk_bytes: null,
    }));
    const ROUTES = [['GET /api/products', 'storefront', 42], ['GET /', 'storefront', 18], ['POST /api/orders', 'api', 87], ['GET /api/orders/:id', 'api', 23], ['GET /api/cart', 'api', 31], ['POST /api/checkout', 'api', 312]];
    const traces = () => series(24, (i) => {
        const [root, svc, base] = ROUTES[i % ROUTES.length];
        return {
            trace_id: (0x5f3a91c2 + i * 7919).toString(16).padStart(8, '0') + 'b4e1d07a9c33f2e8a1b6c4d2', started_at: ago(i * 47e3 + 9e3),
            duration_ms: Math.round(base * (0.7 + ((i * 37) % 10) / 10)), root_name: root, service_id: byName(svc).id, service_name: svc,
            span_count: 4 + (i % 5), error_count: i === 5 || i === 17 ? 1 : 0,
        };
    });
    const spans = (tid) => {
        const tr = traces().find((x) => x.trace_id === tid) ?? traces()[2];
        const t0 = Date.parse(tr.started_at), d = tr.duration_ms;
        const span = (sid, parent, name, svc, comp, kind, off, dur, attrs, status = 'ok') => ({
            trace_id: tr.trace_id, span_id: sid, parent_span_id: parent, project_id: P, environment_id: E,
            service_id: svc ? byName(svc)?.id : undefined, service_name: svc ?? undefined, component: comp, name, kind, status,
            start_time: iso(t0 + off), end_time: iso(t0 + off + dur), duration_ms: dur, attributes: attrs,
            resource_attributes: { 'service.name': svc ?? 'aven-proxy' }, events: [], links: [],
        });
        const err = tr.error_count > 0;
        return [
            span('s1', undefined, tr.root_name, null, 'edge', 'server', 0, d, { 'http.method': tr.root_name.split(' ')[0], 'http.status_code': err ? 502 : 200, 'http.host': `${tr.service_name}.apps.example.com`, 'client.address': '2001:db8:77::4' }, err ? 'error' : 'ok'),
            span('s2', 's1', tr.root_name, tr.service_name, 'service', 'server', 2, d - 4, { 'http.route': tr.root_name.split(' ')[1] }, err ? 'error' : 'ok'),
            span('s3', 's2', 'SELECT orders', 'api', 'service', 'client', 6, Math.round(d * 0.35), { 'db.system': 'postgresql', 'db.statement': 'SELECT * FROM orders WHERE customer_id = $1 ORDER BY created_at DESC LIMIT 20' }),
            span('s4', 's2', 'GET cart:session', 'api', 'service', 'client', 8 + Math.round(d * 0.4), Math.max(1, Math.round(d * 0.08)), { 'db.system': 'redis', 'db.operation': 'GET' }),
        ];
    };
    const usage = (forProject) => {
        const rows = services.map((sv, k) => ({ key: sv.id, name: sv.name, cpu_core_hours: [42, 96, 18, 64, 12][k] ?? 4, memory_gb_hours: [88, 210, 40, 310, 55][k] ?? 6, net_egress_gb: [14.2, 9.8, 0.4, 0.2, 0.1][k] ?? 0.1, disk_gb_hours: [0, 0, 0, 3600, 720][k] ?? 0 }));
        const sum = (f) => rows.reduce((a, r) => a + r[f], 0);
        const totals = { cpu_core_hours: sum('cpu_core_hours'), memory_gb_hours: sum('memory_gb_hours'), net_egress_gb: sum('net_egress_gb'), disk_gb_hours: sum('disk_gb_hours') };
        const day = new Date(); day.setUTCHours(0, 0, 0, 0);
        const days = day.getUTCDate();
        const pts = series(days, (i) => ({ t: iso(day.getTime() - (days - 1 - i) * 86400e3), cpu_core_hours: totals.cpu_core_hours / days * (0.8 + 0.4 * Math.abs(Math.sin(i))), memory_gb_hours: totals.memory_gb_hours / days, net_egress_gb: totals.net_egress_gb / days * (0.6 + Math.abs(Math.sin(i / 2))), disk_gb_hours: totals.disk_gb_hours / days }));
        const from = iso(Date.UTC(day.getUTCFullYear(), day.getUTCMonth(), 1)), to = iso(Date.now());
        return forProject
            ? { project_id: P, from, to, group: 'service', totals, groups: rows, series: pts, pricing: null, usage_alert: null, usage_limit: null }
            : { from, to, group: 'project', totals, projects: [{ key: P, name: 'acme-shop', ...totals }], series: pts, pricing: null };
    };
    const LOGS = [
        ['storefront', 'GET /api/products 200 18ms'], ['api', 'GET /api/orders/18342 200 23ms'], ['api', 'cache hit home:products (ttl 59s)'],
        ['worker', 'cron */5: syncing 12 pending orders'], ['api', 'POST /api/orders 201 87ms'], ['worker', 'cron */5: done in 4.2s'],
        ['storefront', 'GET / 200 12ms'], ['api', 'POST /api/checkout 200 312ms'], ['postgres', 'checkpoint complete: wrote 412 buffers (2.5%)'],
        ['redis', 'DB saved on disk'], ['api', 'GET /api/cart 200 31ms'], ['storefront', 'GET /api/products?page=2 200 21ms'],
    ];
    const ERRORS = [
        ['api', 'ERROR POST /api/checkout 502: payment provider timed out after 10s', 3 * 3600e3],
        ['storefront', 'ERROR GET /api/products?page=9 500: upstream api returned 502', 3 * 3600e3 - 40e3],
        ['worker', 'ERROR cron */5: order 18211 sync failed, will retry (deadlock detected)', 9 * 3600e3],
    ];
    const TABLES = [['orders', 18342], ['order_items', 51207], ['customers', 4120], ['products', 386], ['sessions', 912], ['schema_migrations', 42]];
    const ROWS = {
        orders: [['id', 'customer_id', 'status', 'total', 'created_at'], ['bigint', 'bigint', 'text', 'numeric', 'timestamptz'], (i) => [18342 - i, 4100 - i * 37, ['paid', 'shipped', 'paid', 'refunded', 'paid'][i % 5], (19.9 + i * 7.35).toFixed(2), ago(i * 2.7e6)]],
        order_items: [['id', 'order_id', 'product_id', 'qty', 'price'], ['bigint', 'bigint', 'bigint', 'int', 'numeric'], (i) => [51207 - i, 18342 - Math.floor(i / 3), 100 + (i * 13) % 286, 1 + (i % 3), (9.9 + (i % 7) * 4).toFixed(2)]],
        customers: [['id', 'email', 'name', 'created_at'], ['bigint', 'text', 'text', 'timestamptz'], (i) => [4120 - i, `customer${4120 - i}@example.com`, ['Mina Kim', 'Jonas Weber', 'Ava Brown', 'Leo Rossi', 'Sora Park'][i % 5], ago(i * 8.6e7)]],
        products: [['id', 'sku', 'name', 'price', 'stock'], ['bigint', 'text', 'text', 'numeric', 'int'], (i) => [386 - i, `SKU-${(10386 - i)}`, ['Linen shirt', 'Canvas tote', 'Wool beanie', 'Leather wallet', 'Ceramic mug'][i % 5], (12 + i * 3.5).toFixed(2), 40 - (i * 7) % 40]],
        sessions: [['id', 'customer_id', 'expires_at'], ['text', 'bigint', 'timestamptz'], (i) => [`sess_${(98123 + i * 7).toString(36)}`, 4100 - i, ago(-(i + 1) * 3.6e6)]],
        schema_migrations: [['version', 'applied_at'], ['bigint', 'timestamptz'], (i) => [20261120 - i * 3, ago((i + 1) * 86400e3 * 3)]],
    };

    /* ── routing ───────────────────────────────────────────────────────── */

    const ok = (json) => ({ status: 200, json });
    const none = () => ({ status: 204, json: undefined });
    const missing = () => ({ status: 404, json: { error: 'not found' } });
    const bad = (error) => ({ status: 400, json: { error } });
    const conflict = (error) => ({ status: 409, json: { error } });
    const sse = (gen) => ({ status: 200, stream: gen });
    const inst = /^\/api\/services\/([^/]+)\/instances\/[^/]+/;
    const routes = [];
    const on = (method, re, fn) => routes.push([method, re, fn]);

    const appearanceKey = 'aven.demo.appearance.' + me.id;
    const validAppearance = (value) => value && ['classic', 'railway'].includes(value.theme) && ['system', 'light', 'dark'].includes(value.mode);
    function demoAppearance() {
        try {
            if (typeof window !== 'undefined') {
                const saved = JSON.parse(window.localStorage.getItem(appearanceKey));
                if (validAppearance(saved)) return saved;
            }
        } catch { /* Storage is optional in an embedded demo. */ }
        return me.appearance;
    }
    on('GET', /^\/api\/(auth\/)?me$/, () => ok({ ...me, appearance: demoAppearance() }));
    on('PUT', /^\/api\/auth\/me\/appearance$/, (_, { theme, mode, only_if_unset }) => {
        if (!validAppearance({ theme, mode })) return { status: 400, json: { error: 'Invalid appearance' } };
        const current = demoAppearance();
        if (only_if_unset && current) return ok(current);
        me.appearance = { theme, mode };
        try { if (typeof window !== 'undefined') window.localStorage.setItem(appearanceKey, JSON.stringify(me.appearance)); } catch { /* Use the in-memory demo account. */ }
        return ok(me.appearance);
    });
    on('GET', /^\/api\/workspaces$/, () => ok(me.workspaces));
    on('GET', /^\/api\/projects$/, () => ok([{ ...project, environments: [env], services: services.length }]));
    on('GET', /^\/api\/projects\/[^/]+$/, () => ok({ ...project, environments: [env], services: services.map(plainSvc) }));
    on('PATCH', /^\/api\/projects\/[^/]+$/, (m, b) => { Object.assign(project, b || {}); return ok({ ...project, environments: [env] }); });
    on('GET', /^\/api\/projects\/[^/]+\/environments$/, () => ok([env]));
    on('GET', /^\/api\/environments\/[^/]+$/, () => ok(env));
    on('GET', /^\/api\/environments\/[^/]+\/canvas$/, () => ok({ environment: env, project, services: services.map(canvasSvc), stacks: [], groups: [] }));
    on('GET', /^\/api\/nodes$/, () => ok(nodes.map((n) => ({ ...n, last_seen_at: iso(Date.now()) }))));
    on('GET', /^\/api\/nodes\/([^/]+)\/metrics$/, (m) => {
        const mem = { node_local: 64, node_kr1: 16, node_us1: 8 }[m[1]] ?? 8;
        return ok({ points: series(60, (i) => ({ t: ago((59 - i) * 60e3), cpu_percent: 18 + 10 * Math.sin((i + m[1].length) / 6) + (i % 7), memory_bytes: mem * 1073741824 * (0.38 + 0.04 * Math.sin(i / 9)), disk_free_bytes: 180e9 })) });
    });

    on('POST', /^\/api\/nodes\/join-tokens$/, () => ok({
        token: 'example-join-token', expires_at: ago(-3600e3), server_url: 'https://aven.example.com',
        command: 'curl -fsSL https://aven.example.com/install-agent.sh | sudo sh -s -- --server https://aven.example.com --token example-join-token',
    }));

    // Services
    on('POST', /^\/api\/projects\/[^/]+\/services$/, (m, b) => {
        const kind = b.database_kind;
        let name = b.name || kind || (b.image ? b.image.split('/').pop().split(':')[0] : b.repo_url ? b.repo_url.split('/').pop() : 'service');
        for (let i = 2; byName(name); i++) name = `${b.name || kind || 'service'}-${i}`;
        const taken = services.map((s) => s.instance.canvas);
        let spot = { x: 0, y: 264 };
        search: for (let row = 0; row < 30; row++) for (let col = 0; col < 3; col++) {
            const c = { x: col * 408, y: row * 264 };
            if (!taken.some((t) => Math.abs(t.x - c.x) < 300 && Math.abs(t.y - c.y) < 230)) { spot = c; break search; }
        }
        const sv = newService({
            sid: id('svc'), name, x: spot.x, y: spot.y, source: b.source_type, db: kind, image: kind ? IMAGES[kind] : b.image,
            repo: b.repo_url, vol: kind ? `${name}-data` : null, icon: b.source_type === 'image' ? 'docker' : null,
        });
        pushEvent('service.created', sv, `${sv.name} created`);
        if (b.source_type !== 'empty') deploy(sv, 'manual');
        return ok(plainSvc(sv));
    });
    on('DELETE', /^\/api\/services\/([^/]+)$/, (m) => {
        const sv = findSvc(m[1]);
        if (!sv) return missing();
        services.splice(services.indexOf(sv), 1);
        pushEvent('service.deleted', sv, `${sv.name} deleted`);
        return none();
    });
    on('PUT', /^\/api\/services\/([^/]+)\/instances\/[^/]+\/canvas$/, (m, b) => { const sv = findSvc(m[1]); if (sv) sv.instance.canvas = { x: b.x, y: b.y }; return none(); });
    on('PATCH', /^\/api\/services\/([^/]+)$/, (m, b) => { const sv = findSvc(m[1]); if (!sv) return missing(); if (b && b.name) sv.name = b.name; pushEvent('service.updated', sv, `${sv.name} renamed`); return ok(plainSvc(sv)); });
    // Settings and variables are staged until the next deploy, like the real server.
    // ?deploy=1 also deploys, which is what the dashboard's change bar sends.
    on('PATCH', new RegExp(inst.source + '$'), (m, b, url) => {
        const sv = findSvc(m[1]);
        if (!sv) return missing();
        const i = sv.instance;
        const changed = [];
        for (const [k, v] of Object.entries(b || {})) {
            if (k === 'variables' || k === 'variables_patch') {
                const next = { ...i.variables };
                for (const [vk, vv] of Object.entries(v || {})) {
                    if (vv === null) delete next[vk]; else next[vk] = vv;
                    changed.push(`variables.${vk}`);
                }
                i.variables = next;
            } else { i[k] = v; changed.push(k); }
        }
        i.pending_changes = [...new Set([...i.pending_changes, ...changed])];
        i.updated_at = iso(Date.now());
        pushEvent('service.updated', sv, `${sv.name} settings changed`);
        if (url.searchParams.get('deploy') === '1') deploy(sv, 'manual');
        return ok(i);
    });
    on('PUT', new RegExp(inst.source + '/variables/raw$'), (m, b) => {
        const sv = findSvc(m[1]);
        const vars = {};
        for (const line of String(b.content || '').split('\n')) {
            const mm = /^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/.exec(line);
            if (mm) vars[mm[1]] = mm[2].replace(/^"(.*)"$/, '$1');
        }
        sv.instance.variables = vars;
        sv.instance.pending_changes = [...new Set([...sv.instance.pending_changes, 'variables'])];
        return ok(sv.instance);
    });
    on('GET', new RegExp(inst.source + '/variables/resolved$'), (m) => {
        const sv = findSvc(m[1]);
        const out = {};
        const resolve = (v) => String(v).replace(/\$\{\{\s*([\w-]+)\.([A-Z0-9_]+)\s*\}\}/g, (all, s, k) => {
            const t = byName(s);
            if (!t) return all;
            if (k === 'AVEN_PRIVATE_DOMAIN') return t.instance.private_domain;
            return t.instance.variables[k] ?? all;
        });
        for (const [k, v] of Object.entries(sv ? sv.instance.variables : {})) out[k] = { value: resolve(v), source: /\$\{\{/.test(v) ? 'reference' : 'user' };
        out.PORT = { value: '8080', source: 'injected' };
        out.AVEN_PRIVATE_DOMAIN = { value: sv ? sv.instance.private_domain : '', source: 'injected' };
        return ok(out);
    });
    on('GET', /^\/api\/environments\/[^/]+\/shared-variables$/, () => ok({}));

    // Deployments
    on('GET', new RegExp(inst.source + '/deployments$'), (m) => ok((deployments.get(m[1]) || []).slice(0, 12).map(pub)));
    on('POST', new RegExp(inst.source + '/deploy$'), (m) => { const sv = findSvc(m[1]); return sv ? ok(pub(deploy(sv, 'manual'))) : missing(); });
    on('POST', /^\/api\/deployments\/([^/]+)\/(redeploy|rollback)$/, (m) => {
        for (const sv of services) if (deployments.get(sv.id).some((d) => d.id === m[1])) return ok(pub(deploy(sv, m[2])));
        return missing();
    });
    on('POST', /^\/api\/deployments\/([^/]+)\/cancel$/, (m) => {
        for (const sv of services) for (const d of deployments.get(sv.id)) if (d.id === m[1]) { d.status = 'cancelled'; d.finished_at = iso(Date.now()); }
        return none();
    });
    on('POST', new RegExp(inst.source + '/(restart|stop)$'), (m) => { const sv = findSvc(m[1]); if (sv) pushEvent(`deploy.${m[2] === 'restart' ? 'restarted' : 'stopped'}`, sv, `${sv.name} ${m[2] === 'restart' ? 'restarted' : 'stopped'}`); return none(); });
    on('POST', new RegExp(inst.source + '/scale$'), (m, b) => { const sv = findSvc(m[1]); sv.instance.replicas = b.replicas; return ok({ replicas: b.replicas }); });
    on('GET', /^\/api\/deployments\/([^/]+)$/, (m) => {
        for (const sv of services) { const d = deployments.get(sv.id).find((x) => x.id === m[1]); if (d) return ok(pub(d)); }
        return missing();
    });
    on('GET', /^\/api\/deployments\/([^/]+)\/build-logs$/, (m) => sse((signal) => buildLog(m[1], signal)));
    on('GET', /^\/api\/deployments\/([^/]+)\/deploy-logs$/, (m) => sse((signal) => deployLog(m[1], signal)));

    // Metrics, admin, data
    on('GET', new RegExp(inst.source + '/metrics$'), (m) => ok({ step_s: 60, replicas: 1, points: metrics(Math.max(0, services.indexOf(findSvc(m[1])))) }));
    on('GET', /^\/api\/environments\/[^/]+\/metrics$/, () => ok({ services: services.map((sv, k) => ({ service_id: sv.id, points: metrics(k) })) }));
    on('GET', new RegExp(inst.source + '/admin$'), (m) => {
        const sv = findSvc(m[1]);
        return ok({
            workspace: { id: 'ws_default', name: 'Team' }, project: { id: P, name: 'acme-shop' }, environment: { id: E, name: 'production' },
            service_id: sv.id, instance_id: sv.instance.id, current_deployment_id: sv.instance.current_deployment_id, node: nodes[0],
            containers: [{ name: `aven-${sv.name}-production-1`, role: 'replica', deployment_id: sv.instance.current_deployment_id, replica: '1', status: 'running', running: true, exit_code: 0, restart_count: 0, started_at: ago(3600e3), ips: { 'aven-env_production': ['10.42.0.5', 'fd8b:ca60:ccbd:c::5'] }, volumes: sv.volumes.map((v) => v.name) }],
            holds: [], audit: events.filter((e) => e.service_id === sv.id).slice(0, 8).map((e) => ({ id: e.id, actor_id: 'usr_admin', actor: 'admin@local', kind: e.kind, target: sv.name, message: e.message, ip: '100.80.1.3', created_at: e.created_at })),
            audit_hidden: false, can_control: true,
        });
    });
    on('GET', new RegExp(inst.source + '/networking$'), (m) => {
        const sv = findSvc(m[1]);
        const host = sv.instance.domains[0] && sv.instance.domains[0].host;
        return ok({
            detected_ports: [{ port: 8080, source: 'proc' }], effective_port: 8080,
            domains: sv.instance.domains.map((d) => ({ ...d, dns: [{ type: 'AAAA', name: d.host, value: '2001:db8:1943::15', status: 'ok' }], ipv6: '2001:db8:1943::15', effective_port: 8080, cert: { status: 'valid', not_after: ago(-80 * 86400e3) }, verification: { method: 'dns', verified_at: created, txt: { name: `_aven-verify.${d.host}`, value: `aven-verify=${sv.id}` } } })),
            tcp_proxy: { enabled: false, host: '', public_port: null, container_port: null, available: true },
            private: { dns_name: sv.name, fqdn: sv.instance.private_domain, aliases: [sv.name, sv.instance.private_domain], ipv4: ['10.42.0.5'], ipv6: ['fd8b:ca60:ccbd:c::5'], mesh_ports: [8080] },
            outbound: { ipv6_enabled: true, node_ipv6_egress: true, static_ips: { ipv4: null, ipv6: host ? '2001:db8:1943::15' : null } },
        });
    });
    on('POST', new RegExp(inst.source + '/domains$'), (m, b) => {
        const sv = findSvc(m[1]);
        const host = b.host || `${sv.name}-${Math.random().toString(36).slice(2, 6)}.apps.example.com`;
        const d = { host, kind: b.host ? 'custom' : 'generated', target_port: b.target_port ?? null, dns: [], status: 'active' };
        sv.instance.domains.push(d);
        pushEvent('domain.added', sv, `${host} added`);
        return ok(d);
    });
    on('DELETE', new RegExp(inst.source + '/domains/([^/]+)$'), (m) => { const sv = findSvc(m[1]); sv.instance.domains = sv.instance.domains.filter((d) => d.host !== decodeURIComponent(m[2])); return none(); });
    on('GET', new RegExp(inst.source + '/edge$'), () => ok(null));
    on('PUT', new RegExp(inst.source + '/edge/rules$'), (_m, b) => {
        for (const rule of Array.isArray(b.rules) ? b.rules : []) {
            const action = rule?.then;
            const name = action?.params?.name;
            if (action?.action === 'set_header' && /^(x-aven-|x-keel-|host$|content-length$|transfer-encoding$|connection$)/i.test(name)) {
                return { status: 400, json: { error: `${name} cannot be set by a rule` } };
            }
        }
        return ok(b);
    });
    on('GET', new RegExp(inst.source + '/pitr$'), () => ok({ supported: true, kind: 'postgres', config: { enabled: true, retention_days: 7, destination_id: 'dest_s3', epoch: 1, enabled_at: ago(9 * 86400e3), last_base_at: ago(20 * 3600e3), last_sync_at: ago(40e3) }, window: { earliest: ago(7 * 86400e3), latest: ago(40e3), bases: 7, logs: 1834, bytes: 2.4e9 }, running: [], restore: null }));
    on('GET', new RegExp(inst.source + '/data/tables$'), () => ok({ kind: 'postgres', truncated: false, tables: TABLES.map(([name, rows]) => ({ schema: 'public', name, kind: 'table', rows })) }));
    on('GET', new RegExp(inst.source + '/data/tables/([^/?]+)$'), (m, b, url) => {
        const name = decodeURIComponent(m[2]);
        const [columns, types, row] = ROWS[name] || ROWS.orders;
        const offset = +(url.searchParams.get('offset') || 0), limit = +(url.searchParams.get('limit') || 50);
        const total = (TABLES.find((t) => t[0] === name) || [0, 50])[1];
        const n = Math.max(0, Math.min(limit, total - offset));
        return ok({ schema: 'public', name, columns, column_types: types, primary_key: [columns[0]], editable: true, limit, offset, has_more: offset + n < total, truncated: false, rows: series(n, (i) => row(i + offset)) });
    });
    on('POST', new RegExp(inst.source + '/data/query$'), (m, b) => {
        const q = String(b.query || '').trim();
        const t0 = performance.now();
        const from = /from\s+([a-z_]+)/i.exec(q);
        const lim = /limit\s+(\d+)/i.exec(q);
        if (/^select/i.test(q) && from && ROWS[from[1]]) {
            const [columns, , row] = ROWS[from[1]];
            const n = Math.min(lim ? +lim[1] : 50, 200);
            if (/count\(\*\)/i.test(q)) return ok({ kind: 'table', columns: ['count'], rows: [[(TABLES.find((t) => t[0] === from[1]) || [0, 0])[1]]], text: '', truncated: false, row_count: 1, duration_ms: 3 });
            return ok({ kind: 'table', columns, rows: series(n, row), text: '', truncated: false, row_count: n, duration_ms: Math.round(performance.now() - t0) + 4 });
        }
        if (/^select/i.test(q)) return ok({ kind: 'table', columns: ['?column?'], rows: [[1]], text: '', truncated: false, row_count: 1, duration_ms: 1 });
        return ok({ kind: 'text', columns: [], rows: [], text: /^(update|delete|insert)/i.test(q) ? (ko ? '예시 데이터라 바뀌는 것은 없습니다.' : 'Example data: nothing was changed.') : 'OK', truncated: false, row_count: 0, duration_ms: 2 });
    });
    on('GET', /^\/api\/volumes\/([^/]+)\/backups$/, (m) => ok(series(5, (i) => ({ id: `bk${i}`, volume_id: m[1], size_bytes: 3.1e8 - i * 4e6, created_at: ago((i + 0.3) * 86400e3), status: 'done', error: null }))));
    on('POST', /^\/api\/volumes\/([^/]+)\/backups$/, (m) => ok({ id: id('bk'), volume_id: m[1], size_bytes: 3.12e8, created_at: iso(Date.now()), status: 'done', error: null }));
    on('GET', /^\/api\/volumes\/[^/]+\/backup-schedule$/, () => ok({ cron: '0 3 * * *', keep: 7 }));
    on('GET', /^\/api\/backup-destinations$/, () => ok([{ id: 'dest_s3', name: 'Backups (S3)', type: 's3', endpoint: 'https://s3.eu-central-1.amazonaws.com', region: 'eu-central-1', bucket: 'acme-backups', prefix: 'aven/', has_secret: true, created_at: created }]));
    on('POST', /^\/api\/environments\/[^/]+\/volumes$/, (m, b) => {
        const sv = findSvc(b.service_id);
        const volume = { id: id('vol'), project_id: P, environment_id: E, service_instance_id: sv.instance.id, name: b.name || `${sv.name}-data`, mount_path: b.mount_path, size_bytes: null, size_limit_mb: b.size_limit_mb ?? null, access_mode: 'ReadWriteOnce', created_at: iso(Date.now()) };
        sv.volumes.push(volume);
        sv.instance.pending_changes = [...new Set([...sv.instance.pending_changes, 'volumes'])];
        return ok(volume);
    });
    on('GET', /^\/api\/environments\/[^/]+\/volumes$/, () => ok(services.flatMap((x) => x.volumes)));

    // Events, notifications, observability
    on('GET', /^\/api\/projects\/[^/]+\/events$/, () => ok(events.slice(0, 50)));
    on('GET', /^\/api\/projects\/[^/]+\/events\/stream$/, () => sse((signal) => eventStream(signal)));
    let read = false;
    on('GET', /^\/api\/notifications$/, () => ok({ unread: read ? 0 : 2, notifications: events.slice(0, 8).map((e, i) => ({ id: `n_${e.id}`, event_id: e.id, project_id: P, environment_id: E, service_id: e.service_id, kind: e.kind, message: e.message, created_at: e.created_at, read_at: !read && i < 2 ? null : e.created_at })) }));
    on('POST', /^\/api\/notifications\/read(-all)?$/, () => { read = true; return none(); });
    on('GET', /^\/api\/notifications\/stream$/, () => sse((signal) => idle(signal)));
    on('GET', /^\/api\/environments\/[^/]+\/logs$/, (m, b, url) => sse((signal) => envLogs(url, signal)));
    on('GET', /^\/api\/environments\/[^/]+\/tracing$/, () => ok(services.filter((x) => !x.database_kind).map((sv) => ({ instance_id: sv.instance.id, service_id: sv.id, service_name: sv.name, enabled: sv.name !== 'worker', has_public_domain: sv.instance.domains.length > 0, updated_at: ago(5 * 86400e3), last_edge_span_at: ago(20e3), last_service_span_at: ago(20e3) }))));
    on('GET', /^\/api\/environments\/[^/]+\/trace-attributes$/, () => ok(['http.route', 'http.status_code', 'db.system', 'db.statement']));
    on('GET', /^\/api\/environments\/[^/]+\/traces$/, (m, b, url) => {
        let list = traces();
        if (url.searchParams.get('errors') === '1' || url.searchParams.get('errors') === 'true') list = list.filter((t) => t.error_count);
        const svc = url.searchParams.get('service');
        if (svc) list = list.filter((t) => t.service_id === svc);
        return ok(list);
    });
    on('GET', /^\/api\/environments\/[^/]+\/traces\/([^/]+)$/, (m) => ok(spans(m[1])));
    on('GET', /^\/api\/environments\/[^/]+\/(sandboxes|sandbox-checkpoints)$/, () => ok([]));
    on('GET', /^\/api\/projects\/[^/]+\/dashboards$/, () => ok([]));
    const alertRules = [];
    on('GET', /^\/api\/projects\/[^/]+\/alert-rules$/, () => ok(alertRules));
    on('POST', /^\/api\/projects\/[^/]+\/alert-rules$/, (m, b) => {
        const rule = { ...b, id: id('alr'), project_id: P, name: b.name || `{b.metric} ${b.comparator} ${b.threshold}`, last_state: 'ok', last_value: null, pending_since: null, last_fired_at: null, last_evaluated_at: null, created_at: iso(Date.now()) };
        alertRules.push(rule);
        return ok(rule);
    });
    on('DELETE', /^\/api\/projects\/[^/]+\/alert-rules\/([^/]+)$/, (m) => { alertRules.splice(alertRules.findIndex((x) => x.id === m[1]), 1); return none(); });
    on('GET', /^\/api\/projects\/[^/]+\/usage$/, () => ok(usage(true)));
    on('GET', /^\/api\/usage$/, () => ok(usage(false)));
    on('GET', /^\/api\/projects\/[^/]+\/usage\/limit$/, () => ok(null));

    // Templates
    const TEMPLATES = [
        ['umami', 'Umami', 'Privacy-friendly web analytics', 'Analytics', [['umami', 'image', 'ghcr.io/umami-software/umami:postgresql-latest'], ['postgres', 'database', null, 'postgres']], 1840],
        ['plausible', 'Plausible', 'Simple, open web analytics', 'Analytics', [['plausible', 'image', 'ghcr.io/plausible/community-edition:v2'], ['postgres', 'database', null, 'postgres'], ['clickhouse', 'image', 'clickhouse/clickhouse-server:24']], 1210],
        ['uptime-kuma', 'Uptime Kuma', 'Self-hosted status monitoring', 'Monitoring', [['uptime-kuma', 'image', 'louislam/uptime-kuma:1']], 2630],
        ['n8n', 'n8n', 'Workflow automation', 'Automation', [['n8n', 'image', 'n8nio/n8n:latest'], ['postgres', 'database', null, 'postgres']], 1975],
        ['ghost', 'Ghost', 'Publishing platform for blogs and newsletters', 'CMS', [['ghost', 'image', 'ghost:5'], ['mysql', 'database', null, 'mysql']], 860],
        ['minio', 'MinIO', 'S3-compatible object storage', 'Storage', [['minio', 'image', 'minio/minio:latest']], 1432],
    ].map(([key, name, description, category, svcs, count]) => ({
        key, name, description, icon: key, category, tags: [category.toLowerCase()], inputs: [], builtin: true, visibility: 'public',
        owner_user_id: null, deploy_count: count, created_at: null, updated_at: null,
        services: svcs.map(([n, st, image, db]) => ({ name: n, source_type: st, ...(image ? { image } : {}), ...(db ? { database_kind: db } : {}) })),
    }));
    on('GET', /^\/api\/templates$/, () => ok(TEMPLATES));
    on('GET', /^\/api\/templates\/([^/]+)$/, (m) => { const t = TEMPLATES.find((x) => x.key === m[1]); return t ? ok({ ...t, definition: null }) : missing(); });
    on('POST', /^\/api\/projects\/[^/]+\/templates\/([^/]+)$/, (m) => {
        const t = TEMPLATES.find((x) => x.key === m[1]);
        if (!t) return missing();
        const made = [];
        for (const s of t.services) {
            const r = routes.find(([mm, re]) => mm === 'POST' && re.test(`/api/projects/${P}/services`));
            made.push(r[2](null, { name: s.name === 'postgres' || s.name === 'mysql' ? `${t.key}-${s.name}` : s.name, source_type: s.source_type, image: s.image, database_kind: s.database_kind }).json);
        }
        return ok(made);
    });

    // Server, agent, misc
    on('GET', /^\/api\/system$/, () => ok({ version: 'v0.4.0', node: 'eu1', docker: 'ok', proxy: 'ok', base_domain: 'apps.example.com', public_ipv4: null, public_ipv6: '2001:db8:1943::1', disk_free_bytes: 1e11, cpu_cores: 8, tcp_proxy_domain: null }));
    on('GET', /^\/api\/system\/github$/, () => ok({ configured: true }));
    on('GET', /^\/api\/instance\/notice$/, () => ok({ announcement: null, maintenance: { enabled: false, message: '', block_logins: false, started_at: null }, exempt: true }));
    on('GET', /^\/api\/owner\/setup$/, () => ok({ items: [], required: 0, required_done: 0, complete: true, dismissed: true, dismissed_at: created, server: { public_url: '', base_domain: '', github_callback_url: '', github_webhook_url: '' } }));
    on('GET', /^\/api\/cli\/downloads$/, () => ok({ version: 'v0.4.0', install_script: 'curl -fsSL https://aven.example.com/install-cli.sh | sh', files: [['linux', 'amd64'], ['linux', 'arm64'], ['darwin', 'amd64'], ['darwin', 'arm64'], ['windows', 'amd64']].map(([os, arch]) => ({ name: `aven-${os}-${arch}${os === 'windows' ? '.exe' : ''}`, os, arch, url: '#', size: 14.2e6 + arch.length * 1e5, sha256: 'a3f1c9d2e8b74f6a0c5d3e9b1f7a2c4d6e8f0a1b3c5d7e9f1a3b5c7d9e1f3a5b', updated_at: ago(3 * 86400e3) })) }));
    // Accounts, access and server-owner settings
    const browser = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36';
    const people = [
        ['usr_admin', 'admin@local', 'Admin', 'admin'],
        ['usr_mina', 'mina@acme.dev', 'Mina Park', 'member'],
        ['usr_jonas', 'jonas@acme.dev', 'Jonas Weber', 'viewer'],
    ];
    const sessions = [
        { id: 'ses_current', user_id: 'usr_admin', created_at: ago(2 * 3600e3), expires_at: ago(-28 * 86400e3), last_seen: ago(10e3), ip: '100.80.1.21', user_agent: browser, current: true },
        { id: 'ses_phone', user_id: 'usr_admin', created_at: ago(5 * 86400e3), expires_at: ago(-25 * 86400e3), last_seen: ago(9 * 3600e3), ip: '100.80.1.34', user_agent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1', current: false },
    ];
    const tokens = [
        { id: 'tok_ci', user_id: 'usr_admin', name: 'GitHub Actions', prefix: 'aven_ci7k', scope: 'environment', workspace_id: 'ws_default', project_id: P, environment_id: E, role: 'member', expires_at: ago(-60 * 86400e3), last_used_at: ago(3 * 3600e3), created_at: ago(30 * 86400e3) },
        { id: 'tok_cli', user_id: 'usr_admin', name: 'aven CLI (laptop)', prefix: 'aven_x2mq', scope: 'instance', workspace_id: null, project_id: null, environment_id: null, role: 'admin', expires_at: null, last_used_at: ago(20 * 60e3), created_at: ago(12 * 86400e3) },
    ];
    const maintenance = { enabled: false, message: '', block_logins: false, pause_webhooks: false, started_at: null, started_by: '' };
    const announcement = { enabled: false, message: '', level: 'info', updated_at: null };
    const defaultNotifyEvents = ['deploy.failed', 'deploy.crashed', 'volume.limit_exceeded', 'alert.*'];
    let notifyEvents = defaultNotifyEvents;
    const notifyPrefs = () => ({ events: notifyEvents, defaults: defaultNotifyEvents, available: ['deploy.failed', 'deploy.crashed', 'deploy.live', 'alert.*', 'volume.limit_exceeded', 'volume.near_limit', 'backup.failed', 'cron.failed', 'node.unavailable'] });
    const flags = [
        { id: 'flg_checkout', project_id: P, name: 'new-checkout', type: 'bool', environment_id: E, default_value: false, rules: [{ id: 'r1', when: 'user.email endsWith "@acme.dev"', value: true }], configured: true, updated_at: ago(2 * 86400e3) },
        { id: 'flg_banner', project_id: P, name: 'promo-banner', type: 'string', environment_id: E, default_value: 'winter-sale', rules: [], configured: true, updated_at: ago(6 * 86400e3) },
    ];
    const capLabels = { users: 'Users', workspaces: 'Workspaces', resources: 'Resource limits', nodes: 'Nodes', security: 'Security', sso: 'SSO', oauth_apps: 'OAuth apps', notifications: 'Notifications', audit: 'Audit log', agent: 'Agent', backups: 'Backups', usage: 'Usage', service_controls: 'Service controls' };
    const day = (msAgo) => new Date(Date.now() - msAgo).toISOString().slice(0, 10);
    const dbBackups = (sv) => series(6, (i) => ({ id: 'dbb' + i, service_id: sv.id, environment_id: E, instance_id: sv.instance.id, kind: sv.database_kind, status: 'done', trigger: i === 2 ? 'manual' : 'schedule', destination_id: 'dest_s3', file_name: sv.name + '-' + day((i + 0.2) * 86400e3) + '.dump', size_bytes: 4.1e7 - i * 6e5, error: null, created_at: ago((i + 0.2) * 86400e3), finished_at: ago((i + 0.2) * 86400e3 - 42e3) }));

    on('GET', /^\/api\/auth\/sessions$/, () => ok(sessions));
    on('GET', /^\/api\/auth\/passkeys$/, () => ok([{ id: 'pk_mac', rp_id: 'aven.example.com', name: 'MacBook Touch ID', created_at: ago(20 * 86400e3), last_used_at: ago(2 * 3600e3) }]));
    on('GET', /^\/api\/tokens$/, () => ok(tokens));
    on('POST', /^\/api\/tokens$/, (m, b) => {
        const info = { id: id('tok'), user_id: 'usr_admin', name: b.name, prefix: 'aven_demo', scope: b.scope, workspace_id: 'ws_default', project_id: b.project_id ?? null, environment_id: b.environment_id ?? null, role: b.role, expires_at: b.expires_in_days ? ago(-b.expires_in_days * 86400e3) : null, last_used_at: null, created_at: iso(Date.now()) };
        tokens.unshift(info);
        return ok({ ...info, token: 'aven_demo_example_token' });
    });
    on('DELETE', /^\/api\/tokens\/([^/]+)$/, (m) => { tokens.splice(tokens.findIndex((x) => x.id === m[1]), 1); return none(); });
    const invites = [];
    on('GET', /^\/api\/invites$/, () => ok(invites));
    on('POST', /^\/api\/invites$/, (m, b) => {
        const invite = { id: id('inv'), email: b.email, role: b.role ?? 'member', project_id: b.project_id ?? null, project_role: b.project_role ?? null, created_by: 'usr_admin', created_at: iso(Date.now()), expires_at: ago(-7 * 86400e3) };
        invites.push(invite);
        return ok({ invite, token: 'example-invite', url: 'https://aven.example.com/invite?token=example-invite' });
    });
    on('DELETE', /^\/api\/invites\/([^/]+)$/, (m) => { invites.splice(invites.findIndex((x) => x.id === m[1]), 1); return none(); });
    on('GET', /^\/api\/users$/, () => ok(people.map(([uid, email, name], i) => ({ id: uid, email, name, role: i === 0 ? 'owner' : 'member', totp_enabled: i < 2, passkey_count: i === 0 ? 1 : 0, builtin: false, disabled: false, created_at: ago((40 - i * 9) * 86400e3), last_login_at: ago((i * 30 + 2) * 3600e3) }))));
    on('GET', /^\/api\/auth\/notification-preferences$/, () => ok(notifyPrefs()));
    on('PUT', /^\/api\/auth\/notification-preferences$/, (m, b) => { notifyEvents = b.events || []; return ok(notifyPrefs()); });
    on('GET', /^\/api\/github\/connection$/, () => ok({ app_configured: true, connected: true, source: 'oauth', login: 'acme-admin', scopes: 'repo', connected_at: ago(30 * 86400e3), expires_at: null, refresh_expires_at: null, callback_url: 'https://aven.example.com/api/github/callback', webhook_url: 'https://aven.example.com/api/github/webhook', secret_configured: true }));
    on('GET', /^\/api\/projects\/[^/]+\/members$/, () => ok(people.map(([uid, email, name, role], i) => ({ project_id: P, user_id: uid, role, created_at: ago((40 - i * 9) * 86400e3), email, name, workspace_role: i === 0 ? 'owner' : 'member' }))));
    on('GET', /^\/api\/workspaces\/[^/]+\/members$/, () => ok(people.map(([uid, email, name], i) => ({ disabled: false, workspace_id: 'ws_default', user_id: uid, role: i === 0 ? 'owner' : 'member', created_at: ago((40 - i * 9) * 86400e3), email, name }))));
    on('GET', /^\/api\/workspaces\/[^/]+\/resource-limits$/, () => ok({ workspace: me.workspaces[0], limits: { cpu_cores: 16, memory_mb: 32768, volume_mb: 204800 }, allocated: { cpu_cores: 5, memory_mb: 7168, volume_mb: 30720, unlimited_cpu: 0, unlimited_memory: 0, unlimited_volume: 0, instances: services.length, sandboxes: 0, volumes: services.filter((x) => x.volumes.length).length } }));
    on('GET', /^\/api\/workspaces\/[^/]+\/access-group-settings$/, () => ok({ access_groups_enabled: false }));
    on('GET', /^\/api\/projects\/[^/]+\/access-groups$/, () => ok({ enabled: false, groups: [], group_grants: [] }));
    on('GET', /^\/api\/access-controls\/policies$/, () => ok({ access_groups_enabled: false, restrict_generated_domains: false, restrict_tcp_proxy: false, restrict_deployment_sources: false, instance_admin: true, workspace_admin: true }));
    on('GET', /^\/api\/projects\/[^/]+\/flags$/, () => ok({ project_id: P, environment_id: E, flags }));
    on('GET', /^\/api\/projects\/[^/]+\/notification-channels$/, () => ok([{ id: 'ch_discord', project_id: P, kind: 'discord', name: '#deploys', url: 'https://discord.com/api/webhooks/…', secret_set: false, recipients: [], events: ['deploy.failed', 'deploy.crashed', 'alert.*'], enabled: true, created_at: ago(25 * 86400e3) }]));
    on('GET', /^\/api\/projects\/[^/]+\/environments\/[^/]+\/config$/, () => ok({ version: 1, project_name: project.name, services: services.map((x) => (x.database_kind ? { name: x.name, source_type: 'database', database_kind: x.database_kind } : { name: x.name, source_type: x.source_type })) }));
    on('GET', /^\/api\/projects\/[^/]+\/environments\/[^/]+\/config\/partials$/, () => ok({ environment_id: E, environment_name: env.name, config_etag: 'W/"demo"', iac_partials: {}, whole_project_available: true }));
    on('GET', new RegExp(inst.source + '/db-backups$'), (m) => { const sv = services.find((x) => x.id === m[1]); return sv ? ok(dbBackups(sv)) : missing(); });
    on('GET', new RegExp(inst.source + '/db-backups/config$'), () => ok({ enabled: true, cron: '0 3 * * *', retention: 7, destination_id: 'dest_s3' }));

    // Redis browser: a few keys the example app would keep, shaped like RedisValue in internal/api/dbdata.go.
    const redisKeys = {
        'session:7f3a9c': { type: 'hash', ttl: 3540, value: [{ field: 'user_id', value: '1042' }, { field: 'cart', value: '3 items' }, { field: 'locale', value: 'en' }] },
        'session:b21e04': { type: 'hash', ttl: 1820, value: [{ field: 'user_id', value: '877' }, { field: 'cart', value: 'empty' }, { field: 'locale', value: 'ko' }] },
        'cache:home:products': { type: 'string', ttl: 240, value: '[{"id":12,"name":"Linen shirt"},{"id":31,"name":"Canvas tote"}]' },
        'queue:emails': { type: 'list', ttl: -1, value: ['order-confirmation:5521', 'password-reset:877'] },
        'ratelimit:api:100.80.1.21': { type: 'string', ttl: 42, value: '17' },
        'leaderboard:weekly': { type: 'zset', ttl: -1, value: [{ member: 'mina', score: '1240' }, { member: 'jonas', score: '980' }, { member: 'admin', score: '455' }] },
    };
    on('GET', new RegExp(inst.source + '/data/keys$'), (m, b, url) => {
        const pattern = new RegExp('^' + (url.searchParams.get('pattern') || '*').replace(/[.+?^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*') + '$');
        return ok({ cursor: '0', db: 0, keys: Object.entries(redisKeys).filter(([key]) => pattern.test(key)).map(([key, k]) => ({ key, type: k.type, ttl: k.ttl })) });
    });
    on('GET', new RegExp(inst.source + '/data/keys/([^/?]+)$'), (m) => {
        const key = decodeURIComponent(m[2]);
        const k = redisKeys[key];
        return k ? ok({ key, type: k.type, ttl: k.ttl, db: 0, length: k.value.length, value: k.value, truncated: false }) : missing();
    });

    on('GET', /^\/api\/instance\/overview$/, () => ok({
        users: { total: people.length, active: people.length, disabled: 0, admins: 1 }, pending_invites: 0, generated_at: iso(Date.now()),
        workspaces: [{ ...me.workspaces[0], members: people.length, projects: 1, services: services.length, instances: services.length, unhealthy_instances: 0 }],
        nodes: nodes.map((n) => ({ id: n.id, name: n.name, status: n.status, is_local: n.is_local, schedulable: n.schedulable })),
    }));
    on('GET', /^\/api\/owner$/, () => ok({
        owners: [{ id: 'usr_admin', email: 'admin@local', name: 'Admin', builtin: false, disabled: false, totp_enabled: true, superadmin: false, source: 'role', last_login_at: ago(2 * 3600e3), created_at: created }],
        superadmins: [], maintenance, announcement,
        admin_caps: Object.entries(capLabels).map(([capId, label]) => ({ id: capId, label, allowed: capId !== 'backups' })),
        counts: { sessions: sessions.length, api_tokens: tokens.length, users: people.length },
        server: {
            version: 'v0.5.1', node: 'eu1', go_version: 'go1.25.4', pid: 1184, started_at: ago(6 * 86400e3), uptime_seconds: 6 * 86400,
            systemd: true, data_dir: '/var/lib/aven', db_name: 'aven.db', db_bytes: 4.6e7, public_url: 'https://aven.example.com',
            admin_password_set: false, legacy_api_token_set: false, github_webhook_secret_set: true, github_oauth_configured: true,
            legacy_agents_disabled: true, secure_cookie: true, trusted_proxies: 0, smtp_configured: true,
        },
    }));
    on('PUT', /^\/api\/owner\/maintenance$/, (m, b) => {
        Object.assign(maintenance, b, { started_at: b.enabled ? maintenance.started_at || iso(Date.now()) : null, started_by: b.enabled ? 'admin@local' : '' });
        return ok(maintenance);
    });
    on('PUT', /^\/api\/owner\/announcement$/, (m, b) => { Object.assign(announcement, b, { updated_at: iso(Date.now()) }); return ok(announcement); });
    on('GET', /^\/api\/owner\/sessions$/, () => ok(sessions.map((s) => ({ ...s, saml_authenticated: false, email: 'admin@local', name: 'Admin', user_role: 'owner', builtin: false, disabled: false }))));
    on('GET', /^\/api\/owner\/tokens$/, () => ok(tokens.map((tok) => ({ ...tok, email: 'admin@local', user_name: 'Admin', user_role: 'owner' }))));
    on('GET', /^\/api\/owner\/backups$/, () => ok(series(5, (i) => ({ name: 'aven-' + day(i * 86400e3) + '.db.gz', bytes: 1.21e7 - i * 9e4, modified_at: ago((i + 0.15) * 86400e3) }))));
    on('GET', /^\/api\/owner\/self-service$/, () => ok({ enabled: false, from_env: false, server: { mode: 'systemd', unit: 'aven-server.service', version: 'v0.5.1', update_available: false } }));
    on('GET', /^\/api\/owner\/github-connections$/, () => ok([{ user_id: 'usr_admin', user_name: 'Admin', email: 'admin@local', login: 'acme-admin' }]));
    on('GET', /^\/api\/owner\/cloudflare$/, () => ok({
        enabled: true, has_token: true, token_hint: '…9f2c', mode: 'dns', proxied: false, wildcards: false, zones: ['example.com'],
        status: {
            enabled: true, syncing: false, last_sync: ago(4 * 60e3), load_balancing: 'unavailable', changes: 0,
            zones: [{ id: 'zone_example', name: 'example.com', account: 'Acme', plan: 'Free', records: 4, load_balancers: 0 }],
            hosts: services.flatMap((x) => x.instance.domains).map((d) => ({ host: d.host, zone: 'example.com', mode: 'dns', nodes: ['node_local'] })),
            pools: [],
        },
    }));

    on('GET', /^\/api\/ai\/settings$/, () => ok({ endpoint: 'https://api.openai.com/v1', model: 'gpt-4.1-mini', key_set: true, key_hint: 'sk-…3f9c', configured: true }));
    const threads = new Map();
    const runs = new Map();
    const threadItem = ({ messages, latest, ...item }) => item;
    on('GET', /^\/api\/ai\/threads$/, (m, b, url) => {
        const projectId = url.searchParams.get('project_id');
        return ok([...threads.values()].filter((t) => !projectId || t.project_id === projectId)
            .sort((a, b) => b.updated_at.localeCompare(a.updated_at)).slice(0, 50).map(threadItem));
    });
    on('GET', /^\/api\/ai\/threads\/([^/]+)$/, (m) => {
        const thread = threads.get(m[1]);
        if (!thread) return missing();
        const { snapshot, journal } = thread.latest;
        const view = { ...threadItem(thread), messages: thread.messages.slice(), latest_run: snapshot, active_run_cursor: 0 };
        if (snapshot.status === 'running') {
            view.active_run_id = snapshot.id;
            view.active_run_cursor = journal.length;
        }
        return ok(view);
    });
    on('DELETE', /^\/api\/ai\/threads\/([^/]+)$/, (m) => {
        const thread = threads.get(m[1]);
        if (!thread) return missing();
        if (thread.latest.snapshot.status === 'running') return conflict('Finish or cancel the active run before deleting the thread.');
        threads.delete(thread.id);
        for (const [id, run] of runs) if (run.snapshot.thread_id === thread.id) runs.delete(id);
        return none();
    });
    on('POST', /^\/api\/ai\/(runs|chat)$/, (m, b) => {
        const legacy = m[1] === 'chat';
        const input = b.prompt || (legacy && b.message);
        const prompt = typeof input === 'string' ? input.trim() : '';
        const bytes = new TextEncoder().encode(prompt);
        if (!prompt || bytes.length > 20000) return bad('prompt is required (max 20000 bytes)');
        const runId = b.run_id ?? '';
        if (typeof runId !== 'string' || (runId && !/^run_[0-9a-f]{32}$/.test(runId))) return bad('invalid run_id');
        let thread = threads.get(b.thread_id);
        if (runs.has(runId) || thread?.latest.snapshot.status === 'running') {
            return conflict('This run ID already exists or the thread has an active run. Open the run to see its status.');
        }
        if (b.thread_id && !thread) return missing();
        if (b.project_id && b.project_id !== P) return missing();
        if (!thread) {
            thread = { id: id('th'), title: new TextDecoder().decode(bytes.subarray(0, 120)), created_at: iso(Date.now()), messages: [] };
            threads.set(thread.id, thread);
        }
        if (b.project_id) thread.project_id = b.project_id;
        addAgentMessage(thread, { role: 'user', content: prompt });
        const snapshot = { id: runId || id('run'), thread_id: thread.id, status: 'running' };
        const run = { snapshot, journal: [], waiters: new Set(), controller: new AbortController() };
        runs.set(snapshot.id, run);
        thread.latest = run;
        executeAgentRun(run, thread, prompt).catch((err) => {
            if (run.snapshot.status !== 'running') return;
            run.snapshot = { ...snapshot, status: 'failed', error: err.message };
            appendRunEvent(run, 'error', { message: err.message });
        });
        return legacy ? sse((signal) => legacyAgentStream(run, signal)) : { status: 201, json: snapshot };
    });
    on('GET', /^\/api\/ai\/runs\/([^/]+)$/, (m) => {
        const run = runs.get(m[1]);
        return run ? ok(run.snapshot) : missing();
    });
    on('GET', /^\/api\/ai\/runs\/([^/]+)\/events$/, (m, b, url, headers) => {
        const run = runs.get(m[1]);
        if (!run) return missing();
        const raw = url.searchParams.get('after') || new Headers(headers).get('Last-Event-ID') || '0';
        const cursor = Number(raw);
        if (!/^[+-]?\d+$/.test(raw) || cursor < 0 || cursor > run.journal.length) return bad('invalid event cursor');
        return sse((signal) => followAgentRun(run, cursor, signal));
    });
    on('POST', /^\/api\/ai\/runs\/([^/]+)\/cancel$/, (m) => {
        const run = runs.get(m[1]);
        if (!run) return missing();
        if (run.snapshot.status === 'running') {
            run.controller.abort();
            run.snapshot = { ...run.snapshot, status: 'cancelled' };
            appendRunEvent(run, 'cancelled', {});
        }
        return ok(run.snapshot);
    });
    on('POST', /^\/api\/ai\/runs\/([^/]+)\/decision$/, (m, b) => {
        if (typeof b.call_id !== 'string' || !b.call_id || typeof b.approve !== 'boolean') return bad('call_id and approve are required');
        return runs.has(m[1]) ? conflict('This call is no longer waiting for a decision.') : missing();
    });

    /* ── streams ───────────────────────────────────────────────────────── */

    async function* idle(signal) { while (!signal.aborted) await sleep(30000, signal); }

    async function* eventStream(signal) {
        const queue = [];
        let wake = null;
        const fn = (ev) => { queue.push(ev); if (wake) wake(); };
        listeners.add(fn);
        try {
            while (!signal.aborted) {
                tick();
                while (queue.length) yield { event: 'event', data: JSON.stringify(queue.shift()) };
                await sleep(400, signal, (finish) => { wake = finish; });
                wake = null;
            }
        } finally { listeners.delete(fn); }
    }

    // The build log of a real `aven up` (website/config/site.php), replayed at the pace of the deployment's clock.
    async function* buildLog(did, signal) {
        let d = null, sv = null;
        for (const s of services) { const x = deployments.get(s.id).find((y) => y.id === did); if (x) { d = x; sv = s; } }
        if (!d) return;
        const start = d._start || Date.parse(d.created_at);
        const image = sv.source_type !== 'repo';
        const at = (off) => hhmmss(start + off);
        const lines = image ? [
            [0, `${at(0)} ==> initializing`], [300, `${at(300)} pulling ${sv.instance.image}`], [1100, `${at(1100)} ${sv.instance.image}: Pull complete`],
            [1400, `${at(1400)} ==> deploying`], [3600, `${at(3600)} ==> healthchecking`], [4000, `${at(4000)} healthcheck OK: TCP ${sv.instance.private_domain}`], [5200, `${at(5200)} status: live`],
        ] : [
            [0, `${at(0)} ==> initializing`], [600, `${at(600)} cloning ${sv.instance.repo_url} (main ${(d.commit_sha || '').slice(0, 7)})`],
            [1200, `${at(1200)} ==> building`], [1300, `${at(1300)} builder=auto → dockerfile`],
            [1600, '#1 [internal] load build definition from Dockerfile'], [1900, '#2 [internal] load metadata for docker.io/library/node:22-alpine'],
            [2400, '#5 [stage-0 1/6] FROM docker.io/library/node:22-alpine'], [2900, '#6 [stage-0 2/6] WORKDIR /app'],
            [3400, '#7 [stage-0 3/6] COPY package.json package-lock.json ./'], [4300, '#8 [stage-0 4/6] RUN npm ci'],
            [5300, '#9 [stage-0 5/6] COPY . .'], [5900, '#10 [stage-0 6/6] RUN npm run build'], [6600, `#12 naming to docker.io/aven/${sv.id}:${d.id} done`],
            [7000, `${at(7000)} ==> deploying`], [8800, `${at(8800)} ==> healthchecking`], [9600, `${at(9600)} healthcheck OK: GET http://[fd8b:ca60:ccbd:c::4]:8080/ → 200`],
            [10400, `${at(10400)} status: live`],
        ];
        let last = d.status;
        for (const [off, text] of lines) {
            const wait = start + off - Date.now();
            if (wait > 0) await sleep(wait, signal);
            if (signal.aborted) return;
            tick();
            if (d.status !== last) { last = d.status; yield { event: 'status', data: d.status }; }
            yield { event: 'log', data: text };
        }
        while (!['live', 'removed', 'cancelled', 'failed'].includes(d.status) && !signal.aborted) { await sleep(300, signal); tick(); }
        yield { event: 'done', data: d.status === 'removed' ? 'live' : d.status };
    }

    async function* deployLog(did, signal) {
        let sv = null;
        for (const s of services) if (deployments.get(s.id).some((y) => y.id === did)) sv = s;
        if (!sv) return;
        const mine = LOGS.filter((l) => l[0] === sv.name);
        const pick = mine.length ? mine : [[sv.name, 'ready to accept connections']];
        for (let i = 0; i < 30; i++) yield { event: 'log', data: JSON.stringify({ t: ago((30 - i) * 41e3), replica: `${sv.name}-1`, stream: 'stdout', msg: pick[i % pick.length][1] }) };
        let i = 0;
        while (!signal.aborted) { await sleep(2200, signal); if (signal.aborted) return; yield { event: 'log', data: JSON.stringify({ t: iso(Date.now()), replica: `${sv.name}-1`, stream: 'stdout', msg: pick[i++ % pick.length][1] }) }; }
    }

    // Live: a backlog, then a new line every second or two, like a busy little shop.
    async function* envLogs(url, signal) {
        const errors = url.searchParams.get('level') === 'error';
        const only = (url.searchParams.get('services') || '').split(',').filter(Boolean);
        const q = (url.searchParams.get('q') || '').toLowerCase();
        const keep = (svc, msg) => (!only.length || only.includes(byName(svc)?.id)) && (!q || msg.toLowerCase().includes(q));
        const line = (svc, msg, t, err) => ({ event: 'log', data: JSON.stringify({ t: iso(t), replica: `${svc}-1`, stream: err ? 'stderr' : 'stdout', msg, service_id: byName(svc)?.id }) });
        if (errors) { for (const [svc, msg, ms] of ERRORS) if (keep(svc, msg)) yield line(svc, msg, Date.now() - ms, true); await idle(signal).next(); return; }
        for (let i = 0; i < 60; i++) { const [svc, msg] = LOGS[i % LOGS.length]; if (keep(svc, msg)) yield line(svc, msg, Date.now() - (60 - i) * 37e3); }
        let i = 0;
        while (!signal.aborted) {
            await sleep(900 + ((i * 577) % 1300), signal);
            if (signal.aborted) return;
            const [svc, msg] = LOGS[(i * 5 + 3) % LOGS.length];
            i++;
            if (keep(svc, msg) && byName(svc)) yield line(svc, msg, Date.now());
        }
    }

    function addAgentMessage(thread, message) {
        thread.messages.push(message);
        thread.updated_at = iso(Date.now());
    }

    function appendRunEvent(run, event, data) {
        run.journal.push({ id: run.journal.length + 1, event, data: JSON.stringify(data) });
        for (const wake of run.waiters) wake();
    }

    async function* followAgentRun(run, cursor, signal) {
        while (!signal.aborted) {
            if (cursor < run.journal.length) {
                yield run.journal[cursor++];
                continue;
            }
            if (run.snapshot.status !== 'running') return;
            await new Promise((resolve) => {
                const wake = () => {
                    run.waiters.delete(wake);
                    signal.removeEventListener('abort', wake);
                    resolve();
                };
                run.waiters.add(wake);
                signal.addEventListener('abort', wake, { once: true });
            });
        }
    }

    async function* legacyAgentStream(run, signal) {
        const { thread_id } = run.snapshot;
        yield { event: 'thread', data: JSON.stringify({ thread_id }) };
        for await (const { event, data } of followAgentRun(run, 0, signal)) {
            if (event === 'done') yield { event, data: JSON.stringify({ thread_id, response: run.snapshot.response }) };
            else if (event === 'cancelled') yield { event: 'error', data: JSON.stringify({ message: 'run cancelled' }) };
            else yield { event: event === 'message' ? 'token' : event, data };
        }
    }

    // Only the creating POST starts this work. Each reader follows the same journal with its own cursor.
    async function executeAgentRun(run, thread, text) {
        const { signal } = run.controller;
        const online = services.filter((s) => s.instance.status === 'online').length;
        const deploying = services.filter((s) => deployments.get(s.id).some((d) => !['live', 'removed', 'cancelled', 'failed'].includes(d.status)));
        const lower = text.toLowerCase();
        let calls, reply;
        if (/log|error|오류|로그|에러/.test(lower)) {
            calls = [['search_logs', { level: 'error', since: '24h' }]];
            reply = ko
                ? `지난 24시간 오류 로그는 ${ERRORS.length}건입니다. api의 POST /api/checkout이 결제 대행사 타임아웃(10초)으로 502를 냈고, 같은 시각 storefront가 그 502를 받아 500을 냈습니다. worker는 주문 18211 동기화 중 교착이 한 번 있었지만 재시도로 끝났습니다. 결제 대행사 호출에 타임아웃과 재시도를 두는 게 좋겠습니다.`
                : `There were ${ERRORS.length} error lines in the last 24 hours. api's POST /api/checkout returned 502 after the payment provider timed out (10 s), and storefront turned that into a 500 at the same time. worker hit one deadlock syncing order 18211 and the retry succeeded. A shorter timeout with a retry on the payment call would help.`;
        } else if (/cpu|memory|메모리|사용|usage/.test(lower)) {
            calls = [['get_environment_metrics', { range: '1h' }]];
            reply = ko
                ? `지난 1시간 CPU는 redis가 평균 7%로 가장 높고 나머지는 3~5%입니다. 메모리는 redis 약 350MB, postgres 약 300MB, api 약 220MB이고 상한(1GB)까지 여유가 있습니다. 지금은 늘릴 필요가 없어 보입니다.`
                : `Over the last hour redis has the highest CPU at about 7% on average; the rest sit at 3–5%. Memory is about 350 MB for redis, 300 MB for postgres and 220 MB for api, well under the 1 GB limits. Nothing needs scaling right now.`;
        } else if (/deploy|fail|배포|실패/.test(lower)) {
            const latest = services.map((s) => [s, deployments.get(s.id)[0]]).filter(([, d]) => d)
                .sort((x, y) => Date.parse(y[1].created_at) - Date.parse(x[1].created_at))[0];
            calls = [['list_deployments', { limit: 5 }]];
            if (!latest) reply = ko ? '아직 배포가 없습니다.' : 'There are no deployments yet.';
            else reply = ko
                ? `최근 배포는 ${latest[0].name}이고 상태는 ${latest[1].status}입니다. 실패한 배포는 없습니다.${deploying.length ? ` 지금 ${deploying.map((s) => s.name).join(', ')} 배포가 진행 중입니다.` : ''}`
                : `The latest deployment is ${latest[0].name}, now ${latest[1].status}. No deployments have failed.${deploying.length ? ` ${deploying.map((s) => s.name).join(', ')} ${deploying.length > 1 ? 'are' : 'is'} deploying right now.` : ''}`;
        } else {
            calls = [['list_services', { environment: 'production' }], ['get_service_metrics', { service: 'api', range: '1h' }]];
            reply = ko
                ? `production에 서비스 ${services.length}개가 있고 ${online}개가 온라인입니다.${deploying.length ? ` ${deploying.map((s) => s.name).join(', ')}는 배포 중입니다.` : ''} api는 지난 1시간 p95 87ms에 오류가 없습니다. 가장 느린 요청은 POST /api/checkout(312ms)이고 그중 35%가 postgres의 SELECT orders입니다. orders.customer_id에 인덱스를 추가하면 줄어들 겁니다.`
                : `production has ${services.length} services and ${online} are online.${deploying.length ? ` ${deploying.map((s) => s.name).join(', ')} ${deploying.length > 1 ? 'are' : 'is'} deploying.` : ''} api's p95 over the last hour is 87 ms with no errors. The slowest route is POST /api/checkout (312 ms); about 35% of it is the SELECT on orders in postgres. An index on orders.customer_id should cut that down.`;
        }
        for (const [i, [name, args]] of calls.entries()) {
            await sleep(500, signal);
            if (signal.aborted) return;
            addAgentMessage(thread, { role: 'tool', tool: name });
            appendRunEvent(run, 'tool', { call_id: `c${i}`, name, arguments: args, is_error: false });
        }
        await sleep(300, signal);
        if (signal.aborted) return;
        addAgentMessage(thread, { role: 'assistant', content: reply });
        run.snapshot = { ...run.snapshot, status: 'completed', response: reply };
        appendRunEvent(run, 'message', { text: reply });
        appendRunEvent(run, 'done', { response: reply });
    }

    /* ── entry ─────────────────────────────────────────────────────────── */

    const GET_LIST = /s$|list|logs|rules|checkpoints|policies|connections|channels/;
    return {
        state: { services, deployments, events },
        deploy: (name) => { const sv = byName(name); return sv ? deploy(sv) : null; },
        sseText({ id, event, data }) {
            const idLine = id == null ? '' : `id: ${id}\n`;
            const lines = String(data).split('\n').map((line) => `data: ${line}`);
            return `${idLine}event: ${event}\n${lines.join('\n')}\n\n`;
        },
        async handle(method, rawUrl, body, headers) {
            const url = new URL(rawUrl, 'http://aven.local');
            const path = url.pathname.replace(/\/+$/, '');
            tick();
            for (const [m, re, fn] of routes) {
                if (m !== method) continue;
                const mm = re.exec(path);
                if (mm) return fn(mm, body || {}, url, headers);
            }
            // Anything else: an empty answer of the shape the dashboard expects for that kind of path.
            if (method === 'GET') return /stream$/.test(path) ? sse((signal) => idle(signal)) : ok(GET_LIST.test(path) ? [] : null);
            return method === 'DELETE' ? none() : ok(body && Object.keys(body).length ? body : {});
        },
    };
}

if (typeof module !== 'undefined' && module.exports) module.exports = createAvenMock;
else self.createAvenMock = createAvenMock;
