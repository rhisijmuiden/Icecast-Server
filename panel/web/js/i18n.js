import en from './lang/en.js';
import nl from './lang/nl.js';
import { local } from './store.js';

const DICT = { en, nl };
export const LANGS = { en: 'English', nl: 'Nederlands' };
const LOCALE = { en: 'en-GB', nl: 'nl-NL' };
let lang = DICT[local.get('lang')] ? local.get('lang') : 'en';   // English unless chosen, never guessed

export const missing = new Set();                                  // read by the test run
export const getLang = () => lang;
export const locale = () => LOCALE[lang];
export function setLang(next) { lang = next; local.set('lang', next); }
export const has = key => key in DICT[lang];

/** Translate. {name} placeholders are filled from vars. */
export function t(key, vars) {
  let out = DICT[lang][key];
  if (out === undefined) { missing.add(lang + ':' + key); out = DICT.en[key] ?? key; }
  return vars ? out.replace(/\{(\w+)\}/g, (_, k) => vars[k] ?? '') : out;
}
/** Plural: picks key.one or key.other; {n} is the formatted number. */
export const tn = (key, n) => t(`${key}.${n === 1 ? 'one' : 'other'}`, { n: num(n) });

export const num = (n, digits = 0) => n === null || n === undefined ? '-' : new Intl.NumberFormat(locale(), { maximumFractionDigits: digits }).format(n);
export const date = (unix, opts = { dateStyle: 'medium', timeStyle: 'short' }) => new Intl.DateTimeFormat(locale(), opts).format(unix * 1000);
export function ago(unix) {
  const d = unix - Date.now() / 1000, f = new Intl.RelativeTimeFormat(locale(), { numeric: 'auto' });
  for (const [unit, size] of [['year', 31536e3], ['month', 2592e3], ['week', 604800], ['day', 86400], ['hour', 3600], ['minute', 60]]) {
    if (Math.abs(d) >= size) return f.format(Math.round(d / size), unit);
  }
  return f.format(0, 'second');
}
/** 6d 4h, 19h 12m, 3m, 12s */
export function duration(sec) {
  sec = Math.max(0, Math.round(sec || 0));
  const d = Math.floor(sec / 86400), hh = Math.floor(sec / 3600) % 24, m = Math.floor(sec / 60) % 60;
  if (d) return `${d}${t('unit.d')} ${hh}${t('unit.h')}`;
  if (hh) return `${hh}${t('unit.h')} ${m}${t('unit.m')}`;
  return m ? `${m}${t('unit.m')}` : `${sec}${t('unit.s')}`;
}
export function uptime(sec) {
  const d = Math.floor((sec || 0) / 86400);
  return d >= 1 ? tn('unit.days', d) : duration(sec);
}
export function rate(kbps) {
  if (kbps === null || kbps === undefined) return '-';
  if (kbps >= 1e6) return `${num(kbps / 1e6, 1)} Gbit/s`;
  return kbps >= 1000 ? `${num(kbps / 1000, kbps < 10000 ? 1 : 0)} Mbit/s` : `${num(kbps)} kbit/s`;
}
export function bytes(n) {
  const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0;
  n = n || 0;
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++; }
  return `${num(n, n < 10 && i ? 1 : 0)} ${units[i]}`;
}
export function country(code) {
  if (!code || !/^[A-Za-z]{2}$/.test(code)) return t('country.unknown');
  try { return new Intl.DisplayNames(locale(), { type: 'region' }).of(code.toUpperCase()); } catch { return code; }
}
