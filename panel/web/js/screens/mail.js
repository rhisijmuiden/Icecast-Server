import { h, clear, text } from '../dom.js';
import { t, getLang, LANGS } from '../i18n.js';
import { get, put, post } from '../api.js';
import { pill, field, check, passwordField, form, confirm, toast, copyRow, invalid, busy, note, errorText } from '../ui.js';

const PORTS = { starttls: 587, tls: 465, none: 25 };
const AUTH = ['auto', 'plain', 'login', 'cram-md5', 'scram-sha-256', 'xoauth2', 'none'];
const EVENTS = ['sourceDown', 'sourceUp', 'serverDown', 'passwordChanged', 'updateAvailable'];
const isMail = v => /^[^\s@]+@[^\s@]+$/.test(v);

export default async function mail(root, { signal }) {
  const m = await get('/mail', { signal });
  const d = m.dkim || {}, ev = m.events || {};
  const f = {
    enabled: check({ name: 'enabled', label: t('mail.f_enabled'), hint: t('mail.f_enabled_hint'), checked: m.enabled }),
    host: field({ name: 'host', label: t('mail.f_host'), value: m.host, placeholder: 'smtp.example.com', autocapitalize: 'none' }),
    security: field({ name: 'security', label: t('mail.f_security'), value: m.security || 'starttls', options: Object.keys(PORTS).map(k => [k, t('mail.sec_' + k)]) }),
    port: field({ name: 'port', label: t('mail.f_port'), type: 'number', min: 1, max: 65535, value: m.port || 587 }),
    auth: field({ name: 'auth', label: t('mail.f_auth'), hint: t('mail.f_auth_hint'), value: m.auth || 'auto', options: AUTH.map(k => [k, t('mail.auth_' + k)]) }),
    username: field({ name: 'username', label: t('mail.f_user'), value: m.username, autocapitalize: 'none' }),
    password: passwordField({ name: 'password', label: t('mail.f_password'), hint: m.hasPassword ? t('pw.keep') : null }),
    fromName: field({ name: 'fromName', label: t('mail.f_from_name'), value: m.fromName }),
    fromAddress: field({ name: 'fromAddress', label: t('mail.f_from'), type: 'email', value: m.fromAddress }),
    replyTo: field({ name: 'replyTo', label: t('mail.f_reply'), hint: t('mail.f_reply_hint'), type: 'email', value: m.replyTo }),
    recipients: field({ name: 'recipients', label: t('mail.f_recipients'), hint: t('mail.f_recipients_hint'), type: 'textarea', value: (m.recipients || []).join('\n') }),
    lang: field({ name: 'lang', label: t('mail.f_lang'), value: m.lang || getLang(), options: Object.entries(LANGS) }),
    ...Object.fromEntries(EVENTS.map(k => [k, check({ name: k, label: t('mail.ev_' + k), checked: ev[k] })])),
    downDelaySeconds: field({ name: 'downDelaySeconds', label: t('mail.f_delay'), hint: t('mail.f_delay_hint'), type: 'number', min: 0, value: m.downDelaySeconds ?? 30, suffix: t('unit.seconds') }),
    dkim: check({ name: 'dkim', label: t('mail.dkim_on'), checked: d.enabled }),
    domain: field({ name: 'domain', label: t('mail.dkim_domain'), value: d.domain, placeholder: 'example.com', autocapitalize: 'none' }),
    selector: field({ name: 'selector', label: t('mail.dkim_selector'), hint: t('mail.dkim_selector_hint'), value: d.selector || 'icecast', autocapitalize: 'none' }),
  };
  const val = k => f[k].input.value.trim();
  const signIn = h('div', { class: 'cols2' }, f.username, f.password);
  const plain = h('div', null, note('warn', t('mail.no_security')));
  const sync = () => {
    signIn.hidden = val('auth') === 'none';
    plain.hidden = val('security') !== 'none';
    text(f.password.querySelector('label'), t(val('auth') === 'xoauth2' ? 'mail.f_token' : 'mail.f_password'));
  };
  f.auth.input.addEventListener('change', sync);
  f.security.input.addEventListener('change', () => { if (Object.values(PORTS).includes(Number(val('port'))) || !val('port')) f.port.input.value = PORTS[val('security')]; sync(); });
  sync();

  const collect = () => {
    const recipients = val('recipients').split(/[\s,;]+/).filter(Boolean);
    if (f.enabled.input.checked) {
      if (!val('host')) throw invalid('host');
      if (!isMail(val('fromAddress'))) throw invalid('fromAddress');
      if (!recipients.length) throw invalid('recipients');
    }
    if (!recipients.every(isMail)) throw invalid('recipients');
    const body = {
      enabled: f.enabled.input.checked, host: val('host'), port: Number(val('port')) || PORTS[val('security')], security: val('security'), auth: val('auth'), username: val('username'),
      fromName: val('fromName'), fromAddress: val('fromAddress'), replyTo: val('replyTo'), recipients, lang: val('lang'),
      dkim: { enabled: f.dkim.input.checked, domain: val('domain'), selector: val('selector') },
      events: Object.fromEntries(EVENTS.map(k => [k, f[k].input.checked])), downDelaySeconds: Number(val('downDelaySeconds')) || 0,
    };
    if (f.password.input.value) body.password = f.password.input.value;
    return body;
  };
  let dirty = false;
  const save = async () => {
    await put('/mail', collect());
    if (f.password.input.value) { f.password.input.value = ''; m.hasPassword = true; }
    dirty = false;
  };

  /* DKIM */
  const record = h('div');
  const showRecord = value => clear(record, value && h('div', null, h('p', null, t('mail.dkim_publish')),
    h('div', { class: 'copyrows' }, copyRow(t('mail.dkim_type'), 'TXT'), copyRow(t('mail.dkim_name'), `${val('selector')}._domainkey.${val('domain')}`), copyRow(t('mail.dkim_value'), value))));
  let hasKey = d.hasKey;
  const make = pill(t(hasKey ? 'mail.dkim_renew' : 'mail.dkim_make'), () => busy(make, async () => {
    if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/i.test(val('domain'))) { el.fail(invalid('domain')); return; }
    if (!/^[a-z0-9-]+$/i.test(val('selector'))) { el.fail(invalid('selector')); return; }
    const run = async () => { const r = await post('/mail/dkim', { domain: val('domain'), selector: val('selector') }); hasKey = true; showRecord(r.dnsRecord); text(make, t('mail.dkim_renew')); toast(t('mail.dkim_made')); };
    if (hasKey) await confirm({ title: t('mail.dkim_renew'), body: t('mail.dkim_renew_body'), action: t('mail.dkim_renew'), run }); else await run();
  }));
  if (d.dnsRecord) showRecord(d.dnsRecord);

  /* Test */
  const to = field({ name: 'to', label: t('mail.f_to'), type: 'email', value: (m.recipients || [])[0] || '' });
  const result = h('div', { 'aria-live': 'polite' });
  const test = pill(t('mail.test'), () => busy(test, async () => {
    clear(result);
    if (!isMail(to.input.value.trim())) { to.error(t('invalid.to')); to.input.focus(); return; }
    try {
      if (dirty) await save();
      clear(result, h('p', null, t('mail.testing')));
      await post('/mail/test', { to: to.input.value.trim() });
      clear(result, note('good', t('mail.test_ok', { to: to.input.value.trim() })));
    } catch (e) {
      clear(result);
      if (e.field) el.fail(e); else clear(result, note('bad', e.code === 'smtp_failed' ? t('mail.test_failed') : errorText(e), e.code === 'smtp_failed' && e.detail && h('small', null, e.detail)));
    }
  }));

  const card = (title, ...kids) => h('div', { class: 'card' }, h('h2', null, title), kids);
  const el = form({ fields: f, className: 'form page-form', submit: async () => { await save(); toast(t('mail.saved')); } },
    h('div', { class: 'card' }, f.enabled),
    card(t('mail.g_server'), h('p', null, t('mail.g_server_help')), f.host, h('div', { class: 'cols2' }, f.security, f.port), plain, f.auth, signIn),
    card(t('mail.g_people'), h('div', { class: 'cols2' }, f.fromName, f.fromAddress), h('div', { class: 'cols2' }, f.recipients, h('div', { class: 'stack' }, f.lang, f.replyTo))),
    card(t('mail.g_events'), EVENTS.map(k => f[k]), h('div', { class: 'cols2' }, f.downDelaySeconds)),
    h('details', { class: 'card', open: !!d.enabled }, h('summary', null, h('h2', null, t('mail.g_dkim'))), h('p', null, t('mail.g_dkim_help')), h('div', { class: 'cols2' }, f.domain, f.selector), h('div', { class: 'actions' }, make), record, f.dkim),
    card(t('mail.g_test'), h('p', null, t('mail.g_test_help')), h('div', { class: 'cols2' }, to), h('div', { class: 'actions' }, test), result),
    h('div', { class: 'actions savebar' }, h('button', { type: 'submit', class: 'btn' }, t('mail.save'))));
  el.addEventListener('input', e => { if (e.target !== to.input) dirty = true; });
  root.append(h('p', { class: 'lead' }, t('mail.lead')), el);
}
