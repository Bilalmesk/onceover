// Wires the window to the engine. The page also opens straight from disk, in
// which case there is no engine to ask and the demo take in the markup stays
// on screen; nothing here invents a take that is not on disk.
(() => {
  // A marker at the first line, moved along as this file runs. If the page
  // reports nothing at all, the marker says whether this script ran at all and
  // where it stopped, instead of leaving it to be guessed at from outside.
  // The marker goes to the document title as well as to window: if the title
  // carries it and window does not, this script is running somewhere the probe
  // is not looking.
  function mark(v) {
    window.__ocLive = v;
    try { document.title = 'onceover ' + v; } catch (e) {}
  }
  mark('started');
  window.onerror = function (m, f, l) {
    mark('error:' + m);
    return false;
  };
  // The window injects the token before any of this runs, so a navigation that
  // loses its query string cannot leave the page silently inert.
  const token = (typeof window.__ocToken === 'string' && window.__ocToken)
    || new URLSearchParams(location.search).get('token');
  mark(token ? 'token' : 'no-token');
  if (!token) return; // opened as a file: the static demo stands

  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;'}[c]));

  async function call(path, method) {
    const r = await fetch(path + (path.includes('?') ? '&' : '?') + 'token=' + encodeURIComponent(token),
      {method: method || 'GET'});
    const text = await r.text();
    let body = null;
    try { body = text ? JSON.parse(text) : null; } catch (_) { body = {error: text}; }
    if (!r.ok) throw new Error((body && (body.error || body.message)) || (path + ': ' + r.status));
    return body;
  }

  // If one of this page's own actions fails, say so to the engine. A caught
  // exception never reaches window.onerror, so without this the app's window
  // can fail silently and look exactly like a click that missed.
  function reportProblem(where, e) {
    try {
      fetch('/api/uierr?token=' + encodeURIComponent(token), {
        method: 'POST',
        body: where + ': ' + ((e && e.message) || e),
      }).catch(function () {});
    } catch (_) {}
  }

  // The page carries both languages; a line this script writes itself has to
  // come from the same place, or an Arabic window shows English in the one
  // place a new person looks first.
  function tr(key) {
    try {
      const dict = (typeof ar !== 'undefined' && ar) ? AR : EN;
      return dict[key] || key;
    } catch (e) {
      return key;
    }
  }

  function setText(key, text) {
    const el = document.querySelector(`[data-s="${key}"]`);
    if (el) el.textContent = text;
  }

  // The three things a take produces are pages of this app, not files handed to
  // a browser. A desktop app that finishes a recording by launching Chrome
  // reads as a web page in a window, and the whole point of this one is that it
  // is not one: the guide and the walkthrough open in a frame inside the app's
  // own chrome, and the clip plays in the app's own player.
  const viewer = $('#viewer');
  const vbody = $('#vbody');
  const vtitle = $('#vtitle');
  const vsub = $('#vsub');

  function closeViewer() {
    if (!viewer) return;
    viewer.hidden = true;
    // Emptied rather than hidden: a hidden video keeps playing, and a frame
    // keeps its page loaded.
    if (vbody) vbody.innerHTML = '';
  }

  function openViewer(take, kind) {
    if (!viewer || !vbody) return;
    const q = '?token=' + encodeURIComponent(token);
    const base = '/out/' + encodeURIComponent(take.name) + '/';
    vbody.innerHTML = '';
    if (kind === 'clip') {
      const v = document.createElement('video');
      v.src = base + 'clip.mp4' + q;
      v.controls = true;
      v.autoplay = true;
      v.playsInline = true;
      vbody.appendChild(v);
      vtitle.textContent = tr('theClip');
    } else {
      const f = document.createElement('iframe');
      // The guide follows the app's theme while it is inside the app; opened on
      // its own it stays a light document, which is what it is when shared.
      f.src = base + (kind === 'guide' ? 'guide.html' + q + '&theme=dark' : 'demo.html' + q);
      f.title = kind;
      vbody.appendChild(f);
      vtitle.textContent = tr(kind === 'guide' ? 'theGuide' : 'theWalk');
    }
    if (vsub) vsub.textContent = take.name;
    viewer.hidden = false;
  }

  const vclose = $('#vclose');
  if (vclose) vclose.onclick = closeViewer;
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') closeViewer();
  });

  function chips(take) {
    const map = {clip: '.chip:nth-child(1)', guide: '.chip:nth-child(2)', demo: '.chip:nth-child(3)'};
    for (const k of Object.keys(map)) {
      const el = $(map[k]);
      if (!el) continue;
      if (take[k]) {
        el.onclick = () => openViewer(take, k);
        el.style.opacity = '1';
      } else {
        el.onclick = null;
        el.style.opacity = '.45';
        el.title = 'not built for this take';
      }
    }
    const play = $('.play');
    if (play) {
      play.style.cursor = take.clip ? 'pointer' : 'default';
      play.onclick = take.clip ? () => openViewer(take, 'clip') : null;
    }
  }

  function renderTake(take, detail) {
    setText('takeTitle', take.name);
    const secs = (take.seconds || 0).toFixed(1);
    setText('takeMeta', `${take.steps} steps · ${secs} s capture · ${take.width}×${take.height}`);
    chips(take);

    const steps = (detail && detail.steps) || [];
    const list = $('.steps');
    if (list && steps.length) {
      list.innerHTML = steps.map((s) => `
        <li><span class="n">${s.n}</span><div><span>${esc(s.title)}</span>${
          s.detail ? `<small>${esc(s.detail)}</small>` : ''}</div></li>`).join('');
    }
    const img = $('.thumb img');
    if (img && steps.length) {
      img.src = '/out/' + encodeURIComponent(take.name) + '/guide/' + steps[0].image + '?token=' + encodeURIComponent(token);
    } else if (img) {
      img.removeAttribute('src');
    }
    const badge = $('.badge');
    if (badge) badge.textContent = take.clip && take.guide && take.demo ? 'ready' : 'incomplete';
  }

  async function refresh() {
    const {takes} = await call('/api/takes');
    if (!takes || !takes.length) {
      setText('takeTitle', tr('noTakes'));
      setText('takeMeta', tr('noTakesSub'));
      return null;
    }
    // The newest take is the one the person just made. The engine sorts by
    // time already; this keeps it honest if that ever changes.
    const newest = takes.slice().sort((a, b) => (b.modified || 0) - (a.modified || 0))[0];
    const detail = await call('/api/take/' + encodeURIComponent(newest.name));
    renderTake(newest, detail);
    return newest;
  }

  // ---- recording -------------------------------------------------------
  let rec = null;
  let timer = null;

  function setRecording(on, seconds) {
    if (!rec) return;
    const label = rec.querySelector('[data-s="record"]');
    if (on) {
      rec.style.background = '#dc2626';
      if (label) label.textContent = 'Stop ' + (seconds || 0) + 's';
    } else {
      rec.style.background = '';
      if (label) label.textContent = 'Record';
    }
  }

  // The engine builds as soon as a recording ends, whoever ended it. The window
  // waits for that build the same way whether the Stop button stopped it or the
  // stop key did while the window was out of the way: there is one build and one
  // place that starts it, so the two cannot disagree.
  async function waitForBuild() {
    setText('takeMeta', tr('building'));
    for (let i = 0; i < 240; i++) {
      await new Promise((r) => setTimeout(r, 1000));
      let st;
      try {
        st = await call('/api/status');
      } catch (e) {
        continue;
      }
      if (st.building) continue;
      if (st.error) { setText('takeMeta', st.error); return; }
      if (st.stage === 'done') { await refresh(); return; }
    }
  }

  async function pollWhileRecording() {
    try {
      const s = await call('/api/status');
      if (s.recording) {
        setRecording(true, Math.round(s.seconds || 0));
        return;
      }
      setRecording(false);
      clearInterval(timer);
      timer = null;
      // Stopped from somewhere other than this button: the stop key, because
      // the window is out of the way while a task is recorded.
      await waitForBuild();
    } catch (e) {
      console.warn(e.message);
    }
  }

  // A minimised window's timers are slowed to a crawl by the browser engine, so
  // the moment it is back is the moment to ask what happened, rather than wait
  // for the next tick of a timer that may be a minute away.
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && timer) pollWhileRecording();
  });

  // Tell the app where the Record button is, in the page's own pixels. A
  // person's click lands on the glass at a screen coordinate, so the app needs
  // this to put one there; the page is the only thing that knows where its
  // controls ended up, and the button moves when its label grows.
  function reportRect() {
    const el = document.querySelector('.rec');
    if (!el) return;
    const b = el.getBoundingClientRect();
    fetch('/api/uipos?token=' + encodeURIComponent(token), {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({x: b.x, y: b.y, w: b.width, h: b.height}),
    }).catch(() => {});
  }
  window.addEventListener('resize', reportRect);

  // Wiring happens when the document is ready, not when this file happens to be
  // parsed. If the script ever runs before the button exists, binding at parse
  // time leaves the button dead and the page silent, which looks exactly like a
  // click that missed.
  let wired = false;
  function start() {
    if (wired) return;
    rec = document.querySelector('.rec');
    reportRect();
    setInterval(reportRect, 1000);
    if (!rec) {
      // Not a failure yet: the call below runs again when the document is
      // ready. Say so, so a page that never wires is visible in the log.
      mark('no-button:' + document.readyState);
      reportProblem('wire', 'no Record button yet, readyState=' + document.readyState);
      return;
    }
    wired = true;
    rec.onclick = async () => {
      try {
        const s = await call('/api/status');
        if (s.recording) {
          setText('takeMeta', tr('finishing'));
          await call('/api/session/stop', 'POST');
          setRecording(false);
          clearInterval(timer);
          timer = null;
          await waitForBuild();
          return;
        }
        await call('/api/session/start', 'POST');
        setRecording(true, 0);
        timer = setInterval(pollWhileRecording, 1000);
      } catch (e) {
        setText('takeMeta', e.message);
        reportProblem('record button', e);
        setRecording(false);
        if (timer) { clearInterval(timer); timer = null; }
      }
    };
    mark('wired:' + typeof rec.onclick);
    reportProblem('wire', 'wired, readyState=' + document.readyState + ', onclick=' + typeof rec.onclick);
  }

  // Wire now, and again when the document is ready. Waiting only for an event
  // that may already have fired is how a page ends up complete and dead; doing
  // both costs nothing because start() only ever wires once.
  start();
  document.addEventListener('DOMContentLoaded', start);

  // Which build this is. Read from the engine rather than written into the
  // page, so the window cannot claim a version the binary is not.
  async function about() {
    try {
      const r = await fetch('/api/about?token=' + encodeURIComponent(token));
      if (!r.ok) return;
      const a = await r.json();
      window.__ocVersion = a.version;
      const el = document.getElementById('ver');
      if (el && a.version) el.textContent = (a.name || 'Onceover') + ' ' + a.version;
      // Said out loud as well as shown: the page check compares this with the
      // version the engine reports, so a window that shows a stale number is a
      // red job rather than a surprise.
      reportProblem('about', 'version ' + a.version);
    } catch (e) {
      console.warn('no version from the engine:', e.message);
    }
  }
  about();

  refresh().catch((e) => console.warn('engine not reachable:', e.message));
})();
