import { h, text } from '../dom.js';
import { t, ago } from '../i18n.js';
import { get, put } from '../api.js';
import { field, form, confirm, toast, copy, invalid, note } from '../ui.js';
import { generate, strength, valid } from '../password.js';

const KINDS = ['admin', 'source', 'relay'];

export default async function passwords(root, { signal, app }) {
  const grid = h('div', { class: 'grid' }), userBox = h('div', { class: 'grid one' });

  async function load() {
    const p = await get('/passwords', { signal });
    grid.replaceChildren(...KINDS.map(kind => card(kind, p.items[kind])));
    userBox.replaceChildren(userForm(p.adminUser));
  }

  function card(kind, info) {
    const gen = h('button', { type: 'button', class: 'linkbtn', onclick: () => { f.input.value = generate(); reveal(true); update(); f.error(''); f.input.focus(); } }, t('pw.generate'));
    const f = field({ name: 'password', label: t('pw.new'), type: 'password', autocomplete: 'new-password', maxlength: 128, action: gen });
    const fill = h('i'), meter = h('div', { class: 'bar', 'aria-hidden': 'true' }, fill), verdict = h('span', { 'aria-live': 'polite' });
    const show = h('button', { type: 'button', class: 'linkbtn', 'aria-pressed': 'false', onclick: () => reveal(f.input.type === 'password') }, t('pw.show'));
    const cp = h('button', { type: 'button', class: 'linkbtn', onclick: () => copy(f.input.value) }, t('copy'));
    const reveal = on => { f.input.type = on ? 'text' : 'password'; show.setAttribute('aria-pressed', on); text(show, t(on ? 'pw.hide' : 'pw.show')); };
    const update = () => {
      const n = strength(f.input.value);
      fill.style.width = [0, 12, 35, 65, 100][n] + '%';
      fill.style.background = `var(--${n < 3 ? 'bad' : n === 3 ? 'warn' : 'good'})`;
      text(verdict, t('pw.strength_' + n));
      show.disabled = cp.disabled = n === 0;
    };
    f.input.addEventListener('input', update);
    update();
    return form({
      fields: { password: f }, className: 'card form pwcard',
      submit: async () => {
        const password = f.input.value;
        if (!valid(password)) throw invalid('password');
        const ok = await confirm({
          title: t('pw.confirm_' + kind), body: t('pw.after_' + kind), action: t('pw.save'), password: true,
          run: current => put('/passwords', { kind, password, currentPassword: current }),
        });
        if (!ok) return;
        toast(t('pw.saved_' + kind));
        await app.refreshSession();
        await load();
      },
    }, h('h2', null, t('pw.kind_' + kind)), h('p', null, t('pw.about_' + kind)),
    info?.default ? note('warn', t('pw.is_default')) : h('p', { class: 'changed' }, info?.changedAt ? t('pw.changed', { when: ago(info.changedAt) }) : t('pw.changed_unknown')),
    f, h('div', { class: 'meter' }, meter, h('div', { class: 'mrow' }, verdict, show, cp)),
    h('button', { type: 'submit', class: 'btn' }, t('pw.save')));
  }

  function userForm(name) {
    const f = field({ name: 'user', label: t('pw.user'), value: name, autocapitalize: 'none', maxlength: 64 });
    return form({
      fields: { user: f }, className: 'card form',
      submit: async () => {
        const user = f.input.value.trim();
        if (!user) throw invalid('user');
        if (user === name) { toast(t('pw.user_same')); return; }
        const ok = await confirm({ title: t('pw.user_confirm', { user }), body: t('pw.user_after'), action: t('pw.user_save'), password: true, run: currentPassword => put('/admin-user', { user, currentPassword }) });
        if (ok) { toast(t('pw.user_saved')); await app.refreshSession(); await load(); }
      },
    }, h('h2', null, t('pw.user_title')), h('p', null, t('pw.user_help')), h('div', { class: 'cols2' }, f), h('button', { type: 'submit', class: 'btn' }, t('pw.user_save')));
  }

  await load();
  root.append(grid, userBox);
}
