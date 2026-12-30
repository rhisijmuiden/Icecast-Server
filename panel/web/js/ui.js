// Shared pieces of the interface: buttons, fields, forms, dialogs, messages.
import { h, s, icon, solid, clear, text, PLAY, STOP } from './dom.js';
import { t } from './i18n.js';
import { player } from './player.js';

let uid = 0;
export const nextId = () => 'f' + ++uid;

export const btn = (label, onclick, props) => h('button', { type: 'button', class: 'btn', onclick, ...props }, label);
export const pill = (label, onclick, props) => h('button', { type: 'button', class: 'pill', onclick, ...props }, label);
export const plink = (label, href, props) => h('a', { class: 'pill', href, ...props }, label);

/* ---------- messages ---------- */
const toasts = h('div', { class: 'toasts', role: 'status', 'aria-live': 'polite', popover: 'manual' });
document.body.append(toasts);
export function toast(message, kind = 'good') {
  const el = h('div', { class: `toast ${kind}` }, icon(kind === 'good' ? 'check' : 'warn'), h('span', null, message));
  toasts.append(el);
  while (toasts.children.length > 2) toasts.firstChild.remove();
  // Open again each time, so a message also shows above an open dialog.
  if (toasts.matches(':popover-open')) toasts.hidePopover();
  toasts.showPopover();
  setTimeout(() => { el.remove(); if (!toasts.children.length && toasts.matches(':popover-open')) toasts.hidePopover(); }, kind === 'good' ? 5000 : 9000);
}
/** Inline message with an icon: good, warn or bad. */
export const note = (kind, ...content) => h('div', { class: `note ${kind}`, role: kind === 'bad' ? 'alert' : null },
  icon(kind === 'good' ? 'check' : kind === 'info' ? 'info' : 'warn'), h('div', null, content));
export const empty = (title, body, action) => h('div', { class: 'empty' }, h('b', null, title), h('p', null, body), action);

/** Run an action from a button: blocks double clicks and shows errors as a message. */
export async function busy(button, fn) {
  if (button.getAttribute('aria-busy') === 'true') return undefined;
  button.setAttribute('aria-busy', 'true');
  try { return await fn(); } catch (e) { if (e.name !== 'AbortError') toast(errorText(e), 'bad'); return undefined; } finally { button.removeAttribute('aria-busy'); }
}
export function errorText(e) {
  if (!e.code) { console.error(e); return t('err.internal'); }
  return e.detail ? `${e.text} ${t('err.detail', { detail: e.detail })}` : e.text;
}

/* ---------- copy ---------- */
export async function copy(value) {
  try { await navigator.clipboard.writeText(value); } catch {
    // The clipboard API needs https; panels on a local network often have none.
    const area = h('textarea', { class: 'sr', readonly: true });
    area.value = value;
    (document.querySelector('dialog[open]') || document.body).append(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    if (!ok) return toast(t('copy.failed'), 'bad');
  }
  toast(t('copy.done'));
}
export const copyBtn = (value, what) => h('button', {
  type: 'button', class: 'linkbtn', 'aria-label': t('copy.what', { what }), onclick: () => copy(typeof value === 'function' ? value() : value),
}, t('copy'));
/** Label, value and copy button on one line. */
export const copyRow = (label, value, hint) => h('div', { class: 'copyrow' },
  h('span', { class: 'k' }, label), h('span', { class: 'v' }, value, hint && h('small', null, hint)), hint && !value ? null : copyBtn(value, label));

/* ---------- fields ---------- */
/** One labelled form control. The element carries .input and .error(message). */
export function field({ name, label, hint, type = 'text', value, options, suffix, action, wide, ...props }) {
  const id = nextId(), hintId = id + 'h', errId = id + 'e';
  const common = { id, name, 'aria-describedby': `${hint ? hintId + ' ' : ''}${errId}`, value: value ?? '', ...props };
  let input;
  if (options) input = h('select', common, options.map(([v, l]) => h('option', { value: v }, l)));
  else if (type === 'textarea') input = h('textarea', { rows: 3, ...common });
  else input = h('input', { type, autocomplete: 'off', spellcheck: 'false', ...common });
  const err = h('span', { class: 'err', id: errId });
  const el = h('div', { class: 'field' + (wide ? ' wide' : '') },
    h('label', { for: id }, label),
    h('span', { class: 'in' }, input, suffix && h('span', { class: 'suf' }, suffix), action),
    err, hint && h('small', { id: hintId }, hint));
  el.input = input;
  el.error = message => {
    text(err, message || '');
    if (message) input.setAttribute('aria-invalid', 'true'); else input.removeAttribute('aria-invalid');
  };
  input.addEventListener('input', () => el.error(''));
  return el;
}
export function check({ name, label, hint, checked, ...props }) {
  const id = nextId();
  const input = h('input', { type: 'checkbox', id, name, checked: !!checked, 'aria-describedby': hint ? id + 'h' : null, ...props });
  const el = h('div', { class: 'check' }, input, h('div', null, h('label', { for: id }, label), hint && h('small', { id: id + 'h' }, hint)));
  el.input = input;
  el.error = message => message && toast(message, 'bad');
  return el;
}
export function passwordField(opts) {
  const show = h('button', { type: 'button', class: 'linkbtn', 'aria-pressed': 'false' }, t('pw.show'));
  const el = field({ type: 'password', autocomplete: 'new-password', ...opts, action: show });
  show.addEventListener('click', () => {
    const on = el.input.type === 'password';
    el.input.type = on ? 'text' : 'password';
    show.setAttribute('aria-pressed', on);
    text(show, t(on ? 'pw.hide' : 'pw.show'));
  });
  return el;
}

/** Form that sends itself with `submit`, and puts server errors next to the right field. */
export function form({ fields, submit, className = 'form' }, ...kids) {
  const summary = h('div', { 'aria-live': 'polite' });
  const el = h('form', { class: className, novalidate: true }, kids, summary);
  el.fail = e => {
    if (e.name === 'AbortError') return;
    const target = e.field && fields[e.field.replace(/^dkim\./, '')];
    const message = target && (e.code === 'invalid' || e.code === 'exists') ? fieldError(e) : errorText(e);
    if (target) {
      const closed = target.closest('details:not([open])');
      if (closed) closed.open = true;
      target.error(message);
      target.input.focus();
    } else clear(summary, note('bad', message));
  };
  el.addEventListener('submit', async ev => {
    ev.preventDefault();
    const button = ev.submitter || el.querySelector('[type=submit]');
    if (button?.getAttribute('aria-busy') === 'true') return;
    clear(summary);
    Object.values(fields).forEach(f => f.error && f.input.type !== 'checkbox' && f.error(''));
    button?.setAttribute('aria-busy', 'true');
    try { await submit(ev); } catch (e) { el.fail(e); } finally { button?.removeAttribute('aria-busy'); }
  });
  return el;
}
const fieldError = e => {
  const name = e.field.replace(/^dkim\./, ''), key = `invalid.${name}`;
  return e.code === 'exists' ? t('err.exists') : t(FIELD_ERRORS.has(name) ? key : 'err.invalid');
};
const FIELD_ERRORS = new Set(['path', 'mount', 'url', 'password', 'currentPassword', 'user', 'port', 'hostname', 'adminEmail', 'fromAddress', 'replyTo', 'recipients', 'host', 'domain', 'selector', 'to', 'fallback']);
/** Local check in the same shape as a server error. */
export function invalid(name) { const e = new Error('invalid'); e.code = 'invalid'; e.field = name; e.text = t('err.invalid'); return e; }

/* ---------- dialogs ---------- */
export function dialog(title, build, { wide } = {}) {
  const id = nextId(), opener = document.activeElement;
  const el = h('dialog', { 'aria-labelledby': id, class: wide ? 'wide' : null });
  const close = () => el.close();
  el.addEventListener('close', () => { el.remove(); if (opener?.isConnected) opener.focus(); });
  el.append(h('div', { class: 'dhead' }, h('h2', { id }, title),
    h('button', { type: 'button', class: 'iconbtn', 'aria-label': t('close'), onclick: close }, icon('close'))));
  el.append(build(close, el));
  document.body.append(el);
  el.showModal();
  return el;
}
/** Ask first. `run` does the work and keeps the dialog open when it fails. */
export function confirm({ title, body, action, danger, run, password }) {
  return new Promise(resolve => {
    let done = false;
    const el = dialog(title, close => {
      const fields = {};
      if (password) fields.currentPassword = passwordField({ name: 'currentPassword', label: t('pw.current'), autocomplete: 'current-password' });
      return form({
        fields,
        submit: async () => {
          const current = fields.currentPassword?.input.value;
          if (password && !current) throw invalid('currentPassword');
          await run(current);
          done = true;
          close();
        },
      }, h('div', { class: 'dbody' }, [body].flat().map(b => b instanceof Node ? b : h('p', null, b))), Object.values(fields),
      h('div', { class: 'actions' }, h('button', { type: 'submit', class: danger ? 'btn danger' : 'btn' }, action), pill(t('cancel'), close)));
    });
    el.addEventListener('close', () => resolve(done));
  });
}

/* ---------- streams ---------- */
export const state = live => h('span', { class: live ? 'live' : 'off' }, t(live ? 'live' : 'offline'));
/** Play or stop button that follows the one shared player. */
export function playBtn(get) {
  const el = h('button', { type: 'button', class: 'play' });
  let shown = null;
  const draw = () => {
    const m = get(), on = player.path === m.path, key = `${on}${m.live}${m.name}${m.path}`;
    if (key === shown) return undefined;
    shown = key;
    el.disabled = !m.live && !on;
    el.setAttribute('aria-label', t(on ? 'player.stop_name' : 'player.play_name', { name: m.name || m.path }));
    return clear(el, solid(on ? STOP : PLAY));
  };
  // Off the page means the screen was left: stop following the player.
  const stop = player.on(() => (el.isConnected ? draw() : stop()));
  el.addEventListener('click', () => { const m = get(); if (player.path === m.path) player.stop(); else player.play(m); });
  el.draw = draw;
  draw();
  return el;
}
/** Sparkline of the last 24 hours. */
export function spark(values, color) {
  const v = (values || []).map(n => n || 0), max = Math.max(...v, 0);
  if (!max || v.length < 2) return s('svg', { class: 'sp2', viewBox: '0 0 120 34', 'aria-hidden': 'true' });
  const d = v.map((n, i) => `${i ? 'L' : 'M'}${(i * 118 / (v.length - 1) + 1).toFixed(1)} ${(31 - 28 * n / max).toFixed(1)}`).join('');
  return s('svg', { class: 'sp2', viewBox: '0 0 120 34', 'aria-hidden': 'true' }, s('path', { d, fill: 'none', stroke: color, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }));
}
export const swatch = color => h('i', { class: 'sw', style: { background: color } });
/** Section with a heading and optional buttons on the right. */
export const section = (title, actions, ...kids) => h('section', { class: 'sec' }, h('div', { class: 'row1' }, h('h2', null, title), actions), kids);
/** Table that turns into stacked rows on a phone. cols: [label, cell(row), class] */
export function table(caption, cols, rows) {
  return h('table', { class: 'rt' }, h('caption', { class: 'sr' }, caption),
    h('thead', null, h('tr', null, cols.map(c => h('th', { scope: 'col', class: c[2] }, c[0] || h('span', { class: 'sr' }, t('actions')))))),
    h('tbody', null, rows.map(r => h('tr', null, cols.map(c => h('td', { class: c[2], 'data-l': c[0] }, c[1](r)))))));
}
