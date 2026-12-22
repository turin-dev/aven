// Does every exercise in the docs the way a reader would and fails unless each step ticks itself off.
//   CHROME=/path/to/chrome SITE=http://127.0.0.1:8080 node check-try.mjs [slug …]
import { chromium } from 'playwright-core';

const SITE = process.env.SITE ?? 'http://127.0.0.1:8080';
const only = process.argv.slice(2);
const browser = await chromium.launch({ executablePath: process.env.CHROME });
let failed = 0;

for (const lang of ['ko', 'en']) {
    const L = (ko, en) => (lang === 'ko' ? ko : en);
    const button = (name, which = 'first') => (f) => f.getByRole('button', { name, exact: true })[which]().click();
    const text = (name) => (f) => f.getByText(name, { exact: true }).first().click();
    const tab = (ko, en) => (f) => f.locator('aside').getByText(L(ko, en), { exact: true }).first().click();
    const option = (name) => (f) => f.locator('.palette-root').getByText(name).first().click();
    const type = (words) => (f, p) => p.keyboard.type(words);
    const press = (key) => (f, p) => p.keyboard.press(key);
    const wait = (ms) => (f, p) => p.waitForTimeout(ms);
    const close = button(L('패널 닫기', 'Close panel'));
    const add = button(L('추가', 'Add'));
    const settings = tab('설정', 'Settings');
    const domain = [button(L('도메인 생성', 'Generate domain')), wait(600), button(L('도메인 생성', 'Generate domain'), 'last')];

    // One list of actions per step; an empty list waits for the step to complete by itself.
    const exercises = {
        overview: [[text('api')], [tab('변수', 'Variables')], [tab('지표', 'Metrics')], [(f) => f.locator('a[href*="/nodes"]').first().click()]],
        'first-service': [[add], [option(L('Docker 이미지', 'Docker image'))], [option('nginx:alpine')], [], [settings], domain],
        deployments: [
            [button(L('로그 보기', 'View logs'))],
            [button(L('배포 상세 닫기', 'Close deployment details')), wait(600), (f) => f.getByRole('button', { name: L('배포 작업 더 보기', 'More deployment actions') }).nth(1).click(), wait(400), (f) => f.getByText(L('롤백', 'Rollback'), { exact: true }).last().click(), wait(500), button(L('롤백', 'Rollback'), 'last')],
            [],
        ],
        variables: [
            [tab('변수', 'Variables')],
            null, // the next step ticks this one off too
            [button(L('새 변수', 'New variable')), wait(300), type('FEATURE_X'), (f) => f.locator('aside input').nth(1).fill('on'), press('Enter'), wait(800), (f) => f.getByRole('button', { name: L('배포', 'Deploy') }).last().click()],
            [],
        ],
        databases: [
            [add, wait(300), option(L('데이터베이스', 'Database'))],
            [option('PostgreSQL')],
            [wait(1200), close, wait(600), text('postgres')],
            [tab('데이터베이스', 'Database'), wait(600), text('orders')],
            [wait(500), (f) => f.locator('aside textarea').first().fill('SELECT * FROM customers LIMIT 5'), press('Enter')],
        ],
        domains: [[settings], domain, [wait(800), button(L('사용자 지정 도메인', 'Custom domain')), wait(300), (f) => f.getByPlaceholder('app.example.com').fill('shop.example.com'), button(L('도메인 추가', 'Add domain'), 'last')]],
        templates: [[text('Uptime Kuma'), wait(500), button(L('배포', 'Deploy'), 'last')], [], [settings], domain],
        logs: [[(f) => f.locator('input').first().click(), type('checkout')], [(f) => f.locator('nav a, aside a, a').filter({ has: f.locator('svg.lucide-network, svg.lucide-workflow') }).first().click(), wait(1200), text('api')], [tab('지표', 'Metrics')]],
        scaling: [[settings], [wait(800), (f) => f.locator('aside input[type=number], aside input[inputmode=numeric]').first().fill('2'), wait(300), button(L('재배포 없이 지금 적용', 'Apply now without redeploying'))]],
        servers: [[button(L('노드 추가', 'Add node')), wait(400), button(L('설치 명령 만들기', 'Create install command'))]],
        backups: [[tab('백업', 'Backup')], [wait(500), button(L('백업', 'Backup'))], [(f, p) => p.locator('.try li').nth(2).locator('button').click()]],
    };

    for (const [slug, steps] of Object.entries(exercises)) {
        if (only.length && !only.includes(slug)) continue;
        const context = await browser.newContext({ viewport: { width: 1360, height: 900 } });
        const page = await context.newPage();
        page.setDefaultTimeout(6000);
        const errors = [];
        page.on('pageerror', (e) => errors.push(e.message));
        let at = 0;
        try {
            await page.goto(SITE + (lang === 'ko' ? '/ko' : '') + '/docs/' + slug);
            const items = page.locator('.try li');
            if (await items.count() !== steps.length) throw new Error('the page has ' + await items.count() + ' steps, this script ' + steps.length);
            await page.locator('[data-try-start]').click();
            // Full window, so the dashboard is not scaled down: Playwright misses its targets inside a scaled frame.
            await page.addStyleTag({ content: '.nav{display:none}.try{position:fixed!important;inset:0;z-index:99;margin:0!important;display:flex;flex-direction:column}.try-frame.on{flex:1;height:auto!important}' });
            const frame = page.frameLocator('.try-frame iframe');
            await frame.locator('body').waitFor();
            await page.waitForTimeout(2500);
            for (; at < steps.length; at++) {
                if (!steps[at]) continue;
                for (const act of steps[at]) await act(frame, page);
                await page.waitForFunction((n) => document.querySelectorAll('.try li')[n].classList.contains('done'), at, { timeout: 20000 });
            }
            if (errors.length) throw new Error(errors.join('; '));
            console.log('ok   ' + lang + '/' + slug);
        } catch (e) {
            failed++;
            console.log('FAIL ' + lang + '/' + slug + ' step ' + (at + 1) + ': ' + e.message.split('\n').slice(0, 2).join(' '));
            if (process.env.SHOTS) await page.screenshot({ path: process.env.SHOTS + '/fail-' + lang + '-' + slug + '.png' });
        }
        await context.close();
    }
}
await browser.close();
process.exit(failed ? 1 : 0);
