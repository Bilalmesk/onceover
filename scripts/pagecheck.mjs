// Checks the window's page in a real browser: it must load, run its script and
// tell the app where its Record button is. The app's own window cannot show a
// console, so a page that silently does nothing is indistinguishable from a
// click that missed; this is the check that separates them, and it runs
// wherever a browser does.
//
//   node scripts/pagecheck.mjs "http://127.0.0.1:PORT/?token=..."
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const url = process.argv[2];
if (!url) {
  console.error('usage: pagecheck.mjs <engine url with token>');
  process.exit(2);
}
const base = url.split('?')[0].replace(/\/$/, '');
const token = new URL(url).searchParams.get('token');
if (!token) {
  console.error('the url has no token');
  process.exit(2);
}

const port = 9000 + Math.floor(Math.random() * 900);
const profile = mkdtempSync(join(tmpdir(), 'pagecheck-'));
const chrome = spawn(process.env.CHROME || 'google-chrome', [
  '--headless=new', '--disable-gpu', '--no-sandbox', '--disable-dev-shm-usage',
  '--no-first-run', '--no-default-browser-check',
  '--window-size=1000,700',
  `--remote-debugging-port=${port}`,
  `--user-data-dir=${profile}`,
  url,
], { stdio: ['ignore', 'pipe', 'pipe'] });

let chromeErr = '';
chrome.stderr.on('data', (d) => { chromeErr += d.toString(); });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function targets() {
  const r = await fetch(`http://127.0.0.1:${port}/json/list`);
  return r.json();
}

async function main() {
  let page = null;
  for (let i = 0; i < 60 && !page; i++) {
    await sleep(250);
    try {
      const list = await targets();
      page = list.find((t) => t.type === 'page' && t.url.startsWith('http://127.0.0.1'));
    } catch (_) { /* chrome is still starting */ }
  }
  if (!page) throw new Error('the browser never opened the page\n' + chromeErr);

  const problems = [];
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  let id = 0;
  const send = (method, params) => ws.send(JSON.stringify({ id: ++id, method, params: params || {} }));

  await new Promise((resolve, reject) => {
    ws.onopen = resolve;
    ws.onerror = (e) => reject(new Error('devtools socket: ' + (e.message || 'failed')));
  });
  ws.onmessage = (m) => {
    let msg;
    try { msg = JSON.parse(m.data); } catch (_) { return; }
    if (msg.method === 'Runtime.exceptionThrown') {
      const d = msg.params.exceptionDetails || {};
      problems.push('page exception: ' + (d.exception?.description || d.text || 'unknown'));
    }
    if (msg.method === 'Log.entryAdded' && msg.params.entry.level === 'error') {
      problems.push('page log: ' + msg.params.entry.text + ' ' + (msg.params.entry.url || ''));
    }
    if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
      problems.push('console.error: ' + msg.params.args.map((a) => a.value ?? a.description ?? '').join(' '));
    }
  };
  send('Runtime.enable');
  send('Log.enable');

  // The page says where its button is; wait for it to say so.
  let pos = null;
  for (let i = 0; i < 80 && !pos; i++) {
    await sleep(250);
    try {
      const r = await fetch(`${base}/api/uipos?token=${encodeURIComponent(token)}`);
      if (r.ok) {
        const p = await r.json();
        if (p.w > 0 && p.h > 0) pos = p;
      }
    } catch (_) { /* the engine is still coming up */ }
  }

  // What the engine was asked for, so a failure names a missing asset instead
  // of only saying that nothing arrived.
  const log = await (await fetch(`${base}/api/log?token=${encodeURIComponent(token)}`)).json();
  const assets = (log.requests || []).filter((l) => !l.includes('/api/'));

  if (!pos) {
    console.error('FAIL: the page never said where its Record button is');
    console.error('requests: ' + JSON.stringify(assets, null, 2));
    if (log.pageError) console.error('page reported: ' + log.pageError);
    for (const p of problems) console.error(p);
    throw new Error('nothing was posted');
  }

  const inside = pos.x >= 0 && pos.y >= 0 && pos.x + pos.w <= 1000 && pos.y + pos.h <= 700;
  console.log(`PASS: the page said Record is at ${pos.x},${pos.y} ${pos.w}x${pos.h}` +
    (inside ? ' (inside a 1000x700 window)' : ' (outside the window - the click would miss)'));
  if (problems.length) {
    console.log('page warnings:');
    for (const p of problems) console.log('  ' + p);
  }
  console.log('assets served: ' + JSON.stringify(assets));
  if (!inside) throw new Error('the button is not inside the window');
  ws.close();
}

main()
  .then(() => { chrome.kill('SIGKILL'); rmSync(profile, { recursive: true, force: true }); process.exit(0); })
  .catch((e) => {
    console.error(String(e && e.message ? e.message : e));
    chrome.kill('SIGKILL');
    rmSync(profile, { recursive: true, force: true });
    process.exit(1);
  });
