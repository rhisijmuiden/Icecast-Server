import { t, has, duration } from './i18n.js';

// Relative, so the panel also works behind a reverse proxy in a subfolder.
const BASE = 'api';
export const hooks = { unauthorized() {}, reachable() {} };

export class ApiError extends Error {
  constructor(status, err = {}, detail = '') {
    super(err.code || 'internal');
    this.status = status;
    this.code = err.code || (status ? 'internal' : 'offline');
    this.field = err.field;
    this.detail = detail;
    this.retryAfter = err.retryAfter;
  }
  /** Readable, translated message. */
  get text() {
    if (this.code === 'rate_limited' && this.retryAfter) return t('err.rate_limited_for', { time: duration(this.retryAfter) });
    return t(has('err.' + this.code) ? 'err.' + this.code : 'err.internal');
  }
}

export async function api(method, path, body, { signal, quiet } = {}) {
  const headers = {};
  if (method !== 'GET') headers['X-Panel'] = '1';
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  let res;
  try {
    res = await fetch(BASE + path, { method, headers, signal, cache: 'no-store', credentials: 'same-origin', body: body === undefined ? undefined : JSON.stringify(body) });
  } catch (e) {
    if (e.name === 'AbortError') throw e;
    if (!quiet) hooks.reachable(false);
    throw new ApiError(0, { code: 'offline' });
  }
  const data = await res.json().catch(() => null);
  // A proxy that answers for a stopped panel sends 502 without our JSON.
  if (!quiet) hooks.reachable(res.ok || !!data);
  if (res.ok) return data;
  if (res.status === 401 && path !== '/login') hooks.unauthorized();
  const err = { code: data ? undefined : 'offline', ...data?.error };
  err.retryAfter = Number(err.retryAfter ?? data?.retryAfter ?? res.headers.get('Retry-After')) || undefined;
  throw new ApiError(res.status, err, data?.errorDetail || data?.error?.errorDetail || '');
}
export const get = (path, opts) => api('GET', path, undefined, opts);
export const post = (path, body = {}, opts) => api('POST', path, body, opts);
export const put = (path, body, opts) => api('PUT', path, body, opts);
export const del = (path, opts) => api('DELETE', path, undefined, opts);
export const link = path => BASE + path;
export const q = encodeURIComponent;
