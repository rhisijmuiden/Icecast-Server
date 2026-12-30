/* Listener page: theme, language, player and live titles. The page also works without it. */
(() => {
  'use strict';
  const NL = {
    'Live now': 'Nu live', 'Listen now': 'Luister nu', 'Stop': 'Stop', 'All streams': 'Alle streams',
    'listeners': 'luisteraars', 'listener': 'luisteraar', 'Server': 'Server', 'Administration': 'Beheer',
    'Nothing is playing right now': 'Er speelt nu niets', 'Streams appear here as soon as a source connects.': 'Zodra een bron verbinding maakt, verschijnt de stream hier.',
    'Dark': 'Donker', 'Light': 'Licht', 'Could not play this stream. Try the direct link.': 'Deze stream speelt niet af. Probeer de directe link.',
    'Play': 'Afspelen', 'Direct': 'Direct', 'Server information': 'Serverinformatie', 'Location': 'Locatie', 'Contact': 'Contact', 'Host': 'Host', 'Version': 'Versie'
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
    function apply() {
      root.lang = lang;
      root.dataset.theme = theme();
      $$('[data-t]').forEach(e => { e.textContent = t(e.dataset.t); });
      $$('[data-label]').forEach(e => { e.setAttribute('aria-label', t('Play') + ' ' + e.dataset.label); });
      if (bLang) { bLang.hidden = false; bLang.textContent = lang === 'nl' ? 'English' : 'Nederlands'; }
      if (bTheme) { bTheme.hidden = false; bTheme.textContent = t(theme() === 'dark' ? 'Light' : 'Dark'); }
    }
    bLang?.addEventListener('click', () => { lang = lang === 'nl' ? 'en' : 'nl'; store.set('icecast-lang', lang); apply(); });
    bTheme?.addEventListener('click', () => { store.set('icecast-theme', theme() === 'dark' ? 'light' : 'dark'); apply(); });
    dark.addEventListener('change', apply);
    apply();

    /* One player for the page. Removing src on stop closes the connection, so nobody counts as a listener after stopping. */
    const audio = new Audio();
    let current = null;
    const msg = document.getElementById('message');
    function show() {
      $$('[data-mount]').forEach(e => {
        const on = e.dataset.mount === current;
        e.classList.toggle('playing', on);
        const label = e.querySelector('[data-t="Listen now"],[data-t="Stop"]');
        if (label) { label.dataset.t = on ? 'Stop' : 'Listen now'; label.textContent = t(label.dataset.t); }
      });
    }
    function stop() { current = null; audio.pause(); audio.removeAttribute('src'); audio.load(); show(); }
    function play(mount) {
      if (current === mount) return stop();
      current = mount; msg.hidden = true; audio.src = mount; show();
      audio.play().catch(e => {
        if (current !== mount || e.name === 'AbortError') return;
        stop(); msg.dataset.t = 'Could not play this stream. Try the direct link.'; msg.textContent = t(msg.dataset.t); msg.hidden = false;
      });
    }
    $$('[data-play]').forEach(e => e.addEventListener('click', ev => { ev.preventDefault(); play(e.closest('[data-mount]').dataset.mount); }));

    if (!document.querySelector('[data-streams]')) return;
    const known = $$('.stream').map(e => e.dataset.mount).sort().join();
    async function refresh() {
      if (document.hidden) return;
      try {
        const data = await (await fetch('/admin/publicstats.json', { cache: 'no-store' })).json();
        const src = data[1]?.source || {};
        const live = Object.keys(src).filter(m => src[m].listeners !== undefined).sort().join();
        if (live !== known && !current) return location.reload();
        for (const [mount, s] of Object.entries(src)) {
          const track = s.playlist?.playlist?.track?.[0] || {};
          const title = [track.creator, track.title].filter(Boolean).join(', ');
          $$('[data-mount]').filter(e => e.dataset.mount === mount).forEach(e => {
            const a = e.querySelector('[data-title]'), n = e.querySelector('[data-listeners]'), w = e.querySelector('[data-word]');
            if (a) a.textContent = title;
            if (n) n.textContent = s.listeners ?? 0;
            if (w) { w.dataset.t = s.listeners === 1 ? 'listener' : 'listeners'; w.textContent = t(w.dataset.t); }
          });
        }
      } catch { /* server restarting: try again next time */ }
    }
    setInterval(refresh, 10000);
  });
})();
