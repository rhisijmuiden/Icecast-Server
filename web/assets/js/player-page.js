/* player.html: reads the options from the address and keeps the title up to date. */
import { createPlayer } from './player.js';

const opt = new URLSearchParams(location.search), mount = '/' + (opt.get('mount') || '').replace(/^\/+/, '');
const dark = matchMedia('(prefers-color-scheme: dark)'), wanted = opt.get('theme');
const theme = wanted === 'auto' ? (dark.matches ? 'dark' : 'light') : wanted === 'dark' ? 'dark' : 'light';
const own = path => new URL('.' + path, location.href);          // always this server, also behind a proxy in a subfolder
const name = opt.get('name') || mount.slice(1);
document.documentElement.dataset.theme = theme;
document.documentElement.lang = opt.get('lang') === 'nl' ? 'nl' : 'en';
document.title = name;

/** Name and title of this mount; null when it is off air or hidden from the public list. */
async function look() {
  const res = await fetch(own('/admin/publicstats'), { cache: 'no-store', credentials: 'omit' });
  if (!res.ok) throw new Error(res.status);
  const doc = new DOMParser().parseFromString(await res.text(), 'text/xml');
  const source = [...doc.querySelectorAll('icestats > source')].find(s => s.getAttribute('mount') === mount);
  if (!source?.querySelector(':scope > listeners')) return null;
  const text = tag => source.querySelector(':scope > ' + tag)?.textContent.trim() || '';
  const called = text('server_name');
  return { name: /^(Unspecified name|no name)$/i.test(called) ? '' : called, title: text('display-title') };
}

let timer = 0;
const player = createPlayer(document.getElementById('player'), {
  name, theme, lang: document.documentElement.lang, layout: opt.get('layout'), color: '#' + (opt.get('color') || ''), logos: 'assets/img/',
  src: () => own(mount.split('/').map(encodeURIComponent).join('/')) + '?_=' + Date.now(),
  onAir: async () => await look() !== null,
  // Only somebody who listens keeps asking: a website with many visitors must not fill the server.
  onState: state => { clearInterval(timer); if (state === 'playing') { refresh(); timer = setInterval(refresh, 15000); } },
});
async function refresh() {
  try { const now = await look(); if (now) player.update(now); } catch { /* the next round tries again */ }
}
refresh();
