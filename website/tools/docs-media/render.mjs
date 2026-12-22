// Turns a recording from record.py into public/media/docs/<name>.mp4 and a <name>.jpg poster.
//   CHROME=/path/to/chrome node render.mjs <recording.json> <name>
// Pauses longer than MAX_IDLE seconds are shortened, or MAX_READ right after a chapter starts so there is time to
// read. Chapter times are printed for the video block in the page.
import { chromium } from 'playwright-core';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import fs from 'node:fs';
import path from 'node:path';

const [recording, name] = process.argv.slice(2);
const here = import.meta.dirname;
const site = path.resolve(here, '../../public');
const out = path.join(site, 'media/docs');
const FPS = 12, MAX_IDLE = 1.6, MAX_READ = 4.5, TAIL = 4;
const { cols, rows, events } = JSON.parse(fs.readFileSync(recording, 'utf8'));

let shift = 0, last = 0, limit = MAX_IDLE;
const tape = events.map(([t, kind, data]) => {
    if (t - last > limit) shift += t - last - limit;
    last = t;
    limit = kind === 'c' ? MAX_READ : MAX_IDLE;
    return { t: t - shift, kind, data };
});
const length = tape.at(-1).t + TAIL;

const browser = await chromium.launch({ executablePath: process.env.CHROME });
const page = await browser.newPage({ viewport: { width: 1280, height: 720 } });
// Serve the page's files from disk so the fonts load without a web server.
await page.route('http://docs.local/**', (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === '/') return route.fulfill({ contentType: 'text/html', body: '<!DOCTYPE html><meta charset="utf-8">' });
    const file = url.pathname.startsWith('/@xterm/') ? path.join(here, 'node_modules', url.pathname) : path.join(site, url.pathname);
    return route.fulfill({ path: file });
});
await page.goto('http://docs.local/');
await page.addStyleTag({ url: 'http://docs.local/css/fonts.css' });
await page.addStyleTag({ url: 'http://docs.local/@xterm/xterm/css/xterm.css' });
await page.addStyleTag({ content: 'body{margin:0;height:100vh;display:grid;place-items:center;background:#11130F}.xterm-viewport{overflow:hidden!important;background:transparent!important}' });
await page.addScriptTag({ url: 'http://docs.local/@xterm/xterm/lib/xterm.js' });
// Draws every character on the grid; the default renderer lets boxes with Hangul or bold text drift.
await page.addScriptTag({ url: 'http://docs.local/@xterm/addon-canvas/lib/addon-canvas.js' });
await page.evaluate(async ({ cols, rows, glyphs }) => {
    const family = '"JetBrains Mono", "Pretendard Variable", monospace';
    // Hangul is split over many font files, so load the ones this recording needs before the first frame.
    await Promise.all(['400', '500'].flatMap((w) => ['JetBrains Mono', 'Pretendard Variable'].map((f) => document.fonts.load(w + ' 16px "' + f + '"', glyphs))));
    const el = document.body.appendChild(document.createElement('div'));
    let size = 24;
    do {
        el.replaceChildren();
        window.term?.dispose();
        window.term = new Terminal({ cols, rows, fontSize: size, fontWeightBold: '500', lineHeight: 1.15, fontFamily: family, theme: { background: '#11130F', foreground: '#EBEEE7', cursor: '#A9CF6E', green: '#A9CF6E', brightGreen: '#C2E08E' } });
        window.term.open(el);
        window.term.loadAddon(new CanvasAddon.CanvasAddon());
        size -= 0.5;
    } while (el.offsetWidth > 1240 || el.offsetHeight > 690);
}, { cols, rows, glyphs: [...new Set(tape.map((e) => e.data).join(''))].filter((c) => c > ' ').join('') });

fs.mkdirSync(out, { recursive: true });
const ffmpeg = spawn('ffmpeg', ['-y', '-loglevel', 'error', '-f', 'image2pipe', '-framerate', String(FPS), '-c:v', 'png', '-i', '-',
    '-c:v', 'libx264', '-preset', 'slow', '-crf', '24', '-pix_fmt', 'yuv420p', '-movflags', '+faststart', path.join(out, name + '.mp4')], { stdio: ['pipe', 'inherit', 'inherit'] });
let next = 0, frame;
for (let i = 0; i < length * FPS; i++) {
    let data = '';
    for (; next < tape.length && tape[next].t <= i / FPS; next++) {
        if (tape[next].kind === 'o') data += tape[next].data;
        else console.log(Math.floor(tape[next].t / 60) + ':' + String(Math.floor(tape[next].t % 60)).padStart(2, '0') + ' ' + tape[next].data);
    }
    if (data || !frame) {
        await page.evaluate((d) => new Promise((done) => window.term.write(d, () => requestAnimationFrame(() => requestAnimationFrame(done)))), data);
        frame = await page.screenshot();
    }
    if (!ffmpeg.stdin.write(frame)) await once(ffmpeg.stdin, 'drain');
}
await page.screenshot({ path: path.join(out, name + '.jpg'), type: 'jpeg', quality: 82 });
ffmpeg.stdin.end();
const [code] = await once(ffmpeg, 'close');
await browser.close();
if (code) process.exit(code);
console.log(name + '.mp4: ' + length.toFixed(0) + 's, ' + (fs.statSync(path.join(out, name + '.mp4')).size / 1024).toFixed(0) + ' KB');
