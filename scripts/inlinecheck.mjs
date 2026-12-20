// Every inline script in the page the app serves must parse. A script that is
// truncated or malformed never runs, and a script that never runs looks exactly
// like a page that renders and does nothing - which is a whole night of Windows
// runs to discover from the outside.
//
//   node scripts/inlinecheck.mjs "http://127.0.0.1:PORT/?token=..."
import { spawn } from 'node:child_process';

const url = process.argv[2];
if (!url) {
  console.error('usage: inlinecheck.mjs <engine url with token>');
  process.exit(2);
}

const res = await fetch(url);
if (!res.ok) {
  console.error(`FAIL: the page answered ${res.status}`);
  process.exit(1);
}
const html = await res.text();

// Inline scripts only: a tag with a src is a different failure (and is not used
// by the app any more, since the script is served inside the document).
const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)]
  .filter((m) => !/\bsrc\s*=/.test(m[1]))
  .map((m, i) => ({ i, text: m[2] }));

if (!scripts.length) {
  console.error('FAIL: the page has no inline scripts at all');
  process.exit(1);
}

let bad = 0;
for (const { i, text } of scripts) {
  const file = `/tmp/inlinecheck-${process.pid}-${i}.js`;
  const { writeFileSync, unlinkSync } = await import('node:fs');
  writeFileSync(file, text);
  const r = spawn(process.execPath, ['--check', file], { stdio: ['ignore', 'ignore', 'pipe'] });
  let err = '';
  r.stderr.on('data', (d) => { err += d.toString(); });
  const code = await new Promise((resolve) => r.on('exit', resolve));
  unlinkSync(file);
  if (code === 0) {
    console.log(`ok: inline script ${i}, ${text.length} characters`);
  } else {
    bad++;
    console.error(`FAIL: inline script ${i} does not parse (${text.length} characters)`);
    console.error(err.trim().split('\n').slice(0, 4).join('\n'));
  }
}

if (bad) {
  console.error(`${bad} of ${scripts.length} inline scripts do not parse`);
  process.exit(1);
}
console.log(`PASS: all ${scripts.length} inline scripts parse`);
