// Charts as plain SVG. `strata` is the ice core: every mount is a layer.
import { h, s, clear, text } from './dom.js';
import { t, num, date, locale } from './i18n.js';
import { swatch } from './ui.js';

const DAY = 86400;
const FOOT = 28;

/**
 * Moment that names point i. A bucket of a day is named by its middle: buckets are
 * calendar days of the server, so their start shifts an hour with daylight saving time.
 */
export const momentOf = (st, i) => st.from + (i + (st.step >= DAY ? 0.5 : 0)) * st.step;

/** Round axis top and its step. */
function scale(max, lines) {
  const raw = Math.max(max, 1) / lines, pow = 10 ** Math.floor(Math.log10(raw));
  const step = Math.max(1, [1, 2, 2.5, 5, 10].map(m => m * pow).find(v => v >= raw));
  return { step, top: Math.ceil(Math.max(max, 1) / step) * step };
}

/** Time labels on whole hours, days or months in the viewer's own time zone. */
function timeTicks(from, to, width) {
  const span = to - from, room = Math.max(2, Math.floor(width / (width < 700 ? 74 : 130))), out = [];
  const d = new Date(from * 1000);
  const fmt = opts => { const f = new Intl.DateTimeFormat(locale(), opts); return x => f.format(x); };
  if (span <= 2 * DAY) {
    const every = [1, 2, 3, 6, 12].find(n => span / 3600 / n <= room) || 24, label = fmt({ hour: '2-digit', minute: '2-digit' });
    d.setMinutes(0, 0, 0);
    for (; d / 1000 <= to; d.setHours(d.getHours() + 1)) if (d.getHours() % every === 0) out.push([d / 1000, label(d)]);
  } else if (span <= 92 * DAY) {
    const every = Math.ceil(span / DAY / room), label = fmt(span <= 8 * DAY ? { weekday: 'short', day: 'numeric' } : { day: 'numeric', month: 'short' });
    d.setHours(0, 0, 0, 0);
    for (let i = 0; d / 1000 <= to; d.setDate(d.getDate() + 1), i++) if (i % every === 0) out.push([d / 1000, label(d)]);
  } else {
    const every = Math.ceil(span / (30.4 * DAY) / room), label = fmt({ month: 'short' });
    d.setDate(1); d.setHours(0, 0, 0, 0);
    for (let i = 0; d / 1000 <= to; d.setMonth(d.getMonth() + 1), i++) if (i % every === 0) out.push([d / 1000, label(d)]);
  }
  return out.filter(([at]) => at >= from);
}

/**
 * Stacked layers with a crosshair. Data: {from, step, total, series:[{name,color,values}]}.
 * Null means "not measured" and leaves a gap. Options: height, axis (value labels),
 * format, label (accessible name), signal.
 */
export function strata({ height = 290, axis = false, format = num, label, signal, lines = 3, showTotal = true }) {
  const svg = s('svg', { class: 'strata', role: 'img', tabindex: 0, 'aria-label': label, style: { height: height + 'px' } });
  const tip = h('div', { class: 'tip', hidden: true });
  const live = h('div', { class: 'sr', 'aria-live': 'polite' });
  const el = h('div', { class: 'plot' }, svg, tip, live);
  let data = null, geo = null, at = null, cross = null;

  function draw() {
    const W = svg.clientWidth;
    if (!W || !data) return;
    const n = data.total.length, bottom = height - FOOT, max = Math.max(1, ...data.total.map(v => v || 0));
    const { step, top } = axis ? scale(max, lines) : { step: 0, top: max * 1.07 };
    const tag = v => v ? format(v) : '0';
    const left = axis ? Math.max(44, tag(top).length * 7.2 + 18) : 0;
    const x = i => left + (n > 1 ? i * (W - left) / (n - 1) : 0), y = v => bottom - v / top * (bottom - 8);
    geo = { W, x, left, n };
    svg.setAttribute('viewBox', `0 0 ${W} ${height}`);
    const out = [];
    if (axis) for (let v = 0; v <= top + step / 9; v += step) {
      out.push(s('line', { x1: left, x2: W, y1: y(v), y2: y(v), stroke: 'var(--panel-2)' }),
        s('text', { x: left - 10, y: y(v) + 4, 'text-anchor': 'end' }, tag(v)));
    }
    // Each measured stretch gets its own set of layers.
    const runs = [];
    data.total.forEach((v, i) => { if (v === null || v === undefined) return; const r = runs.at(-1); if (r && r[1] === i - 1) r[1] = i; else runs.push([i, i]); });
    for (const [a, b] of runs) {
      const idx = Array.from({ length: b - a + 1 }, (_, k) => a + k);
      const px = i => a === b ? [x(i) - 2, x(i) + 2] : [x(i)];
      let base = idx.map(() => 0);
      for (const row of data.series) {
        const crest = idx.map((i, k) => base[k] + (row.values[i] || 0));
        const line = v => idx.flatMap((i, k) => px(i).map(p => `${p.toFixed(1)} ${y(v[k]).toFixed(1)}`));
        if (crest.some((v, k) => v > base[k])) {
          out.push(s('path', { d: `M${line(crest).join('L')}L${line(base).reverse().join('L')}Z`, fill: row.color, stroke: 'var(--panel)', 'stroke-width': data.series.length < 2 ? 0 : (W - left) / n < 6 ? 1 : 2.5, 'stroke-linejoin': 'round' }));
        }
        base = crest;
      }
    }
    let edge = -Infinity;
    const ticks = timeTicks(data.from, data.from + data.step * (n - 1), W - left);
    for (const [when, name] of ticks) {
      const p = x((when - data.from) / data.step);
      const anchor = p < left + 26 ? 'start' : p > W - 26 ? 'end' : 'middle';
      const px = anchor === 'start' ? Math.max(p, left + 12) : anchor === 'end' ? W - 12 : p;
      if (px - edge < 58) continue;
      edge = px;
      out.push(s('text', { x: px, y: height - 8, 'text-anchor': anchor }, name));
    }
    // A new server: say why the left side is empty.
    const first = data.total.findIndex(v => v !== null && v !== undefined);
    if (first > 0 && x(first) - left > 250) {
      out.push(s('text', { x: x(first) - 14, y: bottom - 12, 'text-anchor': 'end' }, t('chart.since', { date: date(momentOf(data, first)) })));
    }
    cross = s('line', { y1: 0, y2: bottom, stroke: 'var(--ink)', visibility: 'hidden' });
    out.push(cross);
    clear(svg, out);
    if (at !== null) point(Math.min(at, n - 1));
  }

  function point(i) {
    if (!geo) return;
    at = i;
    const x = geo.x(i), total = data.total[i];
    cross.setAttribute('x1', x); cross.setAttribute('x2', x); cross.setAttribute('visibility', 'visible');
    const none = total === null || total === undefined;
    const rows = none ? [h('div', null, t('chart.nodata'))] : [...data.series].reverse().map(r =>
      h('div', null, h('span', null, swatch(r.color), h('span', { class: 'trunc' }, r.name)), h('b', null, format(r.values[i] ?? 0))));
    if (!none && showTotal && data.series.length > 1) rows.push(h('div', { class: 'sum' }, h('span', null, t('chart.total')), h('b', null, format(total))));
    clear(tip, h('div', { class: 'when' }, date(momentOf(data, i), data.step >= DAY ? { dateStyle: 'medium' } : { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })), rows);
    tip.hidden = false;
    const w = tip.offsetWidth;
    tip.style.left = Math.max(8, x + 14 + w > geo.W - 8 ? x - w - 14 : x + 14) + 'px';
    tip.style.top = Math.max(8, Math.min(40, height - tip.offsetHeight - FOOT)) + 'px';
  }
  function hide() { at = null; tip.hidden = true; cross?.setAttribute('visibility', 'hidden'); }

  const near = e => { const b = svg.getBoundingClientRect(); return Math.max(0, Math.min(geo.n - 1, Math.round((e.clientX - b.left - geo.left) / (geo.W - geo.left) * (geo.n - 1)))); };
  svg.addEventListener('pointermove', e => geo && point(near(e)));
  svg.addEventListener('pointerdown', e => geo && point(near(e)));
  svg.addEventListener('pointerleave', hide);
  svg.addEventListener('blur', hide);
  svg.addEventListener('keydown', e => {
    if (!geo) return;
    const jump = Math.max(1, Math.round(geo.n / 24)), now = at ?? geo.n - 1;
    const to = { ArrowLeft: now - (e.shiftKey ? jump : 1), ArrowRight: now + (e.shiftKey ? jump : 1), Home: 0, End: geo.n - 1 }[e.key];
    if (e.key === 'Escape') return hide();
    if (to === undefined) return undefined;
    e.preventDefault();
    point(Math.max(0, Math.min(geo.n - 1, to)));
    text(live, [...tip.children].map(c => c.innerText.replace(/\n/g, ' ')).join(', '));
    return undefined;
  });
  const ro = new ResizeObserver(draw);
  ro.observe(svg);
  signal?.addEventListener('abort', () => ro.disconnect());
  el.update = next => { data = next; draw(); };
  return el;
}

/** 24 bars, one per hour of the day. */
export function hourBars(hours, label) {
  const max = Math.max(...hours, 0), peak = hours.indexOf(max);
  const read = h('p', { class: 'readout' });
  const say = i => text(read, t('stats.hours_read', { from: `${String(i).padStart(2, '0')}:00`, to: `${String((i + 1) % 24).padStart(2, '0')}:00`, n: num(hours[i], hours[i] < 10 ? 1 : 0) }));
  say(peak);
  const bars = hours.map((v, i) => h('div', {
    class: 'hb' + (i === peak ? ' best' : ''), tabindex: 0, role: 'img',
    'aria-label': `${String(i).padStart(2, '0')}:00, ${num(v, 1)}`,
    onpointerenter: () => say(i), onfocus: () => say(i), onpointerleave: () => say(peak), onblur: () => say(peak),
  }, h('i', { style: { height: `${max ? Math.max(1.5, v / max * 100) : 1.5}%` } })));
  return h('div', null, read, h('div', { class: 'hours', role: 'group', 'aria-label': label }, bars),
    h('div', { class: 'hlab', 'aria-hidden': 'true' }, [0, 6, 12, 18].map(n => h('span', null, `${String(n).padStart(2, '0')}:00`))));
}

/** Ranked horizontal bars with the share as text. */
export function shares(items) {
  const total = items.reduce((a, x) => a + x.value, 0), max = Math.max(...items.map(x => x.value));
  return h('ol', { class: 'shares' }, items.map(x => h('li', null,
    h('span', { class: 'trunc' }, x.name), h('b', null, share(x.value / total)),
    h('i', null, h('i', { style: { width: `${x.value / max * 100}%` } })))));
}
const share = v => new Intl.NumberFormat(locale(), { style: 'percent', maximumFractionDigits: v < 0.1 ? 1 : 0 }).format(v);
