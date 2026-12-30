import { h, text } from '../dom.js';
import { t, num } from '../i18n.js';
import { get, post, put, del, q } from '../api.js';
import { btn, pill, plink, field, check, passwordField, form, confirm, dialog, section, empty, state, toast, copyRow, invalid } from '../ui.js';

/** What an encoder such as BUTT needs to know, each line with a copy button. */
async function encoderInfo(m) {
  const [settings, overview] = await Promise.all([get('/settings').catch(() => null), get('/overview').catch(() => null)]);
  // "localhost" only works on the server itself; then the address of this page is a better guess.
  const local = v => !v || /^(localhost|127\.|\[?::1)/.test(v);
  const host = [settings?.hostname, overview?.host, location.hostname].find(v => !local(v)) || location.hostname;
  return h('div', null,
    h('p', null, t('encoder.intro')),
    h('div', { class: 'copyrows' },
      copyRow(t('encoder.type'), 'Icecast'),
      copyRow(t('encoder.server'), host),
      copyRow(t('encoder.port'), String(settings?.port ?? 8000)),
      copyRow(t('encoder.mount'), m.path),
      copyRow(t('encoder.user'), m.username || 'source'),
      h('div', { class: 'copyrow' }, h('span', { class: 'k' }, t('encoder.password')),
        h('span', { class: 'v soft' }, t(m.hasPassword ? 'encoder.password_own' : 'encoder.password_shared')), h('a', { class: 'linkbtn', href: m.hasPassword ? `#/mounts/edit/${q(m.path)}` : '#/passwords' }, t('encoder.password_change')))),
    h('h3', null, t('encoder.butt_title')),
    h('ol', { class: 'steps' }, [1, 2, 3, 4].map(n => h('li', null, t('encoder.butt_' + n)))),
    h('p', { class: 'help' }, t('encoder.other')));
}
export async function encoderDialog(m) {
  const body = await encoderInfo(m);
  const el = dialog(t('encoder.title', { name: m.name || m.path }), close => {
    body.addEventListener('click', e => { if (e.target.closest('a')) close(); });
    return h('div', null, h('div', { class: 'dbody' }, body), h('div', { class: 'actions' }, btn(t('done'), close)));
  }, { wide: true });
  return el;
}

export default async function mounts(root, ctx) {
  const [mode, path] = ctx.args;
  if (mode === 'new' || mode === 'edit') return editor(root, ctx, mode, path);
  const { signal, app } = ctx;
  const [{ mounts: list }, overview] = await Promise.all([get('/mounts', { signal }), get('/overview', { signal }).catch(() => null)]);
  if (overview) app.seen(overview);
  const live = new Map((overview?.mounts || []).map(m => [m.path, m]));
  const known = new Set(list.map(m => m.path));
  const loose = (overview?.mounts || []).filter(m => m.live && !m.relay && !known.has(m.path));
  const tags = m => [m.hidden && t('mounts.tag_hidden'), m.maxListeners > 0 && t('mounts.tag_max', { n: num(m.maxListeners) }), m.fallback && t('mounts.tag_fallback', { path: m.fallback }), m.hasPassword && t('mounts.tag_password')].filter(Boolean).join(', ');
  const row = m => h('div', { class: 'item', role: 'listitem' },
    h('div', null, h('b', { class: 'trunc' }, m.name || m.path), m.name && h('small', { class: 'trunc' }, m.path)),
    h('div', { class: 'mid' }, h('span', { class: 'trunc' }, m.description || t('mounts.no_description')), h('small', null, tags(m) || t('mounts.tag_default'))),
    state(live.get(m.path)?.live),
    h('div', { class: 'acts' }, pill(t('encoder.button'), () => encoderDialog(m), { 'aria-label': t('encoder.title', { name: m.name || m.path }) }),
      plink(t('edit'), `#/mounts/edit/${q(m.path)}`, { 'aria-label': t('edit_name', { name: m.name || m.path }) })));
  root.append(
    h('p', { class: 'lead' }, t('mounts.lead')),
    section(t('mounts.list'), h('a', { class: 'btn', href: '#/mounts/new' }, t('mounts.add')),
      list.length ? h('div', { role: 'list', class: 'items' }, list.map(row)) : empty(t('mounts.none_title'), t('mounts.none_body'))));
  if (loose.length) {
    root.append(section(t('mounts.loose'), null, h('p', { class: 'help' }, t('mounts.loose_help')), h('div', { role: 'list', class: 'items' }, loose.map(m => h('div', { class: 'item', role: 'listitem' },
      h('div', null, h('b', { class: 'trunc' }, m.name || m.path), m.name && h('small', { class: 'trunc' }, m.path)),
      h('div', { class: 'mid' }, h('span', { class: 'trunc' }, m.title || t('mount.no_title'))), state(true),
      h('div', { class: 'acts' }, plink(t('mounts.adopt'), `#/mounts/new/${q(m.path)}`)))))));
  }
}

async function editor(root, { title, signal, app }, mode, path) {
  const [{ mounts: all }, server] = await Promise.all([get('/mounts', { signal }), get('/settings', { signal }).catch(() => null)]);
  const isNew = mode === 'new';
  const m = isNew ? { path: path || '/', name: '', description: '', genre: '', url: '', hidden: false, public: false, maxListeners: 0, fallback: '', fallbackOverride: true, username: '', hasPassword: false } : all.find(x => x.path === path);
  title(isNew ? t('mounts.add') : m?.name || path);
  const back = plink(t('mounts.back'), '#/mounts');
  if (!m) { root.append(h('div', { class: 'sec' }, empty(t('mount.gone_title'), t('mount.gone_body', { path })), back)); return; }
  if (isNew && path) {
    const o = await get('/overview', { signal }).catch(() => null), found = o?.mounts.find(x => x.path === path);
    if (found) Object.assign(m, { name: found.name || '', description: found.description || '', genre: found.genre || '' });
  }
  const others = all.map(x => x.path).filter(p => p !== m.path);
  if (m.fallback && !others.includes(m.fallback)) others.push(m.fallback);
  const f = {
    path: field({ name: 'path', label: t('mounts.f_path'), hint: t(isNew ? 'mounts.f_path_hint' : 'mounts.f_path_fixed'), value: m.path, readonly: !isNew, autocapitalize: 'none' }),
    name: field({ name: 'name', label: t('mounts.f_name'), hint: t('mounts.f_name_hint'), value: m.name }),
    description: field({ name: 'description', label: t('mounts.f_description'), value: m.description }),
    genre: field({ name: 'genre', label: t('mounts.f_genre'), value: m.genre }),
    url: field({ name: 'url', label: t('mounts.f_url'), value: m.url, type: 'url', placeholder: 'https://' }),
    maxListeners: field({ name: 'maxListeners', label: t('mounts.f_max'), hint: t('mounts.f_max_hint'), type: 'number', min: 0, value: m.maxListeners || '', inputmode: 'numeric' }),
    fallback: field({ name: 'fallback', label: t('mounts.f_fallback'), hint: t('mounts.f_fallback_hint'), value: m.fallback || '', options: [['', t('mounts.f_fallback_none')], ...others.map(p => [p, p])] }),
    fallbackOverride: check({ name: 'fallbackOverride', label: t('mounts.f_override'), hint: t('mounts.f_override_hint'), checked: m.fallbackOverride }),
    hidden: check({ name: 'hidden', label: t('mounts.f_hidden'), hint: t('mounts.f_hidden_hint'), checked: m.hidden }),
    public: check({ name: 'public', label: t('mounts.f_public'), hint: t('mounts.f_public_hint'), checked: m.public }),
    username: field({ name: 'username', label: t('mounts.f_user'), value: m.username, placeholder: 'source', autocapitalize: 'none' }),
    password: passwordField({ name: 'password', label: t('mounts.f_password'), hint: t(m.hasPassword ? 'mounts.f_password_keep' : 'mounts.f_password_hint') }),
    ...(m.hasPassword && { clearPassword: check({ name: 'clearPassword', label: t('mounts.f_password_clear'), hint: t('mounts.f_password_clear_hint') }) }),
  };
  const val = k => f[k].input.value.trim();
  const preview = h('b', { class: 'wrap' });
  const showAddress = () => text(preview, `http://${app.session.host || location.hostname}:${server?.port ?? 8000}${val('path') || '/'}`);
  f.path.input.addEventListener('input', showAddress);
  showAddress();
  const el = form({
    fields: f, className: 'form page-form',
    submit: async () => {
      let p = val('path');
      if (p && !p.startsWith('/')) p = '/' + p;
      if (!/^\/[A-Za-z0-9._~/-]+$/.test(p) || /^\/(admin|api)(\/|$)/.test(p)) throw invalid('path');
      const body = { path: p, name: val('name'), description: val('description'), genre: val('genre'), url: val('url'), hidden: f.hidden.input.checked, public: f.public.input.checked, maxListeners: Number(val('maxListeners')) || 0, fallback: val('fallback'), fallbackOverride: f.fallbackOverride.input.checked, username: val('username') };
      if (f.clearPassword?.input.checked) body.clearPassword = true;
      else if (f.password.input.value) body.password = f.password.input.value;
      const res = await (isNew ? post : put)('/mounts', body);
      if (res?.restartRequired) app.needRestart();
      toast(t('mounts.saved'));
      app.go('mounts');
      if (isNew) encoderDialog({ ...body, hasPassword: !!body.password });
    },
  },
  h('div', { class: 'card' }, h('h2', null, t('mounts.group_basic')), h('div', { class: 'cols2' }, f.name, f.path), f.description, h('div', { class: 'cols2' }, f.genre, f.url), h('p', { class: 'help' }, t('mounts.address_preview'), ' ', preview)),
  h('div', { class: 'card' }, h('h2', null, t('mounts.group_listeners')), h('div', { class: 'cols2' }, f.maxListeners, f.fallback), f.fallbackOverride, f.hidden, f.public),
  h('details', { class: 'card', open: !!(m.hasPassword || m.username) }, h('summary', null, h('h2', null, t('mounts.group_password'))), h('p', null, t('mounts.group_password_help')), h('div', { class: 'cols2' }, f.username, f.password), f.clearPassword),
  h('div', { class: 'actions' }, h('button', { type: 'submit', class: 'btn' }, t(isNew ? 'mounts.add' : 'save')), plink(t('cancel'), '#/mounts'),
    !isNew && pill(t('mounts.delete'), async () => {
      const ok = await confirm({ title: t('mounts.delete_title', { name: m.name || m.path }), body: t('mounts.delete_body'), action: t('mounts.delete'), danger: true, run: () => del(`/mounts?mount=${q(m.path)}`) });
      if (ok) { toast(t('mounts.deleted')); app.go('mounts'); }
    }, { class: 'pill danger push' })));
  root.append(isNew ? h('p', { class: 'lead' }, t('mounts.new_lead')) : h('p', { class: 'lead' }, t('mounts.edit_live')), el);
}
