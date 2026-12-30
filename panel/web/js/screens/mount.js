// Details of one mount: what is playing, who is listening, and the stop buttons.
import { h, text, clear, icon } from '../dom.js';
import { t, tn, num, duration, country } from '../i18n.js';
import { get, post, q } from '../api.js';
import { playBtn, state, copyRow, confirm, pill, section, empty, table, toast, plink } from '../ui.js';
import { strata } from '../charts.js';
import { colorOf } from '../colors.js';
import { nowPlaying, quality } from './overview.js';

export default async function mount(root, { app, args, every, signal, title }) {
  const path = args[0] || '';
  const find = async () => { const o = await get('/overview', { signal }); app.seen(o); return o.mounts.find(m => m.path === path); };
  let m = await find();
  title(m?.name || path);
  const back = h('a', { class: 'back', href: '#/overview' }, icon('back'), t('nav.overview'));
  if (!m) { root.append(h('div', { class: 'sec' }, back, empty(t('mount.gone_title'), t('mount.gone_body', { path })))); return; }

  const big = h('div', { class: 'big' }), label = h('small'), live = h('div'), now = h('b', { class: 'wrap' }), kind = h('small');
  const play = playBtn(() => m);
  const chart = strata({ height: 150, label: t('mount.chart'), signal, showTotal: false });
  const facts = ['peak', 'since', 'country'].map(k => [k, h('b')]);
  const list = h('div'), stop = pill(t('mount.stop'), () => confirm({
    title: t('mount.stop_title', { name: m.name || path }), body: [t('mount.stop_body'), m.relay ? t('mount.stop_relay') : t('mount.stop_encoder')], action: t('mount.stop'), danger: true,
    run: async () => { await post('/mounts/kick-source', { mount: path }); toast(t('mount.stopped')); setTimeout(refresh, 600); },
  }));

  const kick = l => confirm({
    title: t('mount.kick_title'), body: t('mount.kick_body', { ip: l.ip }), action: t('mount.kick'), danger: true,
    run: async () => { await post('/mounts/kick-listener', { mount: path, id: l.id }); toast(t('mount.kicked')); setTimeout(refresh, 400); },
  });
  let listKey = '';
  const drawListeners = listeners => {
    // Rebuild only when somebody came or left; otherwise just move the clocks.
    const key = listeners.map(l => l.id).join();
    if (key === listKey && listeners.length) {
      list.querySelectorAll('[data-time]').forEach((el, i) => text(el, duration(listeners[i].connectedSeconds)));
      return;
    }
    listKey = key;
    clear(list, listeners.length ? table(t('mount.listeners'), [
      [t('mount.ip'), l => h('b', { class: 'plain' }, l.ip)],
      [t('mount.agent'), l => h('span', { class: 'clip', title: l.agent }, l.agent || t('unknown'))],
      [t('mount.country'), l => country(l.country)],
      [t('mount.time'), l => h('span', { 'data-time': '' }, duration(l.connectedSeconds)), 'r'],
      ['', l => h('button', { type: 'button', class: 'linkbtn', 'aria-label': t('mount.kick_ip', { ip: l.ip }), onclick: () => kick(l) }, t('mount.kick')), 'r'],
    ], listeners) : empty(t('mount.nobody_title'), t(m.live ? 'mount.nobody_body' : 'mount.nobody_offline')));
  };
  const drawMount = () => {
    text(big, num(m.listeners));
    text(label, tn('overview.now', m.listeners));
    clear(live, state(m.live));
    text(now, nowPlaying(m));
    text(kind, quality(m));
    play.draw();
    stop.hidden = !m.live;
    text(facts[0][1], num(m.peak));
    text(facts[1][1], m.live && m.since ? duration(Date.now() / 1000 - m.since) : '-');
    const values = m.spark || [], end = Math.floor(Date.now() / 1000);
    chart.hidden = !values.some(Boolean);
    if (!chart.hidden) chart.update({ from: end - (values.length - 1) * 3600, step: 3600, total: values, series: [{ name: m.name || path, color: colorOf(path) === 'var(--muted)' ? 'var(--s1)' : colorOf(path), values }] });
  };
  const drawCountry = listeners => {
    const n = {};
    listeners.forEach(l => { if (l.country) n[l.country] = (n[l.country] || 0) + 1; });
    const best = Object.entries(n).sort((a, b) => b[1] - a[1])[0];
    text(facts[2][1], best ? country(best[0]) : '-');
  };
  const load = async () => { const r = m.live ? await get(`/mounts/listeners?mount=${q(path)}`, { signal }) : { listeners: [] }; drawListeners(r.listeners); drawCountry(r.listeners); };
  async function refresh() {
    try { const next = await find(); if (next) { m = next; drawMount(); await load(); } } catch { /* the bar on top reports a lost connection */ }
  }

  await load();
  root.append(
    h('div', { class: 'sec tight' }, back),
    h('section', { class: 'core' }, h('div', { class: 'head' },
      h('div', null, big, label),
      h('div', { class: 'nowbox' }, play, h('div', null, live, now, kind)),
      h('dl', { class: 'kv' }, facts.map(([k, el]) => h('div', null, h('dd', null, el), h('dt', null, t('mount.fact_' + k)))))), chart),
    section(t('mount.address'), m.configured ? plink(t('mount.settings'), `#/mounts/edit/${q(path)}`) : plink(t('mounts.adopt'), `#/mounts/new/${q(path)}`),
      copyRow(t('mount.url'), m.listenUrl), h('p', { class: 'help' }, t('mount.url_help')), plink(t('mount.website'), `#/website/${q(path)}`)),
    section(t('mount.listeners'), stop, list));
  drawMount();
  every(5000, refresh);
}
