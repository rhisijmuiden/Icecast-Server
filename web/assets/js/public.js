/* Listener page: theme, language, player and live titles. The page also works without it. */
(() => {
  'use strict';
  const NL = {
    'Live now': 'Nu live', 'Listen now': 'Luister nu', 'Stop': 'Stop', 'All streams': 'Alle streams',
    'listeners': 'luisteraars', 'listener': 'luisteraar', 'Server': 'Server', 'Administration': 'Beheer',
    'Nothing is playing right now': 'Er speelt nu niets', 'Streams appear here as soon as a source connects.': 'Zodra een bron verbinding maakt, verschijnt de stream hier.',
    'Dark': 'Donker', 'Light': 'Licht', 'Could not play this stream. Try the direct link.': 'Deze stream speelt niet af. Probeer de directe link.',
    'Play': 'Afspelen', 'Recently played': 'Laatst gedraaid', 'Direct': 'Direct', 'Server information': 'Serverinformatie', 'Location': 'Locatie', 'Contact': 'Contact', 'Host': 'Host', 'Version': 'Versie'
  };
  const root = document.documentElement;
  const store = {
    get(k) { try { return localStorage.getItem(k); } catch { return null; } },
    set(k, v) { try { localStorage.setItem(k, v); } catch { /* private mode */ } }
  };
  const dark = matchMedia('(prefers-color-scheme: dark)');
  let lang = store.get('icecast-lang') || 'en';
  const t = s => (lang === 'nl' && NL[s]) || s;
  const theme = () => store.get('icecast-theme') || (dark.matches ? 'dark' : 'light');
  root.dataset.theme = theme();

  addEventListener('DOMContentLoaded', () => {
    const $$ = q => [...document.querySelectorAll(q)];
    const bLang = document.getElementById('lang'), bTheme = document.getElementById('theme');
    function times() {
      const f = new Intl.DateTimeFormat(lang === 'nl' ? 'nl-NL' : 'en-GB', { hour: '2-digit', minute: '2-digit' });
      $$('time[data-at]').forEach(e => { e.textContent = Number(e.dataset.at) ? f.format(e.dataset.at * 1000) : ''; });
    }
    function apply() {
      root.lang = lang;
      root.dataset.theme = theme();
      $$('[data-t]').forEach(e => { e.textContent = t(e.dataset.t); });
      $$('[data-label]').forEach(e => { e.setAttribute('aria-label', t('Play') + ' ' + e.dataset.label); });
      times();
      if (bLang) { bLang.hidden = false; bLang.textContent = lang === 'nl' ? 'English' : 'Nederlands'; }
      if (bTheme) { bTheme.hidden = false; bTheme.textContent = t(theme() === 'dark' ? 'Light' : 'Dark'); }
    }
    bLang?.addEventListener('click', () => { lang = lang === 'nl' ? 'en' : 'nl'; store.set('icecast-lang', lang); apply(); });
    bTheme?.addEventListener('click', () => { store.set('icecast-theme', theme() === 'dark' ? 'light' : 'dark'); apply(); });
    dark.addEventListener('change', apply);
    apply();

    /* One player for the page. Removing src on stop closes the connection, so nobody counts as a listener after stopping. */
    const audio = new Audio();
    let current = null, line = new AbortController();
    /* Loaded ahead, because the sound has to start straight from the click. */
    let playLive = (a, url) => { a.src = url; return a.play(); };
    import('./live-audio.js').then(m => { playLive = m.playLive; }, () => { /* the plain way works too */ });
    const msg = document.getElementById('message');
    function show() {
      $$('[data-mount]').forEach(e => {
        const on = e.dataset.mount === current;
        e.classList.toggle('playing', on);
        const label = e.querySelector('[data-t="Listen now"],[data-t="Stop"]');
        if (label) { label.dataset.t = on ? 'Stop' : 'Listen now'; label.textContent = t(label.dataset.t); }
      });
    }
    function stop() { current = null; line.abort(); audio.pause(); audio.removeAttribute('src'); audio.load(); show(); }
    // Paused from outside, such as a media key: a live stream has nothing to resume.
    audio.addEventListener('pause', () => { if (current && audio.paused && !audio.ended && audio.hasAttribute('src')) stop(); });
    function play(mount) {
      if (current === mount) return stop();
      current = mount; msg.hidden = true; show();
      line.abort(); line = new AbortController();
      playLive(audio, mount, line.signal).catch(e => {
        if (current !== mount || e.name === 'AbortError') return;
        stop(); msg.dataset.t = 'Could not play this stream. Try the direct link.'; msg.textContent = t(msg.dataset.t); msg.hidden = false;
      });
    }
    $$('[data-play]').forEach(e => e.addEventListener('click', ev => { ev.preventDefault(); play(e.closest('[data-mount]').dataset.mount); }));

    if (!document.querySelector('[data-streams]')) return;
    const known = $$('.stream').map(e => e.dataset.mount).sort().join();
    function recent(box, tracks) {
      const key = JSON.stringify(tracks);
      if (!box || box.key === key) return;
      box.key = key;
      box.hidden = !tracks.length;
      box.querySelector('ol').replaceChildren(...tracks.map(x => {
        const li = document.createElement('li'), at = document.createElement('time'), name = document.createElement('span');
        at.dataset.at = x.at; name.textContent = x.title; li.append(at, name);
        return li;
      }));
      times();
    }
    async function refresh() {
      if (document.hidden) return;
      try {
        const data = await (await fetch('/admin/publicstats.json', { cache: 'no-store' })).json();
        const src = data[1]?.source || {};
        const live = Object.keys(src).filter(m => src[m].listeners !== undefined).sort().join();
        if (live !== known && !current) return location.reload();
        for (const [mount, s] of Object.entries(src)) {
          /* Oldest first, so the last one is playing now. */
          const tracks = (s.playlist?.playlist?.track || []).map(x => ({ title: x.title ? [x.creator, x.title].filter(Boolean).join(', ') : '', at: x.started || 0 }));
          const title = tracks.pop()?.title ?? s['display-title'] ?? '';
          const past = tracks.filter(x => x.title).reverse();
          $$('[data-mount]').filter(e => e.dataset.mount === mount).forEach(e => {
            const a = e.querySelector('[data-title]'), n = e.querySelector('[data-listeners]'), w = e.querySelector('[data-word]');
            if (a) a.textContent = title;
            recent(e.querySelector('[data-recent]'), past);
            if (n) n.textContent = s.listeners ?? 0;
            if (w) { w.dataset.t = s.listeners === 1 ? 'listener' : 'listeners'; w.textContent = t(w.dataset.t); }
          });
        }
      } catch { /* server restarting: try again next time */ }
    }
    setInterval(refresh, 10000);
  });
})();
