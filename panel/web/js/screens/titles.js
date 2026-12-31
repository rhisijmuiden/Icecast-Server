// Which titles drew listeners: a part of the statistics screen.
import { h, clear } from '../dom.js';
import { t, num, date } from '../i18n.js';
import { get, q } from '../api.js';
import { local } from '../store.js';
import { swatch, section, table, nextId } from '../ui.js';
import { colorOf } from '../colors.js';

const SORTS = ['gain', 'average'];
const FEW = 10;

/** The element stays the same while the screen around it is drawn again. */
export function titles(signal) {
  let sort = SORTS.includes(local.get('titles')) ? local.get('titles') : 'gain', mount = '', range, all = false, names = '', loaded = 0;
  const list = h('div'), id = nextId();
  const mounts = h('select', { id, onchange: () => { mount = mounts.value; load(true); } });
  const byMount = h('div', { class: 'field' }, h('label', { for: id, class: 'sr' }, t('mount.one')), h('span', { class: 'in' }, mounts));
  const order = h('fieldset', { class: 'seg' }, h('legend', { class: 'sr' }, t('titles.sort')), SORTS.map(s => h('label', null,
    h('input', { type: 'radio', name: 'titles', value: s, checked: s === sort, onchange: () => { sort = s; local.set('titles', s); load(true); } }), h('span', null, t('titles.sort_' + s)))));
  const el = section(t('titles.title'), null, h('p', { class: 'help' }, t('titles.help')), h('div', { class: 'tfilters' }, order, byMount), list);

  async function load(user) {
    const asked = [range, sort, mount].join();
    loaded = Date.now();
    if (user) list.setAttribute('aria-busy', 'true');
    try {
      const r = await get(`/titles?range=${range}&sort=${sort}&mount=${q(mount)}`, { signal });
      if (asked === [range, sort, mount].join()) draw(r.titles);
    } catch (e) {
      if (user && e.name !== 'AbortError') clear(list, h('p', { class: 'help' }, `${t('load.failed')} ${e.text || ''}`));
    } finally { if (asked === [range, sort, mount].join()) list.removeAttribute('aria-busy'); }
  }
  function draw(rows) {
    if (!rows.length) { clear(list, h('p', { class: 'help' }, t('titles.none'))); return; }
    clear(list, table(t('titles.title'), [
      [t('titles.one'), x => h('div', { class: 'mname' }, swatch(colorOf(x.path)), h('div', null, h('b', { class: 'wrap' }, x.title), h('small', null, x.name || x.path)))],
      [t('titles.col_gain'), x => change(x.gain), 'r'],
      [t('stats.col_average'), x => num(x.average, x.average < 100 ? 1 : 0), 'r'],
      [t('titles.col_plays'), x => num(x.plays), 'r'],
      [t('titles.col_last'), x => date(x.lastAt), 'r'],
    ], all ? rows : rows.slice(0, FEW)),
    rows.length > FEW && h('button', { type: 'button', class: 'linkbtn', 'aria-expanded': String(all), onclick: () => { all = !all; draw(rows); list.querySelector(':scope > button').focus(); } }, t(all ? 'titles.fewer' : 'titles.more', { n: rows.length })));
  }
  /** Show the titles of another range or other mounts. */
  function show(newRange, topMounts, user) {
    const key = JSON.stringify(topMounts.map(m => [m.path, m.name]));
    if (key !== names) {
      names = key;
      if (!topMounts.some(m => m.path === mount)) mount = '';
      clear(mounts, h('option', { value: '' }, t('titles.all_mounts')), topMounts.map(m => h('option', { value: m.path }, m.name || m.path)));
      mounts.value = mount;
      byMount.hidden = topMounts.length < 2;
    }
    const changed = range !== newRange;
    range = newRange;
    // A year is a lot to add up and changes slowly.
    if (changed || user || range !== '365d' || Date.now() - loaded > 600000) load(user || changed);
  }
  return { el, show };
}
const change = n => n === null ? '-' : h('b', { class: n > 0 ? 'up' : null }, (n > 0 ? '+' : '') + num(n, 1));
