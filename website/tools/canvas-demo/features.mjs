// Captures the feature screenshots (public/img/features/<key>-<lang>.png, 2x) from the real dashboard.
// Needs mock-api.mjs on :7171 and `next dev` on :3990 (see README.md).
import { chromium } from 'playwright-core';
import fs from 'node:fs';
import path from 'node:path';

const OUT = path.resolve(import.meta.dirname, '../../public/img/features');
const WEB = process.env.WEB_URL ?? 'http://127.0.0.1:3990';
const MOCK = process.env.MOCK_URL ?? 'http://127.0.0.1:7171';
fs.mkdirSync(OUT, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.CHROME });

for (const lang of ['en', 'ko']) {
    await fetch(`${MOCK}/__reset?lang=${lang}`);
    const ctx = await browser.newContext({ viewport: { width: 1024, height: 820 }, deviceScaleFactor: 2, colorScheme: 'dark', reducedMotion: 'reduce' });
    await ctx.addInitScript((l) => localStorage.setItem('aven.locale', l), lang);
    const p = await ctx.newPage();
    const go = async (u) => { await p.goto(WEB + u, { waitUntil: 'networkidle' }); await p.waitForTimeout(1500); };
    const shot = (key, clip) => p.screenshot({ path: `${OUT}/${key}-${lang}.png`, clip });
    const box = async (sel) => p.locator(sel).first().boundingBox();

    // deploy: a redeploy in progress (building) next to the active deployment.
    await fetch(`${MOCK}/api/services/svc_api/instances/env_prod/deploy`, { method: 'POST' });
    await new Promise((r) => setTimeout(r, 2500));
    await go('/?project=prj_demo&env=env_prod&svc=svc_api');
    let b = await box('aside.metro-pane');
    await shot('deploy', { x: b.x, y: b.y, width: b.width, height: 560 });

    // data: the database step of the create palette.
    await go('/?project=prj_demo&env=env_prod');
    await p.getByRole('button', { name: lang === 'en' ? 'Add' : '추가', exact: true }).first().click();
    await p.waitForTimeout(500);
    await p.keyboard.press('ArrowDown'); await p.keyboard.press('Enter'); await p.waitForTimeout(600);
    b = await box('.palette-root');
    await shot('data', { x: b.x, y: b.y, width: b.width, height: b.height });

    await p.setViewportSize({ width: 1280, height: 860 });
    // network: the Networking section of a service's settings (public domain with TLS and IPv6, private DNS).
    await go('/?project=prj_demo&env=env_prod&svc=svc_store&tab=settings');
    const heading = p.locator('.metro-pane-content').getByText(lang === 'en' ? 'Public networking' : '공개 네트워킹', { exact: true }).first();
    await heading.evaluate((el) => el.scrollIntoView({ block: 'start' }));
    await p.evaluate(() => document.querySelector('.metro-pane-content').scrollBy(0, -110));
    await p.waitForTimeout(600);
    b = await box('aside.metro-pane');
    await shot('network', { x: b.x + 30, y: b.y + 240, width: 640, height: 470 });

    // servers: the node list.
    await go('/nodes/');
    await p.setViewportSize({ width: 1024, height: 860 });
    await p.waitForTimeout(500);
    // The bordered list that holds the node rows, from its top to the end of the second row.
    b = await p.evaluate(() => {
        let el = [...document.querySelectorAll('*')].find((e) => e.childNodes.length === 1 && e.textContent.trim() === 'eu1');
        while (el && el.getBoundingClientRect().width < 700) el = el.parentElement;
        const r = el.getBoundingClientRect();
        return { x: r.x, y: r.y, width: r.width };
    });
    await shot('servers', { x: b.x - 1, y: b.y - 1, width: b.width + 2, height: 470 });
    await ctx.close();
}
await browser.close();
