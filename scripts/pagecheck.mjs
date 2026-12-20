// Checks the window's page in a real browser: it must load, run its script and
// tell the app where its Record button is. The app's own window cannot show a
// console, so a page that silently does nothing is indistinguishable from a
// click that missed; this is the check that separates them, and it runs
// wherever a browser does.
//
//   node scripts/pagecheck.mjs "http://127.0.0.1:PORT/?token=..."
//
// It deliberately needs nothing but node and chrome: no devtools protocol, no
// websocket, no packages. The page reports itself to the engine, so the engine
// is where the answer is read from.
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

const profile = mkdtempSync(join(tmpdir(), 'pagecheck-'));
const chrome = spawn(process.env.CHROME || 'google-chrome', [
  '--headless=new', '--disable-gpu', '--no-sandbox', '--disable-dev-shm-usage',
  '--no-first-run', '--no-default-browser-check', '--disable-extensions',
  '--window-size=1000,700',
  `--user-data-dir=${profile}`,
  url,
], { stdio: ['ignore', 'ignore', 'pipe'] });

let chromeErr = '';
chrome.stderr.on('data', (d) => { chromeErr += d.toString(); });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function get(path) {
  const r = await fetch(`${base}${path}?token=${encodeURIComponent(token)}`);
  return { status: r.status, body: r.ok ? await r.json() : null };
}

// A temp directory that will not delete is not a failed check. Killing the
// browser and deleting its profile in the same breath raced the browser's own
// last writes and turned a PASS into a red job.
async function cleanup() {
  try { chrome.kill('SIGKILL'); } catch (_) { /* already gone */ }
  // Wait for the browser to be gone before taking its profile away: deleting
  // under a process still writing is what made this a red job on a green check.
  await Promise.race([new Promise((r) => chrome.once('exit', r)), sleep(3000)]);
  for (let i = 0; i < 6; i++) {
    try { rmSync(profile, { recursive: true, force: true }); return; } catch (_) { await sleep(250); }
  }
}

async function main() {
  let pos = null;
  for (let i = 0; i < 60 && !pos; i++) {
    await sleep(250);
    try {
      const { status, body } = await get('/api/uipos');
      if (status === 200 && body && body.w > 0 && body.h > 0) pos = body;
    } catch (_) { /* the page has not run yet */ }
  }

  // What the page asked for, so a failure names a missing asset instead of
  // only saying that nothing arrived.
  let log = { requests: [], pageReports: [] };
  try { log = (await get('/api/log')).body || log; } catch (_) { /* nothing to report */ }
  const assets = (log.requests || []).filter((l) => !l.includes('/api/'));

  if (!pos) {
    console.error('FAIL: the page never said where its Record button is');
    console.error('assets requested: ' + JSON.stringify(assets));
    for (const r of log.pageReports || []) console.error('the page reported: ' + r);
    if (chromeErr.trim()) console.error('browser said: ' + chromeErr.trim().split('\n').slice(-3).join(' | '));
    throw new Error('nothing was posted');
  }

  const inside = pos.x >= 0 && pos.y >= 0 && pos.x + pos.w <= 1000 && pos.y + pos.h <= 700;
  console.log(`PASS: the page said Record is at ${pos.x},${pos.y} ${pos.w}x${pos.h}` +
    (inside ? ' (inside a 1000x700 window)' : ' (outside the window - the click would miss)'));
  console.log('assets served: ' + JSON.stringify(assets));
  for (const r of log.pageReports || []) console.log('the page reported: ' + r);
  if (!inside) throw new Error('the button is not inside the window');
}

main()
  .then(async () => { await cleanup(); process.exit(0); })
  .catch(async (e) => {
    console.error(String(e && e.message ? e.message : e));
    await cleanup();
    process.exit(1);
  });
