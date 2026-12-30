import { h, clear } from '../dom.js';
import { t, has, ago, uptime } from '../i18n.js';
import { get, put, post } from '../api.js';
import { updating } from '../app.js';
import { btn, pill, confirm, section, note, toast, busy } from '../ui.js';

const WAIT = 5 * 60000;

export default async function info(root, { signal }) {
  const [i, first] = await Promise.all([get('/info', { signal }), get('/update', { signal })]);
  let u = first, waiting = false;
  const box = h('div', { class: 'updatebox' }), channelBox = h('div', { class: 'channels', role: 'radiogroup', 'aria-label': t('info.channel') });

  const failure = code => t(has('update.err_' + code) ? 'update.err_' + code : 'update.err_other', { code: code || '?' });
  const recheck = h('button', { type: 'button', class: 'pill', onclick: () => busy(recheck, async () => { u = await post('/update/check'); draw(); if (!u.available && !u.errorCode) toast(t('update.none')); }) }, t('update.check'));

  function draw() {
    const checked = u.checkedAt ? h('small', null, t('update.checked', { when: ago(u.checkedAt) })) : null;
    if (waiting || u.state === 'running') {
      clear(box, h('div', { class: 'bigline' }, t('update.running', { version: u.latest || '' })), h('div', { class: 'progress', role: 'progressbar', 'aria-label': t('update.running', { version: u.latest || '' }) }, h('i')), h('p', null, t('update.running_help')));
      return;
    }
    const notes = u.available && u.notes ? h('div', null, h('h3', null, t('update.notes')), h('pre', { class: 'notes', tabindex: 0 }, u.notes.replace(/^#+ */gm, '')), u.url && h('a', { href: u.url, target: '_blank', rel: 'noopener noreferrer' }, t('update.github'))) : null;
    clear(box,
      u.state === 'failed' ? note('bad', h('b', null, t('update.failed')), h('div', null, failure(u.errorCode)), h('div', null, t('update.failed_safe'))) : u.errorCode ? note('warn', failure(u.errorCode)) : null,
      h('div', { class: 'bigline' }, u.available ? t('update.available', { version: u.latest }) : u.checkedAt ? t('update.current') : t('update.never')),
      checked, notes,
      u.available && !u.supported ? note('info', h('b', null, t('update.unsupported')), h('div', null, t('update.unsupported_help'))) : null,
      h('div', { class: 'actions' }, u.available && u.supported ? btn(t('update.install', { version: u.latest }), install) : null, recheck));
  }

  const install = () => confirm({
    title: t('update.install_title', { version: u.latest }), body: [t('update.install_body'), t('update.install_body2')], action: t('update.install', { version: u.latest }),
    run: async () => { await post('/update/install'); wait(); },
  });

  /**
   * The panel goes away and comes back without our session: the 401 reloads the page
   * (see app.js). Poll until then, or until the update failed before the restart.
   */
  async function wait() {
    const from = updating.from ?? i.version;
    updating.start(from);
    waiting = true;
    draw();
    const until = Date.now() + WAIT;
    while (Date.now() < until && !signal.aborted) {
      await new Promise(r => setTimeout(r, 2000));
      const now = await get('/info', { quiet: true, signal }).catch(() => null);
      if (signal.aborted) return;
      if (now && now.version !== from) { location.reload(); return; }   // load the interface that belongs to the new version
      const st = now && await get('/update', { quiet: true, signal }).catch(() => null);
      if (st?.state === 'failed' || st?.state === 'done') { u = st; waiting = false; updating.stop(); draw(); return; }
    }
    if (signal.aborted) return;
    waiting = false;
    updating.stop();
    u = { ...u, state: 'failed', errorCode: 'timeout' };
    draw();
  }

  function drawChannel() {
    clear(channelBox, ['production', 'test'].map(c => h('label', { class: 'choice' }, h('input', {
      type: 'radio', name: 'channel', value: c, checked: i.channel === c, onchange: async () => {
        const ok = await confirm({ title: t('channel.title_' + c), body: t('channel.body_' + c), action: t('channel.action_' + c), run: async () => { u = await put('/update/channel', { channel: c }); i.channel = c; toast(t('channel.saved')); } });
        drawChannel();
        if (ok) draw();
        channelBox.querySelector(':checked')?.focus();
      },
    }), h('div', null, h('b', null, t('channel.' + c)), h('small', null, t('channel.help_' + c))))));
  }
  draw();
  drawChannel();
  const fact = (k, v, sub) => h('div', null, h('dd', null, h('b', null, v)), h('dt', null, t(k)), sub);
  root.append(
    h('section', { class: 'core' }, h('div', { class: 'head infohead' }, h('dl', { class: 'kv' },
      fact('info.version', i.version), fact('info.core', i.core), fact('info.system', `${i.os} ${i.arch}`), fact('info.uptime', uptime(i.uptime)), fact('info.panel_uptime', uptime(i.panelUptime))))),
    section(t('update.title'), null, box),
    section(t('info.channel'), null, h('p', { class: 'help' }, t('channel.help')), channelBox),
    section(t('info.about'), null, h('p', { class: 'help' }, t('info.about_text')), i.repo ? h('p', null, h('a', { href: /^https?:/.test(i.repo) ? i.repo : `https://github.com/${i.repo}`, target: '_blank', rel: 'noopener noreferrer' }, t('info.source'))) : null));
  if (u.state === 'running') wait(); else updating.stop();
}
