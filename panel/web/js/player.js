// One audio player for the whole panel; the bar lives outside the screens, so
// changing screens does not stop the sound.
import { h, text, solid, STOP } from './dom.js';
import { t } from './i18n.js';
import { link, q } from './api.js';
import { local } from './store.js';
import { playLive } from './live-audio.js';

const audio = new Audio();
audio.preload = 'none';
audio.volume = local.get('volume') ?? 0.8;
const subs = new Set();
let mount = null, status = 'idle', line = new AbortController();

const emit = () => subs.forEach(fn => fn());
const set = next => { status = next; emit(); };
audio.addEventListener('playing', () => mount && set('playing'));
audio.addEventListener('waiting', () => mount && status !== 'error' && set('loading'));
audio.addEventListener('ended', () => mount && set('ended'));
audio.addEventListener('error', () => mount && set('error'));
// Paused from outside, such as a media key: a live stream has nothing to resume.
audio.addEventListener('pause', () => { if (mount && audio.paused && !audio.ended && audio.hasAttribute('src')) player.stop(); });

export const player = {
  get path() { return mount?.path ?? null; },
  get status() { return status; },
  on(fn) { subs.add(fn); return () => subs.delete(fn); },
  play(m) {
    mount = { path: m.path, name: m.name, title: m.title };
    status = 'loading';
    // A fresh query string prevents the browser from replaying old, buffered audio.
    // Through the panel itself: browsers block http audio on a https page.
    line.abort();
    line = new AbortController();
    playLive(audio, link('/listen?mount=' + q(m.path)) + '&_=' + Date.now(), line.signal).catch(e => { if (e.name !== 'AbortError' && mount?.path === m.path) { line.abort(); set('error'); } });
    emit();
  },
  stop() {
    mount = null;
    line.abort();
    audio.pause();
    audio.removeAttribute('src');   // closes the connection, so you do not count as a listener
    audio.load();
    set('idle');
  },
  /** Fresh mount data: keeps the title in the bar up to date. */
  sync(mounts) {
    const m = mount && mounts.find(x => x.path === mount.path);
    if (m && (m.title !== mount.title || m.name !== mount.name)) { mount.title = m.title; mount.name = m.name; emit(); }
  },
};

export function playerBar() {
  const name = h('b', { class: 'trunc' }), info = h('span', { class: 'trunc' });
  const stopButton = h('button', { type: 'button', class: 'play', onclick: () => player.stop() }, solid(STOP));
  const volume = h('input', { type: 'range', min: 0, max: 1, step: 0.05, value: audio.volume, 'aria-label': t('player.volume'), oninput: () => { audio.volume = volume.value; local.set('volume', audio.volume); } });
  const el = h('div', { class: 'player', role: 'region', 'aria-label': t('player.label'), hidden: true },
    stopButton, h('div', { class: 'what', 'aria-live': 'polite' }, name, info), h('label', { class: 'vol' }, h('span', null, t('player.volume')), volume));
  const draw = () => {
    el.hidden = !mount;
    if (!mount) return;
    stopButton.setAttribute('aria-label', t('player.stop_name', { name: mount.name || mount.path }));
    text(name, mount.name || mount.path);
    text(info, status === 'playing' ? mount.title || t('player.playing') : t('player.' + status));
    el.classList.toggle('bad', status === 'error');
  };
  el.dispose = player.on(draw);
  draw();
  return el;
}
