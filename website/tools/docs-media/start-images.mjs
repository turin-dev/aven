// The three pictures on the docs home page (public/img/docs/<slug>-<locale>.webp), from the example dashboard and the
// installer recording. Needs a running website, see README.md.
//   CHROME=/path/to/chrome SITE=http://127.0.0.1:8080 node start-images.mjs
import { chromium } from 'playwright-core';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

const SITE = process.env.SITE ?? 'http://127.0.0.1:8080';
const site = path.resolve(import.meta.dirname, '../../public');
const out = path.join(site, 'img/docs');
fs.mkdirSync(out, { recursive: true });
const webp = (from, to, ...filter) => execFileSync('ffmpeg', ['-y', '-loglevel', 'error', '-i', from, ...filter, '-quality', '86', path.join(out, to)]);

const browser = await chromium.launch({ executablePath: process.env.CHROME });
for (const lang of ['ko', 'en']) {
    const page = await browser.newPage({ viewport: { width: 1000, height: 640 }, deviceScaleFactor: 1.6 });
    const shot = async (name, query, clip) => {
        await page.goto(SITE + '/demo/app/?project=prj_demo&env=env_prod' + query + '&lang=' + lang);
        await page.waitForTimeout(3000);
        const png = path.join(out, name + '.png');
        await page.screenshot({ path: png, clip });
        webp(png, name + '-' + lang + '.webp');
        fs.unlinkSync(png);
    };
    await shot('overview', '', { x: 58, y: 52, width: 940, height: 587.5 });
    await shot('first-service', '&svc=svc_store', { x: 88, y: 60, width: 910, height: 568.75 });
    // The end of the installer recording: the dashboard address and the password.
    webp(path.join(site, 'media/docs/install-' + lang + '.jpg'), 'install-' + lang + '.webp', '-vf', 'crop=640:400:225:270');
    await page.close();
}
await browser.close();
