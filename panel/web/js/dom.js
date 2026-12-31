// DOM building. Everything that reaches the page goes through text nodes and
// attributes; there is deliberately no way to pass markup. Stream titles, user
// agents and server names are written by strangers.
const SVG = 'http://www.w3.org/2000/svg';
const URL_ATTR = new Set(['href', 'src', 'action']);

/** True for relative addresses and http(s); false for javascript:, data: and the like. */
export function safeUrl(value) {
  try { return ['http:', 'https:'].includes(new URL(value, location.href).protocol); } catch { return false; }
}

function apply(el, props) {
  for (const [key, value] of Object.entries(props || {})) {
    if (value === null || value === undefined || value === false) continue;
    if (key.startsWith('on')) el.addEventListener(key.slice(2), value);
    else if (key === 'style') for (const [n, v] of Object.entries(value)) el.style.setProperty(n, v);
    else if (key === 'value' || key === 'checked') el[key] = value;
    else if (URL_ATTR.has(key) && !safeUrl(value)) continue;
    else el.setAttribute(key, value === true ? '' : String(value));
  }
}
function append(el, kids) {
  for (const kid of kids.flat(Infinity)) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
}
export function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  append(el, kids);          // options must exist before a select gets its value
  apply(el, props);
  return el;
}
export function s(tag, props, ...kids) {
  const el = document.createElementNS(SVG, tag);
  apply(el, props);
  append(el, kids);
  return el;
}
/** Set text only when it changed: no flicker, and selections survive a refresh. */
export function text(el, value) {
  const next = String(value ?? '');
  if (el.textContent !== next) el.textContent = next;
}
export function clear(el, ...kids) { el.replaceChildren(); append(el, kids); return el; }

/** Keyed list: keeps existing rows and only updates what changed. */
export function keyed(parent, key, create) {
  const rows = new Map();
  return items => {
    const seen = new Set();
    items.forEach((item, i) => {
      const id = key(item);
      seen.add(id);
      let row = rows.get(id);
      if (!row) rows.set(id, row = create(item));
      row.update(item);
      if (parent.children[i] !== row.el) parent.insertBefore(row.el, parent.children[i] || null);
    });
    for (const [id, row] of rows) if (!seen.has(id)) { row.el.remove(); rows.delete(id); }
  };
}

const ICONS = {
  overview: 'M3 17V9M8 17V4M13 17v-6M18 17V7',
  stats: 'M2 14l5-6 4 4 7-9',
  mounts: 'M3 5h14M3 10h14M3 15h14',
  website: 'M7 5l-5 5 5 5M13 5l5 5-5 5',
  passwords: 'M5 9V6a5 5 0 0110 0v3M4 9h12v8H4z',
  relays: 'M4 10a2 2 0 100-.1M16 4a2 2 0 100-.1M16 16a2 2 0 100-.1M7 9l6-4M7 11l6 4',
  mail: 'M2 5h16v11H2zM2 6l8 6 8-6',
  settings: 'M3 6h8M15 6h2M3 14h2M9 14h8M13 4v4M7 12v4',
  logs: 'M5 3h7l4 4v10H5zM8 10h5M8 13h5',
  info: 'M10 9v6M10 5.5v.5M18 10a8 8 0 11-16 0 8 8 0 0116 0z',
  menu: 'M3 5h14M3 10h14M3 15h14',
  close: 'M5 5l10 10M15 5L5 15',
  back: 'M12 4l-6 6 6 6',
  check: 'M4 10.5l4 4 8-9',
  warn: 'M10 3l8 14H2zM10 8v4M10 14.500v.1',
};
export const icon = name => s('svg', {
  viewBox: '0 0 20 20', class: 'ic', 'aria-hidden': 'true', fill: 'none', stroke: 'currentColor',
  'stroke-width': 2, 'stroke-linecap': 'round', 'stroke-linejoin': 'round',
}, s('path', { d: ICONS[name] }));
export const solid = d => s('svg', { viewBox: '0 0 20 20', width: 18, height: 18, 'aria-hidden': 'true', fill: 'currentColor' }, s('path', { d }));
export const PLAY = 'M5 3l13 7-13 7z';
export const STOP = 'M4 4h12v12H4z';
