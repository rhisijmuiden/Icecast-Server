import { h, clear } from '../dom.js';
import { t, num, date, rate, bytes, country } from '../i18n.js';
import { get, link } from '../api.js';
import { local } from '../store.js';
import { swatch, section, table, empty } from '../ui.js';
import { strata, hourBars, shares, momentOf } from '../charts.js';
import { assign, colorOf } from '../colors.js';
import { layers, measured } from './overview.js';
import { titles } from './titles.js';

const RANGES = ['24h', '7d', '30d', '365d'];

export default async function stats(root, { signal, every }) {
  let range = RANGES.includes(local.get('range')) ? local.get('range') : '24h';
  const body = h('div', { class: 'statsbody' }), best = titles(signal);
  const csv = h('a', { class: 'pill', download: '' }, t('stats.csv'));
  const pick = h('fieldset', { class: 'seg' }, h('legend', { class: 'sr' }, t('stats.range')), RANGES.map(r => h('label', null,
    h('input', { type: 'radio', name: 'range', value: r, checked: r === range, onchange: () => { range = r; local.set('range', r); load(true); } }), h('span', null, t('range.' + r)))));

  async function load(user) {
    const asked = range;
    csv.setAttribute('href', link(`/stats.csv?range=${asked}`));
    if (user) body.setAttribute('aria-busy', 'true');       // old picture stays, slightly faded
    try {
      const st = await get(`/stats?range=${asked}`, { signal });
      if (asked === range) { draw(st); best.show(range, st.topMounts || []); }
    } catch (e) {
      if (!user) throw e;
      if (e.name !== 'AbortError') clear(body, h('div', { class: 'sec' }, empty(t('load.failed'), e.text || '')));
    } finally { if (asked === range) body.removeAttribute('aria-busy'); }
  }

  function draw(st) {
    assign(st.series.map(x => x.path));
    if (measured(st) < 2) {
      clear(body, h('div', { class: 'core start' }, h('b', { class: 'huge' }, t('stats.empty_title')), h('p', null, t('stats.empty_body'))));
      return;
    }
    const open = body.querySelector('details')?.open;
    const sum = st.summary, rows = layers(st);
    const chart = strata({ height: 330, axis: true, label: t('stats.chart'), signal });
    const traffic = strata({ height: 150, axis: true, format: rate, label: t('stats.traffic_chart'), signal, lines: 2, showTotal: false });
    const facts = [[num(sum.peak), sum.peakAt ? t('stats.peak_at', { date: date(sum.peakAt) }) : t('stats.peak')], [num(sum.average, sum.average < 100 ? 1 : 0), t('stats.average')], [num(sum.listenerHours), t('stats.hours')], [bytes(sum.trafficBytes), t('stats.traffic')]];
    const from = i => date(momentOf(st, i), st.step >= 86400 ? { dateStyle: 'medium' } : undefined);
    const dataTable = h('details', { class: 'data', open: !!open }, h('summary', null, t('stats.as_table')));
    const fill = () => {
      if (dataTable.children.length > 1) return;
      dataTable.append(h('div', { class: 'scroll', tabindex: 0, role: 'region', 'aria-label': t('stats.as_table') }, h('table', null,
        h('thead', null, h('tr', null, h('th', { scope: 'col' }, t('stats.time')), rows.map(r => h('th', { scope: 'col', class: 'r' }, r.name)), h('th', { scope: 'col', class: 'r' }, t('chart.total')))),
        h('tbody', null, st.total.map((v, i) => v === null ? null : h('tr', null, h('th', { scope: 'row' }, from(i)), rows.map(r => h('td', { class: 'r' }, num(r.values[i] ?? 0))), h('td', { class: 'r' }, num(v)))).reverse()))));
    };
    dataTable.addEventListener('toggle', () => dataTable.open && fill());
    if (open) fill();
    clear(body,
      h('section', { class: 'core' },
        h('div', { class: 'head' }, h('div', null, h('h2', null, t('stats.listeners')), h('ul', { class: 'legend' }, rows.map(r => h('li', null, swatch(r.color), r.name)))),
          h('dl', { class: 'kv' }, facts.map(([v, l]) => h('div', null, h('dd', null, h('b', null, v)), h('dt', null, l))))), chart),
      h('div', { class: 'sec tight' }, dataTable),
      h('div', { class: 'grid' },
        h('section', { class: 'card wide' }, h('h2', null, t('stats.by_hour')), st.hours?.some(Boolean) ? hourBars(st.hours, t('stats.by_hour')) : h('p', null, t('stats.nothing'))),
        h('section', { class: 'card' }, h('h2', null, t('stats.countries')), shareList(st.countries, x => country(x.code), 'stats.no_countries')),
        h('section', { class: 'card' }, h('h2', null, t('stats.players')), shareList(st.agents, x => x.name || t('unknown'), 'stats.nothing'))),
      section(t('stats.top'), null, st.topMounts?.length ? table(t('stats.top'), [
        [t('mount.one'), m => h('div', { class: 'mname' }, swatch(colorOf(m.path)), h('div', null, h('b', null, m.name || m.path), h('small', null, m.path)))],
        [t('stats.col_peak'), m => num(m.peak), 'r'], [t('stats.col_average'), m => num(m.average, m.average < 100 ? 1 : 0), 'r'],
        [t('stats.col_hours'), m => num(m.listenerHours), 'r'], [t('stats.col_traffic'), m => bytes(m.trafficBytes), 'r'],
      ], st.topMounts) : h('p', { class: 'help' }, t('stats.nothing'))),
      best.el,
      section(t('stats.traffic_title'), null, h('p', { class: 'help' }, t('stats.traffic_help'))), h('div', { class: 'core flat' }, traffic));
    chart.update({ ...st, series: rows });
    traffic.update({ from: st.from, step: st.step, total: st.bandwidth, series: [{ name: t('stats.traffic_chart'), color: 'var(--melt)', values: st.bandwidth }] });
  }

  root.append(h('div', { class: 'filters' }, pick, csv), body);
  await load();
  every(60000, () => { if (!body.contains(document.activeElement) && !body.querySelector('.tip:not([hidden])')) load().catch(() => {}); });
}

function shareList(items, name, none) {
  const all = (items || []).filter(x => x.listeners > 0), known = all.filter(x => x.name !== 'Other');
  const list = known.sort((a, b) => b.listeners - a.listeners);
  if (!all.length) return h('p', null, t(none));
  const top = list.slice(0, 6).map(x => ({ name: name(x), value: x.listeners }));
  const rest = [...list.slice(6), ...all.filter(x => x.name === 'Other')].reduce((a, x) => a + x.listeners, 0);
  if (rest) top.push({ name: t('other'), value: rest });
  return shares(top);
}
