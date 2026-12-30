import { h, text, keyed, clear } from '../dom.js';
import { t, tn, num, rate, uptime } from '../i18n.js';
import { get } from '../api.js';
import { playBtn, state, spark, swatch, plink, section, empty } from '../ui.js';
import { strata } from '../charts.js';
import { assign, colorOf, bySlot } from '../colors.js';

/** Layers for the chart, in the fixed colour order, with "Other" on top. */
export const layers = stats => [...stats.series].sort((a, b) => (a.path === '*other') - (b.path === '*other') || bySlot(a, b))
  .map(x => ({ name: x.path === '*other' ? t('other') : x.name || x.path, color: x.path === '*other' ? 'var(--muted)' : colorOf(x.path), values: x.values }));
export const measured = stats => stats.total.filter(v => v !== null && v !== undefined).length;
export const nowPlaying = m => m.live ? m.title || t('mount.no_title') : t(m.relay ? 'mount.wait_relay' : 'mount.wait');
export const quality = m => [m.format, m.bitrate && `${num(m.bitrate)} kbps`].filter(Boolean).join(' ');

function mountRow(first) {
  let m = first, sparkKey = '';
  const play = playBtn(() => m);
  const chip = h('span', { class: 'chip' }), name = h('a', { class: 'trunc cover' }), path = h('small', { class: 'trunc' });
  const title = h('span', { class: 'trunc' }), format = h('small'), line = h('div', { class: 'sp2' }), up = h('div', { class: 'up' });
  const count = h('span'), unit = h('small');
  const el = h('div', { class: 'mount', role: 'listitem' }, play, h('div', null, h('b', null, chip, name), path), h('div', { class: 'now' }, title, format), line, up, h('div', { class: 'n' }, count, unit));
  return {
    el,
    update(next) {
      m = next;
      play.draw();
      text(name, m.name || m.path);
      name.setAttribute('href', `#/mount/${encodeURIComponent(m.path)}`);
      text(path, m.relay ? t('mount.path_relay', { path: m.path }) : m.name ? m.path : '');
      text(title, nowPlaying(m));
      title.title = m.title || '';
      text(format, quality(m));
      text(count, num(m.listeners));
      text(unit, t(m.listeners === 1 ? 'listener' : 'listeners'));
      const color = colorOf(m.path), key = JSON.stringify([color, m.live, m.spark]);
      if (key !== sparkKey) {
        sparkKey = key;
        clear(chip, (m.live || m.spark?.some(Boolean)) && swatch(color));
        clear(line, spark(m.spark, color));
        clear(up, state(m.live));
      }
    },
  };
}

export default async function overview(root, { app, every, signal }) {
  const big = h('div', { class: 'big' }), label = h('small');
  const facts = ['peak', 'bandwidth', 'sources', 'uptime'].map(k => [k, h('b')]);
  const chart = strata({ label: t('overview.chart'), signal });
  const none = h('div', { class: 'nochart', hidden: true }, h('b', null, t('stats.empty_title')), h('p', null, t('stats.empty_body')));
  const list = h('div', { role: 'list' }), rows = keyed(list, m => m.path, mountRow);
  const noMounts = h('div', { hidden: true }, empty(t('overview.none_title'), t('overview.none_body'), plink(t('mounts.add'), '#/mounts/new')));

  const showOverview = o => {
    text(big, num(o.listeners));
    text(label, tn('overview.now', o.listeners));
    const values = [num(o.peakToday), rate(o.bandwidthKbps), `${num(o.sourcesActive)} / ${num(o.mountsTotal)}`, o.online ? uptime(Date.now() / 1000 - o.serverStart) : '-'];
    facts.forEach(([, el], i) => text(el, values[i]));
    rows(o.mounts);
    noMounts.hidden = o.mounts.length > 0;
    app.seen(o);
  };
  const showStats = st => {
    assign(st.series.map(x => x.path));
    const enough = measured(st) > 1;
    none.hidden = enough;
    chart.hidden = !enough;
    if (enough) chart.update({ ...st, series: layers(st) });
  };
  const [o, st] = await Promise.all([get('/overview', { signal }), get('/stats?range=24h', { signal })]);
  assign(st.series.map(x => x.path));
  showOverview(o);
  root.append(
    h('section', { class: 'core', 'aria-label': t('nav.overview') },
      h('div', { class: 'head' }, h('div', null, big, label), h('dl', { class: 'kv' }, facts.map(([k, el]) => h('div', null, h('dd', null, el), h('dt', null, t('overview.' + k)))))), chart, none),
    section(t('nav.mounts'), plink(t('mounts.add'), '#/mounts/new'), list, noMounts));
  showStats(st);
  every(5000, () => get('/overview', { signal }).then(showOverview).catch(() => {}));
  every(60000, () => get('/stats?range=24h', { signal }).then(showStats).catch(() => {}));
}
