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

// The page drives its step panel when asked and says what the list looked like
// afterwards. Asking here rather than in the caller keeps the one URL the check
// opens and the URL the page check needs in the same place.
const pageUrl = url + (url.includes('?') ? '&' : '?') + 'panelcheck=1';

const profile = mkdtempSync(join(tmpdir(), 'pagecheck-'));
const chrome = spawn(process.env.CHROME || 'google-chrome', [
  '--headless=new', '--disable-gpu', '--no-sandbox', '--disable-dev-shm-usage',
  '--no-first-run', '--no-default-browser-check', '--disable-extensions',
  '--window-size=1000,700',
  `--user-data-dir=${profile}`,
  pageUrl,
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
  // Two failures look identical from here and are not the same: a browser that
  // never asked for the page, and a page that loaded and did not run. So the
  // first wait is for the request the browser makes, and only then for what the
  // page says about itself. The page is served with its script inline, so it
  // makes no asset requests of its own - an empty asset list means nothing
  // either way now.
  let fetched = false;
  let pos = null;
  let chromeExit = null;
  chrome.on('exit', (code, signal) => { chromeExit = { code, signal }; });

  const deadline = Date.now() + 60000;
  let log = { requests: [], pageReports: [] };
  while (Date.now() < deadline) {
    await sleep(250);
    try {
      const l = await get('/api/log');
      if (l.status === 200 && l.body) log = l.body;
    } catch (_) { /* the engine is not up yet */ }
    if (!fetched && (log.requests || []).some((r) => r.startsWith('GET / '))) fetched = true;
    if (!fetched) continue;
    try {
      const { status, body } = await get('/api/uipos');
      if (status === 200 && body && body.w > 0 && body.h > 0) { pos = body; break; }
    } catch (_) { /* the page has not reported yet */ }
  }

  const assets = (log.requests || []).filter((l) => !l.includes('/api/'));
  const said = log.pageReports || [];

  if (!pos) {
    console.error(fetched
      ? 'FAIL: the browser loaded the page, and the page never said where its Record button is'
      : 'FAIL: the browser never asked for the page at all');
    console.error('requests the engine answered: ' + JSON.stringify(log.requests || []));
    console.error('assets requested: ' + JSON.stringify(assets));
    for (const r of said) console.error('the page reported: ' + r);
    if (chromeExit) console.error('the browser exited: ' + JSON.stringify(chromeExit));
    if (chromeErr.trim()) console.error('browser said: ' + chromeErr.trim().split('\n').slice(-5).join(' | '));
    throw new Error(fetched ? 'the page never reported its button' : 'the browser never loaded the page');
  }

  // The window has to know which build it is, and say the same thing the
  // engine does. A stale or invented number here is how a person ends up unable
  // to tell whether they have the new build.
  const about = await get('/api/about');
  const want = about.body && about.body.version;
  if (!want) throw new Error('the engine did not say which version it is');
  // The page reports its version on its own request, which can land a moment
  // after the button position that ended the wait above.
  let shown = said.find((r) => r.startsWith('about: version '));
  for (let i = 0; i < 12 && !shown; i++) {
    await sleep(250);
    try {
      const l = await get('/api/log');
      if (l.status === 200 && l.body) {
        log = l.body;
        shown = (log.pageReports || []).find((r) => r.startsWith('about: version '));
      }
    } catch (_) { /* keep waiting */ }
  }
  if (!shown) throw new Error('the page never reported a version (engine says ' + want + ')');
  if (shown.trim() !== 'about: version ' + want) {
    throw new Error('the page says "' + shown.trim() + '", the engine says ' + want);
  }

  // The review step is the panel in the window: it has to be there, and it has
  // to behave like a list a person can change. The page renamed the first step,
  // moved it down one and deleted the last one, and said what it saw.
  let panel = (log.pageReports || []).find((r) => r.startsWith('steps: panel '));
  for (let i = 0; i < 12 && !panel; i++) {
    await sleep(250);
    try {
      const l = await get('/api/log');
      if (l.status === 200 && l.body) {
        log = l.body;
        panel = (log.pageReports || []).find((r) => r.startsWith('steps: panel '));
      }
    } catch (_) { /* keep waiting */ }
  }
  if (!panel) {
    console.error('FAIL: the window never showed a step list to edit - is there a take on disk for it to open?');
    for (const r of (log.pageReports || [])) console.error('the page reported: ' + r);
    throw new Error('the step panel did not report');
  }
  const before = Number((panel.match(/before=(\d+)/) || [])[1]);
  const after = Number((panel.match(/after=(\d+)/) || [])[1]);
  if (!(before > 1) || after !== before - 1) {
    throw new Error('the panel deleted the wrong number of steps: ' + panel);
  }
  // Renamed the first step, moved it down one, deleted the last row. So: one
  // row fewer, the renamed one sits second, and neither the old name nor the
  // deleted step is anywhere in the list. Written against the transformation
  // rather than against a take's titles, so it holds on any take.
  const titles = JSON.parse((panel.match(/titles=(\[.*\])$/) || [])[1] || '[]');
  const was = JSON.parse((panel.match(/ was=(.*) lastWas=/) || [])[1] || '""');
  const lastWas = JSON.parse((panel.match(/ lastWas=(.*) titles=/) || [])[1] || '""');
  if (titles.length !== after) {
    throw new Error('the panel said ' + after + ' steps and left ' + titles.length + ': ' + panel);
  }
  if (titles[1] !== 'Renamed by the page check') {
    throw new Error('the renamed step is not where the move put it: ' + panel);
  }
  if (titles.indexOf(was) >= 0) {
    throw new Error('the old name survived the rename: ' + panel);
  }
  if (titles.indexOf(lastWas) >= 0) {
    throw new Error('the deleted step is still in the list: ' + panel);
  }
  console.log('the step panel: ' + panel.replace(/^steps: /, ''));
  console.log('the renamed step moved with its own row, and the delete removed exactly one');

  const inside = pos.x >= 0 && pos.y >= 0 && pos.x + pos.w <= 1000 && pos.y + pos.h <= 700;
  console.log(`PASS: the page said Record is at ${pos.x},${pos.y} ${pos.w}x${pos.h}` +
    (inside ? ' (inside a 1000x700 window)' : ' (outside the window - the click would miss)'));
  console.log('the window is Onceover ' + want + ', the same version the engine reports');
  console.log('assets served: ' + JSON.stringify(assets));
  for (const r of (log.pageReports || [])) console.log('the page reported: ' + r);
  if (!inside) throw new Error('the button is not inside the window');
}

main()
  .then(async () => { await cleanup(); process.exit(0); })
  .catch(async (e) => {
    console.error(String(e && e.message ? e.message : e));
    await cleanup();
    process.exit(1);
  });
