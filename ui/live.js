// Wires the window to the engine. The page also opens straight from disk, in
// which case there is no engine to ask and the demo take in the markup stays
// on screen; nothing here invents a take that is not on disk.
(() => {
  const token = new URLSearchParams(location.search).get('token');
  if (!token) return; // opened as a file: the static demo stands

  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));

  async function get(path) {
    const r = await fetch(path + (path.includes('?') ? '&' : '?') + 'token=' + encodeURIComponent(token));
    if (!r.ok) throw new Error(path + ': ' + r.status);
    return r.json();
  }

  function setText(key, text) {
    const el = document.querySelector(`[data-s="${key}"]`);
    if (el) el.textContent = text;
  }

  function chips(take) {
    const base = '/out/' + encodeURIComponent(take.name) + '/';
    const q = '?token=' + encodeURIComponent(token);
    const map = {clip: '.chip:nth-child(1)', guide: '.chip:nth-child(2)', demo: '.chip:nth-child(3)'};
    const file = {clip: 'clip.mp4', guide: 'guide.html', demo: 'demo.html'};
    for (const k of Object.keys(map)) {
      const el = $(map[k]);
      if (!el) continue;
      if (take[k]) {
        el.onclick = () => window.open(base + file[k] + q, '_blank');
        el.style.opacity = '1';
      } else {
        el.onclick = null;
        el.style.opacity = '.45';
        el.title = 'not built for this take';
      }
    }
  }

  function renderTake(list, detail) {
    const take = list[0];
    const t = detail.take;
    setText('takeTitle', take.name);
    const secs = (take.seconds || 0).toFixed(1);
    setText('takeMeta', `${take.steps} steps · ${secs} s capture · ${take.width}×${take.height}`);
    chips(take);

    const steps = detail.steps || [];
    const list_el = $('.steps');
    if (list_el && steps.length) {
      list_el.innerHTML = steps.map((s) => `
        <li><span class="n">${s.n}</span><div><span>${esc(s.title)}</span>${
          s.detail ? `<small>${esc(s.detail)}</small>` : ''}</div></li>`).join('');
    }

    // The thumbnail is the first step's screenshot when there is one.
    if (steps.length) {
      const img = $('.thumb img');
      if (img) img.src = '/out/' + encodeURIComponent(take.name) + '/guide/' + steps[0].image + '?token=' + encodeURIComponent(token);
    }
    // A take that exists is not the same as a take that is finished.
    const badge = $('.badge');
    if (badge) badge.textContent = take.clip && take.guide && take.demo ? 'ready' : 'incomplete';
  }

  (async () => {
    try {
      const {takes} = await get('/api/takes');
      if (!takes || !takes.length) {
        setText('takeTitle', 'No takes yet');
        setText('takeMeta', 'Record one to get the clip, the guide and the walkthrough.');
        return;
      }
      const detail = await get('/api/take/' + encodeURIComponent(takes[0].name));
      renderTake(takes, detail);
    } catch (e) {
      console.warn('engine not reachable:', e.message);
    }
  })();
})();
