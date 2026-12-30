import { h, clear } from '../dom.js';
import { t, num } from '../i18n.js';
import { get, post, put, del, q } from '../api.js';
import { pill, field, check, passwordField, form, confirm, section, empty, state, toast, invalid, busy, errorText, note } from '../ui.js';

export default async function relays(root, { signal, app, every }) {
  const listBox = h('div'), formBox = h('div', { class: 'grid one' });
  let list = [], names = new Map(), drawn = '';

  async function load() {
    const [r, o] = await Promise.all([get('/relays', { signal }), get('/overview', { signal }).catch(() => null)]);
    list = r.relays;
    names = new Map((o?.mounts || []).map(m => [m.path, m.name]));
    if (o) app.seen(o);
    const key = JSON.stringify([list, [...names]]);
    if (key === drawn) return;
    drawn = key;
    clear(listBox, list.length ? h('div', { role: 'list', class: 'items' }, list.map(row)) : empty(t('relays.none_title'), t('relays.none_body')));
  }
  const row = r => h('div', { class: 'item relay', role: 'listitem' },
    h('div', null, h('b', { class: 'trunc' }, names.get(r.mount) || r.mount), names.get(r.mount) && h('small', { class: 'trunc' }, r.mount)),
    h('div', { class: 'mid' }, h('span', { class: 'trunc', title: r.url }, r.url), h('small', null, t(r.onDemand ? 'relays.on_demand' : 'relays.always'))),
    state(r.live),
    h('div', { class: 'acts' }, pill(t('edit'), () => { edit(r); formBox.scrollIntoView({ block: 'nearest' }); formBox.querySelector('input').focus(); }, { 'aria-label': t('edit_name', { name: r.mount }) })));

  function edit(r) {
    const f = {
      url: field({ name: 'url', label: t('relays.f_url'), hint: t('relays.f_url_hint'), type: 'url', value: r?.url, placeholder: 'http://stream.example.com:8000/live.mp3' }),
      mount: field({ name: 'mount', label: t('relays.f_mount'), hint: t(r ? 'mounts.f_path_fixed' : 'relays.f_mount_hint'), value: r?.mount, placeholder: '/live.mp3', readonly: !!r, autocapitalize: 'none' }),
      onDemand: check({ name: 'onDemand', label: t('relays.f_demand'), hint: t('relays.f_demand_hint'), checked: r ? r.onDemand : true }),
      metadata: check({ name: 'metadata', label: t('relays.f_metadata'), checked: r ? r.metadata : true }),
      username: field({ name: 'username', label: t('relays.f_user'), value: r?.username, autocapitalize: 'none' }),
      password: passwordField({ name: 'password', label: t('relays.f_password'), hint: r?.hasPassword ? t('pw.keep') : null }),
      ...(r?.hasPassword && { clearPassword: check({ name: 'clearPassword', label: t('relays.f_password_clear') }) }),
    };
    const val = k => f[k].input.value.trim();
    // Suggest the same name on this server as long as nothing was typed there.
    let typed = !!r;
    f.mount.input.addEventListener('input', () => { typed = true; });
    f.url.input.addEventListener('input', () => { if (!typed) try { f.mount.input.value = decodeURIComponent(new URL(val('url')).pathname).replace(/^\/$/, ''); } catch { /* not a full address yet */ } });
    const checkUrl = () => { try { if (['http:', 'https:'].includes(new URL(val('url')).protocol)) return; } catch { /* falls through */ } throw invalid('url'); };
    const result = h('div', { class: 'result', 'aria-live': 'polite' });
    const test = pill(t('relays.test'), () => busy(test, async () => {
      try {
        checkUrl();
        clear(result, h('p', null, t('relays.testing')));
        const body = { url: val('url'), username: val('username'), password: f.password.input.value };
        if (r) body.mount = r.mount;
        const ok = await post('/relays/test', body);
        clear(result, note('good', t('relays.test_ok', { format: [ok.format || ok.contentType, ok.bitrate && `${num(ok.bitrate)} kbps`].filter(Boolean).join(', ') }), ok.name && h('small', null, ok.name)));
      } catch (e) {
        clear(result);
        if (e.field) el.fail(e);
        else clear(result, note('bad', t('relays.test_failed'), e.code === 'connect_failed' ? e.detail && h('small', null, e.detail) : h('small', null, errorText(e))));
      }
    }));
    const el = form({
      fields: f, className: 'card form',
      submit: async () => {
        checkUrl();
        let mount = val('mount');
        if (mount && !mount.startsWith('/')) mount = '/' + mount;
        if (!/^\/[A-Za-z0-9._~/-]+$/.test(mount)) throw invalid('mount');
        const body = { mount, url: val('url'), onDemand: f.onDemand.input.checked, metadata: f.metadata.input.checked, username: val('username') };
        if (f.clearPassword?.input.checked) body.clearPassword = true;
        else if (f.password.input.value) body.password = f.password.input.value;
        const res = await (r ? put : post)('/relays', body);
        if (res?.restartRequired) app.needRestart();
        toast(t(r ? 'relays.saved' : 'relays.added'));
        edit(null);
        await load();
      },
    }, h('h2', null, r ? t('relays.edit_title', { name: r.mount }) : t('relays.add')), h('p', null, t('relays.add_help')),
    h('div', { class: 'cols2' }, f.url, f.mount), f.onDemand, f.metadata,
    h('details', { open: !!r?.username || !!r?.hasPassword }, h('summary', null, t('relays.login')), h('p', { class: 'help' }, t('relays.login_help')), h('div', { class: 'cols2' }, f.username, f.password), f.clearPassword),
    h('div', { class: 'actions' }, h('button', { type: 'submit', class: 'btn' }, t(r ? 'save' : 'relays.add')), test, r && pill(t('cancel'), () => edit(null)),
      r && pill(t('relays.delete'), async () => {
        const ok = await confirm({ title: t('relays.delete_title', { name: r.mount }), body: t('relays.delete_body'), action: t('relays.delete'), danger: true, run: () => del(`/relays?mount=${q(r.mount)}`) });
        if (ok) { toast(t('relays.deleted')); edit(null); await load(); }
      }, { class: 'pill danger push' })), result);
    clear(formBox, el);
  }

  await load();
  edit(null);
  root.append(h('p', { class: 'lead' }, t('relays.lead')), section(t('relays.list'), null, listBox), formBox);
  every(5000, () => load().catch(() => {}));
}
