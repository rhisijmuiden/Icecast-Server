import { h, clear } from '../dom.js';
import { t } from '../i18n.js';
import { get } from '../api.js';
import { field, empty, copy, pill, busy, errorText, toast } from '../ui.js';

export default async function logs(root, { signal, every, args }) {
  const tabs = ['error', 'access'], name = tabs.includes(args[0]) ? args[0] : 'error';
  let lines = [], key = '';
  const box = h('ol', { class: 'log', tabindex: 0, 'aria-label': t('logs.' + name) });
  const wrap = h('div', { class: 'logbox' }, box);
  const nav = h('div', { class: 'seg', role: 'group', 'aria-label': t('logs.which') }, tabs.map(k => h('a', { href: `#/logs/${k}`, 'aria-current': k === name ? 'true' : null }, t('logs.' + k))));
  const count = field({ name: 'lines', label: t('logs.count'), value: '200', options: [['200', '200'], ['500', '500'], ['1000', '1000']] });
  const find = field({ name: 'find', label: t('logs.find'), type: 'search', placeholder: t('logs.find_hint') });
  const kind = l => /\bEROR\b|\bERROR\b/.test(l) ? 'bad' : /\bWARN\b/.test(l) ? 'warn' : '';
  const draw = () => {
    const words = find.input.value.trim().toLowerCase(), hits = words ? lines.filter(l => l.toLowerCase().includes(words)) : lines;
    const next = JSON.stringify([words, hits]);
    if (next === key) return;
    key = next;
    const atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < 40;
    if (!hits.length) { clear(box); clear(wrap, empty(t(words ? 'logs.no_hits' : 'logs.none_title'), t(words ? 'logs.no_hits_body' : 'logs.none_body'))); return; }
    clear(box, hits.map(l => h('li', { class: name === 'error' ? kind(l) : '' }, l)));
    if (!box.isConnected) clear(wrap, box);
    if (atEnd) box.scrollTop = box.scrollHeight;
  };
  const load = async () => { lines = (await get(`/logs?name=${name}&lines=${count.input.value}`, { signal })).lines; draw(); };
  count.input.addEventListener('change', () => load().catch(e => toast(errorText(e), 'bad')));
  find.input.addEventListener('input', draw);
  const refresh = pill(t('logs.refresh'), () => busy(refresh, load));
  await load();
  root.append(h('p', { class: 'lead' }, t(name === 'error' ? 'logs.error_help' : 'logs.access_help')),
    h('div', { class: 'filters' }, nav, find, count, refresh, pill(t('logs.copy'), () => copy(lines.join('\n')))), h('div', { class: 'sec tight' }, wrap));
  requestAnimationFrame(() => { box.scrollTop = box.scrollHeight; });
  every(10000, () => { const s = getSelection(); if (s.isCollapsed) load().catch(() => {}); });
}
