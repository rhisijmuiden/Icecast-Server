// A player for the user's own website: choose the looks, see it work, copy the code.
import { h, text, clear } from '../dom.js';
import { t, getLang, LANGS } from '../i18n.js';
import { get, link, q } from '../api.js';
import { local } from '../store.js';
import { plink, field, section, empty, note, copy, btn } from '../ui.js';
import { player } from '../player.js';
import { createPlayer } from '../website-player.js';

const DEFAULT = new Set(['bar', 'light', 'en']);            // what player.html does without being told
const SIZE = { bar: [480, 88], card: [360, 260] };
const LOCAL = /^(localhost|.*\.(local|lan|home|internal)|127\..*|10\..*|192\.168\..*|169\.254\..*|172\.(1[6-9]|2\d|3[01])\..*|\[(::1|f[cde].*)\]|[^.:]+)$/i;
const attr = s => s.replace(/\s+/g, ' ').replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);

/** The button colour of the house style in this theme. */
function standardColor(theme) {
  const probe = h('i', { 'data-theme': theme, hidden: true });
  document.body.append(probe);
  const value = getComputedStyle(probe).getPropertyValue('--melt').trim();
  probe.remove();
  return value;
}
/** Where visitors reach Icecast: the host name of the settings, unless that only works on the server itself. */
function guess(overview, settings) {
  const url = new URL(overview.publicUrl), name = settings?.hostname;
  if (name && !LOCAL.test(name)) url.hostname = name;
  return url.href;
}
/** A web address that ends with a slash, or null. */
function parse(value) {
  try {
    const url = new URL(value.trim());
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) return null;
    url.search = url.hash = '';
    if (!url.pathname.endsWith('/')) url.pathname += '/';
    return url;
  } catch { return null; }
}

export default async function website(root, { app, args, signal, every }) {
  const [first, settings] = await Promise.all([get('/overview', { signal }), get('/settings', { signal }).catch(() => null)]);
  app.seen(first);
  let mounts = first.mounts;
  if (!mounts.length) { root.append(h('div', { class: 'sec' }, empty(t('website.none_title'), t('website.none_body'), plink(t('mounts.add'), '#/mounts/new')))); return; }

  const standard = guess(first, settings);
  const look = { layout: 'bar', theme: 'light', lang: getLang(), color: '', base: '', ...local.get('website') };
  let path = (mounts.find(m => m.path === args[0]) || mounts.find(m => m.live) || mounts[0]).path;
  const mount = () => mounts.find(m => m.path === path) || { path, name: path };
  const save = () => { local.set('website', look); draw(); };

  const stream = field({ name: 'stream', label: t('website.stream'), value: path, options: mounts.map(m => [m.path, m.name && m.name !== m.path ? `${m.name} (${m.path})` : m.path]), onchange: () => { path = stream.input.value; draw(); } });
  const choice = (key, options, help) => h('fieldset', { class: 'group' }, h('legend', null, t('website.' + key)), h('div', { class: 'seg' }, options.map(([value, label]) => h('label', null,
    h('input', { type: 'radio', name: key, value, checked: look[key] === value, onchange: () => { look[key] = value; save(); } }), h('span', null, label)))), help && h('small', null, help));
  const color = field({ name: 'color', label: t('website.color'), type: 'color', value: look.color || '#000000', oninput: () => { look.color = color.input.value; save(); },
    action: h('button', { type: 'button', class: 'linkbtn', onclick: () => { look.color = ''; save(); } }, t('website.color_reset')) });
  const base = field({ name: 'base', label: t('website.base'), hint: t('website.base_hint'), type: 'url', value: look.base || standard, onchange: () => {
    const url = parse(base.input.value);
    if (!url) { base.error(t('invalid.base')); return; }
    base.input.value = url.href;
    look.base = url.href === standard ? '' : url.href;
    save();
  } });

  const stage = h('div'), hint = h('p', { class: 'help' }), warnings = h('div', { class: 'stage', 'aria-live': 'polite' });
  const code = h('textarea', { class: 'code', readonly: true, rows: 5, spellcheck: 'false', 'aria-label': t('website.code'), onfocus: () => code.select() });
  const open = plink(t('website.open'), '#', { target: '_blank', rel: 'noopener' });
  let live = null, shown = '';

  function draw() {
    const m = mount(), name = m.name || m.path, url = parse(look.base || standard);
    const page = new URL('player.html', url), [width, height] = SIZE[look.layout] || SIZE.bar;
    page.searchParams.set('mount', m.path);
    page.searchParams.set('name', name);
    for (const [k, v] of Object.entries({ layout: look.layout, theme: look.theme, lang: look.lang, color: look.color.slice(1) })) if (v && !DEFAULT.has(v)) page.searchParams.set(k, v);
    // The name comes from the program that sends the stream, so it is escaped like any stranger's text.
    code.value = `<iframe src="${attr(page.href)}" title="${attr(name)}" width="100%" height="${height}" style="border:0;border-radius:12px;max-width:${width}px" loading="lazy"></iframe>`;
    open.setAttribute('href', page.href);
    text(hint, t(m.live ? 'website.preview_help' : 'website.preview_off'));
    const warn = [LOCAL.test(url.hostname) && 'local', url.protocol === 'http:' && 'http'].filter(Boolean);
    if (warnings.dataset.key !== String(warn)) { warnings.dataset.key = String(warn); clear(warnings, warn.map(w => note('warn', t('website.' + w)))); }

    const key = JSON.stringify([m.path, look]);
    if (key !== shown) {
      shown = key;
      live?.stop();
      const box = h('div');
      clear(stage, box);
      const theme = look.theme === 'auto' ? (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light') : look.theme;
      live = createPlayer(box, {
        ...look, name, theme, logos: 'assets/logo/',
        src: () => link('/listen?mount=' + q(m.path)) + '&_=' + Date.now(),
        onAir: async () => mount().live,
        onState: state => { if (state === 'loading') player.stop(); },
      });
    }
    if (!look.color) color.input.value = standardColor(stage.firstChild.dataset.theme);
    live.update({ name, title: m.title });
  }
  signal.addEventListener('abort', () => live?.stop());

  root.append(
    h('p', { class: 'lead' }, t('website.lead')),
    h('div', { class: 'webgrid' },
      h('div', { class: 'card' }, stream,
        choice('layout', ['bar', 'card'].map(v => [v, t('website.layout_' + v)])),
        choice('theme', ['light', 'dark', 'auto'].map(v => [v, t('website.theme_' + v)]), t('website.theme_help')),
        choice('lang', Object.entries(LANGS)), color, base),
      h('div', { class: 'stage' }, h('h2', null, t('website.preview')), stage, hint, warnings)),
    section(t('website.code'), open, h('p', { class: 'help' }, t('website.code_help')), code, h('div', { class: 'actions' }, btn(t('copy'), () => copy(code.value)))));
  draw();
  every(5000, () => get('/overview', { signal }).then(o => { app.seen(o); mounts = o.mounts; draw(); }).catch(() => {}));
}
