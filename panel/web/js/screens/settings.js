import { h, clear } from '../dom.js';
import { t, has, date, ago } from '../i18n.js';
import { get, put, post } from '../api.js';
import { pill, field, check, form, confirm, section, empty, toast, note, invalid } from '../ui.js';
import { restart } from '../app.js';

export default async function settings(root, { signal, app }) {
  const [v, copies] = await Promise.all([get('/settings', { signal }), get('/backups', { signal })]);
  const f = {
    hostname: field({ name: 'hostname', label: t('set.hostname'), hint: t('set.hostname_hint'), value: v.hostname, autocapitalize: 'none' }),
    location: field({ name: 'location', label: t('set.location'), hint: t('set.location_hint'), value: v.location }),
    adminEmail: field({ name: 'adminEmail', label: t('set.email'), hint: t('set.email_hint'), type: 'email', value: v.adminEmail }),
    directory: check({ name: 'directory', label: t('set.directory'), hint: t('set.directory_hint'), checked: v.directory }),
    maxClients: field({ name: 'maxClients', label: t('set.clients'), hint: t('set.clients_hint'), type: 'number', min: 1, value: v.maxClients }),
    maxSources: field({ name: 'maxSources', label: t('set.sources'), hint: t('set.sources_hint'), type: 'number', min: 1, value: v.maxSources }),
    burstSize: field({ name: 'burstSize', label: t('set.burst'), hint: t('set.burst_hint'), type: 'number', min: 0, value: Math.round(v.burstSize / 1024), suffix: 'KiB' }),
    port: field({ name: 'port', label: t('set.port'), hint: t('set.port_hint'), type: 'number', min: 1, max: 65535, value: v.port }),
  };
  const val = k => f[k].input.value.trim(), int = k => Number(val(k));
  const saved = res => { if (res?.restartRequired) { app.needRestart(); toast(t('set.saved_restart')); } else toast(t('set.saved')); };
  const el = form({
    fields: f, className: 'form page-form',
    submit: async () => {
      if (!val('hostname')) throw invalid('hostname');
      for (const [k, min, max] of [['port', 1, 65535], ['maxClients', 1, 1e6], ['maxSources', 1, 1e5], ['burstSize', 0, 1e6]]) if (!val(k) || !Number.isInteger(int(k)) || int(k) < min || int(k) > max) throw invalid(k);
      const body = { hostname: val('hostname'), location: val('location'), adminEmail: val('adminEmail'), maxClients: int('maxClients'), maxSources: int('maxSources'), burstSize: int('burstSize') === Math.round(v.burstSize / 1024) ? v.burstSize : int('burstSize') * 1024, port: int('port'), directory: f.directory.input.checked };
      const send = async () => { const res = await put('/settings', body); Object.assign(v, body); saved(res); await app.refreshSession(); };
      if (body.port !== v.port) await confirm({ title: t('set.port_title', { port: body.port }), body: t('set.port_body', { old: v.port, port: body.port }), action: t('set.save'), run: send });
      else await send();
    },
  },
  h('div', { class: 'card' }, h('h2', null, t('set.g_about')), h('div', { class: 'cols2' }, f.hostname, f.location), h('div', { class: 'cols2' }, f.adminEmail), f.directory),
  h('div', { class: 'card' }, h('h2', null, t('set.g_limits')), h('div', { class: 'cols2' }, f.maxClients, f.maxSources), h('div', { class: 'cols2' }, f.burstSize, f.port)),
  h('div', { class: 'actions' }, h('button', { type: 'submit', class: 'btn' }, t('set.save'))));

  /* Restart */
  const again = pill(t('restart.button'), () => restart());

  /* Backup */
  const list = h('div');
  const drawCopies = items => clear(list, items.length ? h('div', { class: 'items', role: 'list' }, items.map(b => h('div', { class: 'item copyitem', role: 'listitem' },
    h('div', null, h('b', null, date(b.at)), h('small', null, ago(b.at))), h('div', { class: 'mid' }, t('backup.before', { reason: has('reason.' + b.reason) ? t('reason.' + b.reason) : b.reason || t('unknown') })),
    h('div', { class: 'acts' }, pill(t('backup.restore'), async () => {
      const ok = await confirm({ title: t('backup.restore_title', { date: date(b.at) }), body: t('backup.restore_body'), action: t('backup.restore'), password: true, run: async currentPassword => saved(await post('/backups/restore', { id: b.id, currentPassword })) });
      if (ok) { await app.refreshSession(); app.redraw(); }
    }, { 'aria-label': t('backup.restore_name', { date: date(b.at) }) }))))) : empty(t('backup.none_title'), t('backup.none_body')));
  drawCopies(copies.items);
  const download = async currentPassword => {
    const data = await post('/backup/export', { currentPassword });
    const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }));
    // h() refuses blob: addresses, and this one is ours.
    Object.assign(document.createElement('a'), { href: url, download: `icecast-backup-${new Date().toLocaleDateString('sv')}.json` }).click();
    setTimeout(() => URL.revokeObjectURL(url), 60000);
  };
  const file = h('input', { type: 'file', accept: '.json,application/json', class: 'sr', tabindex: -1, 'aria-hidden': 'true', onchange: async () => {
    const chosen = file.files[0];
    file.value = '';
    if (!chosen) return;
    let data;
    try { data = JSON.parse(await chosen.text()); if (!data || typeof data !== 'object' || Array.isArray(data)) throw 0; } catch { toast(t('backup.bad_file'), 'bad'); return; }
    const ok = await confirm({ title: t('backup.import_title', { file: chosen.name }), body: t('backup.import_body'), action: t('backup.import'), password: true, run: async currentPassword => { try { saved(await post('/backup/import', { ...data, currentPassword })); } catch (e) { if (e.code === 'invalid' && e.field !== 'currentPassword') throw Object.assign(e, { field: undefined, code: 'bad_file' }); throw e; } } });
    if (ok) { await app.refreshSession(); app.redraw(); }
  } });
  root.append(el,
    section(t('restart.section'), again, h('p', { class: 'help' }, t('restart.section_help'))),
    section(t('backup.title'), null, h('p', { class: 'help' }, t('backup.help')),
      h('div', { class: 'actions' }, pill(t('backup.export'), () => confirm({ title: t('backup.export'), body: t('backup.warning'), action: t('backup.export'), password: true, run: download })), pill(t('backup.import'), () => file.click()), file), note('info', t('backup.warning'))),
    section(t('backup.copies'), null, h('p', { class: 'help' }, t('backup.copies_help')), list));
}
