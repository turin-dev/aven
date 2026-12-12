const assert = require('node:assert/strict');
const { test } = require('node:test');
const createAvenMock = require('./mock.cjs');

test('demo networking and build logs show Aven DNS and image names', async () => {
    const demo = createAvenMock();
    const svc = demo.state.services.find((s) => s.name === 'api');
    const instance = svc.instance;
    const path = `/api/services/${svc.id}/instances/${instance.environment_id}`;
    const { json } = await demo.handle('GET', path + '/networking');
    assert.deepEqual(json.private.aliases, ['api', 'api.production.aven.internal']);
    const { host, verification } = json.domains[0];
    assert.equal(verification.txt.name, '_aven-verify.' + host);
    assert.match(verification.txt.value, /^aven-verify=.+/);

    const logs = await demo.handle('GET', `/api/deployments/${instance.current_deployment_id}/build-logs`);
    const lines = [];
    for await (const event of logs.stream(new AbortController().signal)) {
        if (event.event === 'log') lines.push(event.data);
    }
    assert.ok(lines.some((line) => line.includes(`naming to docker.io/aven/${svc.id}:`)));
});

test('demo rule writes reject protected request and response headers', async () => {
    const demo = createAvenMock();
    const path = '/api/services/svc_api/instances/env_prod/edge/rules';
    const rule = (name, target) => ({
        priority: 1,
        if: { attr: 'http.path', op: 'eq', value: '/' },
        then: { action: 'set_header', params: { name, value: '1', target } },
    });
    for (const target of ['request', 'response']) {
        for (const [name, status] of [['x-AvEn-Edge', 400], ['X-Keel-Gateway', 400], ['X-Frame-Options', 200]]) {
            const result = await demo.handle('PUT', path, { version: 1, rules: [rule(name, target)] });
            assert.equal(result.status, status, name);
        }
    }
});
