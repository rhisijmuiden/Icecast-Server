import { h, s } from '../dom.js';
import { t } from '../i18n.js';
import { post, get } from '../api.js';
import { field, passwordField, form, note } from '../ui.js';
import { toggles, poweredBy, brand, updating } from '../app.js';

/** The ice layers of the house style, from meltwater down to the page colour. */
function layers() {
  const W = 1600, H = 420;
  const wave = (k, top) => {
    let d = '';
    for (let x = -20; x <= W + 20; x += 20) d += `${x > -20 ? 'L' : 'M'}${x} ${(top + Math.sin(x / 230 + k * 1.3) * 26 + Math.sin(x / 83 + k * 3) * 10).toFixed(1)}`;
    return `${d}V${H + 20}H-20Z`;
  };
  return s('svg', { class: 'ice', viewBox: `0 0 ${W} ${H}`, preserveAspectRatio: 'none', 'aria-hidden': 'true' },
    [['var(--deep-2)', 50], ['var(--s1)', 130], ['var(--on-deep-muted)', 220], ['var(--bg)', 300]].map(([fill, top], k) =>
      s('path', { d: wave(k, top), fill, stroke: 'var(--deep)', 'stroke-width': 5, 'vector-effect': 'non-scaling-stroke' })));
}

export function login(app) {
  const user = field({ name: 'user', label: t('login.user'), autocomplete: 'username', autocapitalize: 'none', required: true });
  const password = passwordField({ name: 'password', label: t('login.password'), autocomplete: 'current-password', required: true });
  const fields = { user, password };
  const el = form({
    fields,
    submit: async () => {
      for (const [name, f] of Object.entries(fields)) {
        if (!f.input.value) { f.error(t('login.missing_' + name)); f.input.focus(); return; }
      }
      try {
        await post('/login', { user: user.input.value, password: password.input.value });
      } catch (e) {
        if (e.status !== 401) throw e;
        password.input.value = '';
        password.error(t('login.wrong'));
        password.input.focus();
        return;
      }
      app.session = await get('/session');
      app.expired = false;
      app.redrawAll();
      app.settleUpdate();
    },
  }, updating.from ? note('info', t('login.updated')) : app.expired && note('info', t('login.expired')), user, password,
  h('button', { type: 'submit', class: 'btn' }, t('login.submit')),
  h('details', null, h('summary', null, t('login.forgot')), h('p', null, t('login.forgot_help'))));
  document.title = `${t('login.title')} | Icecast`;
  const page = h('main', { class: 'login' }, layers(),
    h('div', { class: 'ltop' }, brand(), h('div', { class: 'tools' }, toggles())),
    h('div', { class: 'lbody' }, h('h1', null, t('login.title')), h('p', null, t('login.intro', { host: location.hostname })), el), poweredBy());
  requestAnimationFrame(() => page.isConnected && !document.activeElement?.closest('main') && user.input.focus());
  return page;
}
