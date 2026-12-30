// App shell: menu, top bar, banners, hash routing, session.
import { h, icon, clear, text } from './dom.js';
import { t, getLang, setLang, LANGS } from './i18n.js';
import { get, post, hooks } from './api.js';
import { local, session as tab } from './store.js';
import { pill, btn, note, confirm, busy, toast, errorText, empty } from './ui.js';
import { player, playerBar } from './player.js';
import { login } from './screens/login.js';

const SCREENS = ['overview', 'stats', 'mounts', 'relays', 'website', 'passwords', 'mail', 'settings', 'logs', 'info'];
const ALIAS = { mount: 'overview' };          // detail screens and the menu item they belong to
const root = document.getElementById('app');

export const app = {
  session: null,
  /** Whether a saved change waits for a restart; null until fresh data came in. The panel server remembers it. */
  restartNeeded: null,
  needRestart() { app.restartNeeded = true; drawBars(); },
  /** Fresh overview data. */
  seen(overview) {
    app.online = overview.online;
    app.restartNeeded = !!overview.restartRequired;
    if (overview.online) app.serverStart = overview.serverStart;
    player.sync(overview.mounts || []);
    drawBars();
  },
  async refreshSession() { app.session = await get('/session'); drawBars(); },
  go(path) { location.hash = '#/' + path; },
  online: true,
  redraw: () => show(),
  redrawAll: () => draw(),
};

/* ---------- theme and language ---------- */
const theme = () => document.documentElement.dataset.theme;
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', e => {
  if (!local.get('theme')) { document.documentElement.dataset.theme = e.matches ? 'dark' : 'light'; draw(); }
});
export function toggles() {
  const other = getLang() === 'en' ? 'nl' : 'en';
  return [
    pill(LANGS[other], () => { setLang(other); draw('lang'); }, { lang: other, 'data-focus': 'lang' }),
    pill(t(theme() === 'dark' ? 'theme.light' : 'theme.dark'), () => {
      const next = theme() === 'dark' ? 'light' : 'dark';
      document.documentElement.dataset.theme = next;
      local.set('theme', next);
      draw('theme');
    }, { 'data-focus': 'theme' }),
  ];
}
export const poweredBy = () => h('footer', null, h('span', { class: 'pw' }, 'Powered by',
  h('img', { class: 'on-light', src: 'assets/logo/rhis-logo.svg', alt: 'RHIS', width: 56, height: 20 }),
  h('img', { class: 'on-dark', src: 'assets/logo/rhis-logo-wit.svg', alt: 'RHIS', width: 56, height: 20 })));
export const brand = () => h('div', { class: 'logo' }, h('img', { src: 'assets/logo/mark.svg', alt: '', width: 24, height: 24 }), 'Icecast');

/* ---------- shell ---------- */
let ui = null, current = null, lost = false, restarting = false;

function draw(focus) {
  document.documentElement.lang = getLang();
  if (!app.session) { stopScreen(); ui = null; clear(root, login(app)); } else { shell(); show(false); }
  if (focus) root.querySelector(`[data-focus=${focus}]`)?.focus();
}

function shell() {
  ui?.bar.dispose();
  const items = SCREENS.map(name => h('a', { href: `#/${name}`, 'data-v': name }, icon(name), t('nav.' + name)));
  items.splice(-1, 0, h('span', { class: 'sp' }));
  const closeMenu = back => { nav.classList.remove('open'); veil.hidden = true; menu.setAttribute('aria-expanded', 'false'); main.inert = false; if (back) menu.focus(); };
  const menu = h('button', { type: 'button', class: 'iconbtn menu', 'aria-label': t('menu.open'), 'aria-expanded': 'false', 'aria-controls': 'nav', onclick: () => {
    nav.classList.add('open'); veil.hidden = false; menu.setAttribute('aria-expanded', 'true'); main.inert = true;
    nav.querySelector('[aria-current]')?.focus();
  } }, icon('menu'));
  const veil = h('div', { class: 'veil', hidden: true, onclick: () => closeMenu(true) });
  const nav = h('nav', { class: 'side', id: 'nav', 'aria-label': t('menu'), onkeydown: e => { if (e.key === 'Escape' && nav.classList.contains('open')) closeMenu(true); } },
    brand(), h('button', { type: 'button', class: 'iconbtn shut', 'aria-label': t('menu.close'), onclick: () => closeMenu(true) }, icon('close')), items);
  const title = h('h1', { id: 'title', tabindex: -1 }), bars = h('div', { class: 'bars' }), view = h('div', { class: 'view' }), bar = playerBar();
  const signOut = pill(t('signout'), () => busy(signOut, async () => { await post('/logout').catch(() => {}); player.stop(); app.session = null; draw(); }));
  const main = h('main', { id: 'main' }, h('div', { class: 'top' }, title, h('div', { class: 'tools' }, toggles(), signOut)), bars, view, poweredBy(), bar);
  const skip = h('a', { class: 'skip', href: '#main', onclick: e => { e.preventDefault(); title.focus(); } }, t('skip'));
  clear(root, skip, h('div', { class: 'app' }, h('div', { class: 'mobilebar' }, brand(), menu), nav, veil, main));
  ui = { nav, title, bars, view, bar, closeMenu };
}

function drawBars() {
  if (!ui || !app.session) return;
  const page = route()[0], out = [];
  if (lost && !restarting) out.push(['lost', () => note('warn', t('bar.lost'))]);
  if (restarting) out.push(['restarting', () => note('info', t('bar.restarting'))]);
  else if (app.restartNeeded ?? app.session.restartRequired) out.push(['restart', () => { const b = note('warn', t('bar.restart')); b.append(btn(t('restart.now'), () => restart())); return b; }]);
  else if (!app.online && !lost) out.push(['down', () => { const b = note('bad', t('bar.down')); b.append(btn(t('restart.start'), () => restart(true))); return b; }]);
  if (app.session.setupNeeded) out.push(['setup', () => {
    const b = note('warn', h('b', null, t('setup.title')), h('div', null, t(page === 'passwords' ? 'setup.here' : 'setup.body')));
    if (page !== 'passwords') b.append(h('a', { class: 'btn', href: '#/passwords' }, t('setup.action')));
    return b;
  }]);
  const key = getLang() + page + out.map(o => o[0]);
  if (ui.bars.dataset.key === key) return;     // unchanged: leave focus and screen readers alone
  ui.bars.dataset.key = key;
  clear(ui.bars, out.map(o => o[1]()));
}

/** Restart Icecast, then wait until it answers again. */
export async function restart(direct) {
  const go = async () => { await post('/restart'); };
  if (direct) { try { await go(); } catch (e) { return toast(errorText(e), 'bad'); } } else if (!await confirm({ title: t('restart.title'), body: t('restart.body'), action: t('restart.now'), run: go })) return undefined;
  const began = Date.now(), old = app.serverStart;
  restarting = true;
  drawBars();
  while (Date.now() - began < 60000) {
    await new Promise(r => setTimeout(r, 1500));
    const o = await get('/overview', { quiet: true }).catch(() => null);
    if (o?.online && (o.serverStart !== old || (direct && Date.now() - began > 4000))) {
      restarting = false;
      app.seen(o);
      toast(t('restart.done'));
      return true;
    }
  }
  restarting = false;
  drawBars();
  return toast(t('restart.failed'), 'bad');
}

/* ---------- routing ---------- */
const route = () => {
  const [name, ...rest] = location.hash.replace(/^#\/?/, '').split('/');
  const safe = v => { try { return decodeURIComponent(v); } catch { return v; } };
  return [SCREENS.includes(name) || ALIAS[name] ? name : 'overview', ...rest.map(safe)];
};
function stopScreen() { current?.abort(); current = null; }

async function show(focus = true) {
  if (!ui) return;
  stopScreen();
  const ctl = current = new AbortController(), { signal } = ctl;
  const [name, ...args] = route();
  ui.closeMenu();
  ui.nav.querySelectorAll('[data-v]').forEach(a => a.dataset.v === (ALIAS[name] || name) ? a.setAttribute('aria-current', 'page') : a.removeAttribute('aria-current'));
  drawBars();
  const page = h('div', { class: 'page' });
  const ctx = {
    app, args, signal,
    title(value) { text(ui.title, value); document.title = value === 'Icecast' ? value : `${value} | Icecast`; },
    /** Repeat while this screen is open and the tab is visible. */
    every(ms, fn) {
      const id = setInterval(() => { if (!document.hidden) fn(); }, ms);
      const wake = () => { if (!document.hidden) fn(); };
      document.addEventListener('visibilitychange', wake, { signal });
      signal.addEventListener('abort', () => clearInterval(id));
    },
  };
  if (!ALIAS[name]) ctx.title(name === 'overview' ? app.session.host || 'Icecast' : t('nav.' + name));
  const slow = setTimeout(() => clear(ui.view, h('p', { class: 'loading', role: 'status' }, t('loading'))), 350);
  signal.addEventListener('abort', () => clearTimeout(slow));
  if (focus) { scrollTo(0, 0); ui.title.focus({ preventScroll: true }); }
  try {
    const mod = await import(`./screens/${name}.js`);
    await mod.default(page, ctx);
    if (signal.aborted) return;
    clearTimeout(slow);
    clear(ui.view, page);
  } catch (e) {
    clearTimeout(slow);
    if (signal.aborted || !ui) return;
    clear(ui.view, h('div', { class: 'sec' }, empty(t('load.failed'), errorText(e), pill(t('retry'), () => show()))));
  }
}
// A dialog belongs to the screen that opened it.
addEventListener('hashchange', () => { document.querySelectorAll('dialog[open]').forEach(d => d.close()); show(); });

/* ---------- update of the panel itself ---------- */
// The panel forgets its sessions when it restarts, so an update ends at the login
// screen. This note survives the reload: which version we came from, and when.
const UPDATE_MAX = 20 * 60000;
export const updating = {
  start(from) { tab.set('updating', { from, at: Date.now() }); },
  get from() { const u = tab.get('updating'); return u && Date.now() - u.at < UPDATE_MAX ? u.from : null; },
  stop() { tab.set('updating', null); },
};
/** After signing in again: say what became of the update. The info screen shows a failure, or waits on. */
app.settleUpdate = () => {
  const { from } = updating;
  if (!from || !app.session) return;
  if (app.session.version === from) { app.go('info'); return; }
  updating.stop();
  toast(t('update.done', { version: app.session.version }));
};

/* ---------- start ---------- */
hooks.unauthorized = () => {
  if (app.session && updating.from) { app.session = null; location.reload(); return; }   // the new version brings its own interface
  if (app.session) { app.session = null; player.stop(); document.querySelectorAll('dialog[open]').forEach(d => d.close()); app.expired = true; draw(); }
};
hooks.reachable = ok => { if (lost === ok) { lost = !ok; drawBars(); } };
app.start = async () => {
  try { app.session = await get('/session'); } catch (e) {
    if (e.status !== 401) { clear(root, h('div', { class: 'sec' }, empty(t('load.failed'), errorText(e), pill(t('retry'), () => app.start())))); return; }
    app.session = null;
  }
  draw();
  app.settleUpdate();
  if (app.session) get('/overview').then(app.seen).catch(() => {});
};
app.start();
