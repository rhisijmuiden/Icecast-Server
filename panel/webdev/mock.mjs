// Mock of the whole panel API with demo data. Node only, no dependencies.
//   node panel/webdev/mock.mjs [port]        then open http://127.0.0.1:8099  (admin / demo-password)
// Scenarios, to see every state:  POST /__mock {"scenario":"new"|"setup"|"down"|"unsupported"|"updatefail"|"updatelost"|"xss"|"empty"|"normal"}
import http from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, join, normalize, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const WEB = join(dirname(fileURLToPath(import.meta.url)), '..', 'web');
const PORT = Number(process.argv[2] || process.env.PORT || 8099);
const HOST = 'stream.voorbeeld.nl';
const CSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; media-src 'self' http: https: blob:";
const now = () => Math.floor(Date.now() / 1000);
const EVIL = '<img src=x onerror="window.__xss=1"><script>window.__xss=1</script>';

const DEMO = [
  ['Radio Noordlicht', '/noordlicht.mp3', 'Mira Holm, Winterlicht', 'MP3', 128, 612, 6 * 86400 + 4 * 3600],
  ['Nachtvorst', '/nachtvorst.opus', 'Kolvik, Onder nul', 'Opus', 160, 388, 19 * 3600 + 720],
  ['Poolkoffie Jazz', '/poolkoffie.ogg', 'Trio Sneeuwuil, Stille haven', 'Vorbis', 192, 201, 2 * 86400 + 7 * 3600],
  ['Haven Nieuws', '/havennieuws.aac', 'Nieuwsbulletin 21:00', 'AAC', 64, 83, 3 * 3600 + 2400],
  ['Dooi FM', '/dooi.mp3', '', 'MP3', 192, 0, 0],
];
let db;
function reset(scenario = 'normal') {
  const conf = (path, name, extra) => ({ path, name, description: '', genre: '', url: '', hidden: false, public: false, maxListeners: 0, fallback: '', fallbackOverride: true, username: '', hasPassword: false, ...extra });
  db = {
    scenario, sessions: db?.sessions || new Set(), user: 'admin', pass: 'demo-password', serverStart: now() - 41 * 86400, down: scenario === 'down', restartAt: 0,
    mounts: [
      conf('/noordlicht.mp3', 'Radio Noordlicht', { description: 'Muziek uit het hoge noorden, dag en nacht', genre: 'Indie', url: 'https://noordlicht.example', public: true, fallback: '/nachtvorst.opus' }),
      conf('/nachtvorst.opus', 'Nachtvorst', { description: 'Elektronisch en koud', genre: 'Ambient', maxListeners: 1000 }),
      conf('/dooi.mp3', 'Dooi FM', { description: 'Proefuitzending', hidden: true, hasPassword: true, username: 'dooi' }),
    ],
    relays: [
      { mount: '/havennieuws.aac', url: 'https://radio.haven.example/nieuws.aac', onDemand: false, username: '', hasPassword: false, metadata: true, live: true },
      { mount: '/fjord.mp3', url: 'http://fjord.example:8000/live.mp3', onDemand: true, username: 'relay', hasPassword: true, metadata: true, live: false },
    ],
    passwords: { admin: { changedAt: now() - 20 * 86400, default: scenario === 'setup' || scenario === 'new' }, source: { changedAt: now() - 3 * 86400, default: scenario === 'setup' || scenario === 'new' }, relay: { changedAt: null, default: false } },
    settings: { hostname: HOST, location: 'Tromsø', adminEmail: 'studio@voorbeeld.nl', maxClients: 2500, maxSources: 20, burstSize: 65536, port: 8000, directory: false },
    mail: {
      enabled: true, host: 'smtp.voorbeeld.nl', port: 587, security: 'starttls', auth: 'auto', username: 'studio@voorbeeld.nl', hasPassword: true, fromName: 'Icecast', fromAddress: 'studio@voorbeeld.nl', replyTo: '', recipients: ['techniek@voorbeeld.nl', 'studio@voorbeeld.nl'], lang: 'nl',
      dkim: { enabled: false, domain: 'voorbeeld.nl', selector: 'icecast', hasKey: false, dnsRecord: '' }, events: { sourceDown: true, sourceUp: true, passwordChanged: true, updateAvailable: false, serverDown: true }, downDelaySeconds: 30,
    },
    backups: ['mount-edit', 'password-source', 'settings', 'relay-add'].map((reason, i) => ({ id: `b${i}`, at: now() - 3600 * (i * i * 9 + 2), reason })),
    info: { version: '1.0.0', core: '2.5.0', channel: 'production', os: 'Debian 13', arch: 'amd64', repo: 'https://github.com/example/icecast', panelStart: now() - 9 * 86400 },
    update: { checkedAt: now() - 7200, current: '1.0.0', latest: '1.1.0', available: true, notes: '## 1.1.0\n\n- Relays can take over song titles\n- The statistics page loads faster\n- Fixes a crash when a listener leaves during a restart', url: 'https://github.com/example/icecast/releases', supported: scenario !== 'unsupported', state: 'idle', errorCode: '' },
    kicked: new Set(), stopped: new Set(), awayUntil: 0,
  };
  if (scenario === 'new' || scenario === 'empty') { db.mounts = []; db.relays = []; db.backups = []; }
  if (scenario === 'xss') {
    db.mounts[0].name = db.mounts[0].description = EVIL; db.relays[0].url = 'https://x.example/' + EVIL; db.update.notes = EVIL; db.update.url = 'javascript:window.__xss=1'; db.info.repo = 'javascript:window.__xss=1';
    db.settings.location = EVIL; db.backups[0].reason = EVIL; db.mail.dkim.dnsRecord = EVIL;
  }
}
reset(process.env.SCENARIO);

const wobble = (i, k) => 1 + 0.05 * Math.sin(i * 1.7 + k) + 0.04 * Math.sin(i * 0.63 + k * 2);
/** Listener curve of demo mount k, x from 0 (oldest) to 1 (now). */
function curve(k, x, i, last) {
  const b = [0.55 + 0.45 * Math.sin(x * 5.2 - 1.9), 0.25 + 0.75 * x ** 2.2, 0.5 + 0.45 * Math.sin(x * 7 + 0.6), 0.35 + 0.65 * Math.exp(-(((x * 4) % 1 - 0.35) ** 2) / 0.02)][k];
  return last ? DEMO[k][5] : Math.max(6, DEMO[k][5] * (b * (1 - x) * 1.1 + x) * wobble(i, k));
}
function overview(req) {
  const fresh = ['new', 'empty'].includes(db.scenario), online = !db.down && Date.now() >= db.restartAt;
  const mounts = fresh ? [] : DEMO.map(([name, path, title, format, bitrate, base, up], k) => {
    const conf = db.mounts.find(m => m.path === path), relay = db.relays.some(r => r.mount === path);
    const live = online && base > 0 && !db.stopped.has(path), evil = db.scenario === 'xss' && k === 0;
    return { path, name: evil ? EVIL : conf?.name || name, description: conf?.description || '', genre: conf?.genre || '', live, relay, configured: !!conf, title: live ? evil ? EVIL : title : '', contentType: 'audio/mpeg', format: live ? format : '', bitrate: live ? bitrate : null,
      listeners: live ? base + Math.round(3 * Math.sin(Date.now() / 4000 + k)) : 0, peak: Math.round(base * 1.08), since: live ? now() - up : null, listenUrl: `http://${req.headers.host}/demo-audio.wav`, spark: Array.from({ length: 24 }, (_, i) => k < 4 ? Math.round(curve(k, i / 23, i * 4, i === 23)) : 0) };
  }).filter(m => m.live || m.configured || db.scenario !== 'normal' || m.path !== '/dooi.mp3');
  for (const c of db.mounts) if (!mounts.some(m => m.path === c.path)) mounts.push({ path: c.path, name: c.name, description: c.description, genre: c.genre, live: false, relay: false, configured: true, title: '', contentType: '', format: '', bitrate: null, listeners: 0, peak: 0, since: null, listenUrl: `http://${HOST}:8000${c.path}`, spark: Array(24).fill(null) });
  if (db.scenario === 'normal') for (const r of db.relays) if (!mounts.some(m => m.path === r.mount)) mounts.push({ path: r.mount, name: r.mount === '/fjord.mp3' ? 'Fjordradio' : '', description: '', genre: '', live: false, relay: true, configured: false, title: '', contentType: '', format: '', bitrate: null, listeners: 0, peak: 12, since: null, listenUrl: `http://${HOST}:8000${r.mount}`, spark: Array(24).fill(null) });
  const total = mounts.reduce((a, m) => a + m.listeners, 0);
  return { online, host: HOST, restartRequired: !!db.restartNeeded, serverStart: db.serverStart, listeners: total, peakToday: fresh ? 0 : 1391, bandwidthKbps: mounts.reduce((a, m) => a + m.listeners * (m.bitrate || 0), 0), sourcesActive: mounts.filter(m => m.live).length, mountsTotal: mounts.length, publicUrl: `http://${HOST}:8000/`, mounts };
}
function stats(range) {
  const [span, step] = { '24h': [86400, 900], '7d': [7 * 86400, 7200], '30d': [30 * 86400, 21600], '365d': [365 * 86400, 86400] }[range] || [86400, 900];
  const n = span / step + 1, to = now(), from = to - span, fresh = ['new', 'empty'].includes(db.scenario);
  // The demo server has existed for 200 days, so a year shows an empty start.
  const known = i => !fresh && (range !== '365d' || i > n * 0.45);
  const wave = i => range === '24h' ? 1 : 0.62 + 0.38 * Math.sin((new Date((from + i * step) * 1000).getHours() - 9) / 24 * 2 * Math.PI) * (step < 86400 ? 1 : 0.3);
  const row = (k, scale = 1) => Array.from({ length: n }, (_, i) => known(i) ? Math.round(curve(k, i / (n - 1), i, i === n - 1) * wave(i) * scale) : null);
  const series = [0, 1, 2, 3].map(k => ({ path: DEMO[k][1], name: db.scenario === 'xss' && !k ? EVIL : DEMO[k][0], values: row(k) }));
  if (range !== '24h') series.push({ path: '*other', name: '', values: row(3, 0.6) });
  const total = Array.from({ length: n }, (_, i) => known(i) ? series.reduce((a, s) => a + s.values[i], 0) : null);
  const bandwidth = total.map(v => v === null ? null : v * 141), some = total.filter(v => v !== null), hoursOf = v => v.reduce((a, x) => a + (x || 0), 0) * step / 3600;
  const top = series.filter(s => s.path !== '*other').map(s => ({ path: s.path, name: s.name, peak: Math.max(...s.values.map(v => v || 0)), average: hoursOf(s.values) / (span / 3600), listenerHours: Math.round(hoursOf(s.values)), trafficBytes: Math.round(hoursOf(s.values) * 3600 * 17000) }));
  return {
    from, to, step, total, series: fresh ? [] : series, bandwidth,
    summary: { peak: Math.max(0, ...some), peakAt: fresh ? null : from + total.indexOf(Math.max(...some)) * step, average: some.reduce((a, b) => a + b, 0) / (some.length || 1), listenerHours: Math.round(hoursOf(total)), trafficBytes: Math.round(hoursOf(total) * 3600 * 17600) },
    topMounts: fresh ? [] : top, countries: fresh ? [] : [['NL', 702], ['BE', 214], ['DE', 131], ['NO', 98], ['GB', 61], ['US', 33], ['SE', 18], ['', 27]].map(([code, listeners]) => ({ code, listeners })),
    agents: fresh ? [] : [['Browser', 611], ['VLC', 240], ['Sonos', 188], ['foobar2000', 97], ['iTunes', 60], ['Winamp', 31], ['Other', 57]].map(([name, listeners]) => ({ name, listeners })),
    hours: Array.from({ length: 24 }, (_, i) => fresh ? 0 : 420 + 380 * Math.sin((i - 9) / 24 * 2 * Math.PI) + (i === 8 ? 260 : 0)),
  };
}
const SONGS = ['Mira Holm - Winterlicht', 'Kolvik - Onder nul', 'Trio Sneeuwuil - Stille haven', 'Fjordlicht - Langzaam', 'Anna Berk - Noordwaarts', 'Kompas - Lange nacht', 'Vlok - Zonder geluid', 'Lumi - Spoor in de sneeuw'];
function titles(sort, mount) {
  if (['new', 'empty'].includes(db.scenario)) return [];
  return [0, 1].flatMap(k => SONGS.map((title, i) => ({ path: DEMO[k][1], name: DEMO[k][0], title: db.scenario === 'xss' ? EVIL + i : title, plays: 1 + (i * 5 + k) % 9, average: DEMO[k][5] * (0.6 + ((i * 3 + k) % 8) / 20), gain: i === 7 ? null : 31.4 - i * 7 - k * 12, peak: DEMO[k][5], lastAt: now() - 900 * (i + 1) })))
    .filter(x => !mount || x.path === mount).sort((a, b) => sort === 'average' ? b.average - a.average : (b.gain ?? -1e9) - (a.gain ?? -1e9));
}
const AGENTS = ['VLC/3.0.21 LibVLC/3.0.21', 'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0', 'Linux UPnP/1.0 Sonos/83.1-61240', 'foobar2000/2.24', 'Lavf/61.7.100'];
const listeners = mount => Array.from({ length: 12 }, (_, i) => ({ id: String(100 + i), ip: i % 4 === 3 ? `2001:db8::${i}a:4f` : `203.0.113.${17 + i * 11}`, agent: db.scenario === 'xss' ? EVIL : AGENTS[i % 5], country: ['NL', 'BE', 'NL', 'DE', 'NO', ''][i % 6], connectedSeconds: 40 + i * i * 911 + Math.floor(Date.now() / 1000) % 1000, tls: i % 2 === 0 })).filter(l => !db.kicked.has(mount + l.id));
const logs = name => Array.from({ length: 200 }, (_, i) => {
  const d = new Date(Date.now() - (200 - i) * 47000).toISOString();
  if (name === 'access') return `203.0.113.${i % 200} - - [${d}] "GET ${DEMO[i % 4][1]} HTTP/1.1" 200 ${i * 48211} "-" "${db.scenario === 'xss' ? EVIL : AGENTS[i % 5]}" ${i * 13}`;
  return `[${d.slice(0, 10)}  ${d.slice(11, 19)}] ${['INFO', 'INFO', 'INFO', 'INFO', 'WARN', 'INFO', 'INFO', 'EROR'][i % 8]} ${['source/source_main', 'connection/_handle_source_request', 'slave/start_relay_stream', 'stats/process_event'][i % 4]} ${['listener count on /noordlicht.mp3 now 612', 'Source logging in at mountpoint "/nachtvorst.opus"', 'Client connected', 'no response from relay fjord.example:8000'][i % 4]}`;
});

function wav() {
  const rate = 8000, n = rate * 20, b = Buffer.alloc(44 + n);
  b.write('RIFF', 0); b.writeUInt32LE(36 + n, 4); b.write('WAVEfmt ', 8); b.writeUInt32LE(16, 16); b.writeUInt16LE(1, 20); b.writeUInt16LE(1, 22); b.writeUInt32LE(rate, 24); b.writeUInt32LE(rate, 28); b.writeUInt16LE(1, 32); b.writeUInt16LE(8, 34); b.write('data', 36); b.writeUInt32LE(n, 40);
  for (let i = 0; i < n; i++) b[44 + i] = 128 + 20 * Math.sin(i / rate * 440 * 2 * Math.PI);
  return b;
}
const AUDIO = wav();
class Fail extends Error { constructor(status, code, field, detail) { super(code); Object.assign(this, { status, code, field, detail }); } }
const needCurrent = b => { if (b.currentPassword !== db.pass) throw new Fail(422, 'invalid', 'currentPassword'); };
const backup = reason => { db.backups.unshift({ id: 'b' + Date.now(), at: now(), reason }); db.backups.length = Math.min(30, db.backups.length); };
const strip = ({ password, clearPassword, ...rest }, old) => ({ ...old, ...rest, hasPassword: !clearPassword && (!!password || !!old?.hasPassword) });
const setup = () => Object.values(db.passwords).some(p => p.default);
// updatefail: refused before anything was installed, so the panel never restarts. updatelost: it restarts, but with the old version.
const updating = () => { if (db.update.state === 'running' && Date.now() > db.awayUntil) { if (db.scenario !== 'updatefail') db.sessions.clear(); if (db.scenario === 'updatelost') Object.assign(db.update, { state: 'failed', errorCode: 'install_failed' }); else if (db.scenario === 'updatefail') Object.assign(db.update, { state: 'failed', errorCode: 'verify_failed' }); else { db.info.version = db.update.current = db.update.latest; Object.assign(db.update, { state: 'done', available: false }); } } };

const ROUTES = {
  'POST /login': (b, q, req, res) => { if (b.user !== db.user || b.password !== db.pass) throw new Fail(401, 'unauthorized'); const id = Math.random().toString(36).slice(2); db.sessions.add(id); res.setHeader('Set-Cookie', `icp_session=${id}; HttpOnly; SameSite=Strict; Path=/`); },
  'POST /logout': (b, q, req) => { db.sessions.delete(sid(req)); },
  'GET /session': () => ({ user: db.user, host: db.settings.hostname, version: db.info.version, setupNeeded: setup(), restartRequired: !!db.restartNeeded }),
  'GET /overview': (b, q, req) => overview(req),
  'GET /stats': (b, q) => stats(q.get('range')),
  'GET /titles': (b, q) => ({ titles: titles(q.get('sort'), q.get('mount')) }),
  'GET /mounts/listeners': (b, q) => ({ listeners: listeners(q.get('mount')) }),
  'POST /mounts/kick-listener': b => { db.kicked.add(b.mount + b.id); },
  'POST /mounts/kick-source': b => { db.stopped.add(b.mount); },
  'GET /mounts': () => ({ mounts: db.mounts }),
  'POST /mounts': b => { if (db.mounts.some(m => m.path === b.path)) throw new Fail(409, 'exists', 'path'); backup('mount-add'); db.mounts.push(strip(b)); return [201]; },
  'PUT /mounts': b => { const i = db.mounts.findIndex(m => m.path === b.path); if (i < 0) throw new Fail(404, 'not_found'); backup('mount-edit'); db.mounts[i] = strip(b, db.mounts[i]); },
  'DELETE /mounts': (b, q) => { backup('mount-delete'); db.mounts = db.mounts.filter(m => m.path !== q.get('mount')); },
  'GET /relays': () => ({ relays: db.relays }),
  'POST /relays': b => { if (db.relays.some(r => r.mount === b.mount)) throw new Fail(409, 'exists', 'mount'); backup('relay-add'); db.relays.push({ ...strip(b), live: false }); return [201]; },
  'PUT /relays': b => { const i = db.relays.findIndex(r => r.mount === b.mount); if (i < 0) throw new Fail(404, 'not_found'); if (db.relays[i].hasPassword && !b.password && !b.clearPassword && new URL(b.url).origin !== new URL(db.relays[i].url).origin) throw new Fail(422, 'password_again', 'password'); backup('relay-edit'); db.relays[i] = strip(b, db.relays[i]); },
  'DELETE /relays': (b, q) => { backup('relay-delete'); db.relays = db.relays.filter(r => r.mount !== q.get('mount')); },
  'POST /relays/test': async b => { await new Promise(r => setTimeout(r, 300)); if (/fail/.test(b.url)) throw new Fail(502, 'connect_failed', undefined, 'dial tcp: connection refused'); return { ok: true, contentType: 'audio/ogg', format: 'Opus', bitrate: 128, name: 'Poolcirkel' }; },
  'GET /passwords': () => ({ adminUser: db.user, items: db.passwords }),
  'PUT /passwords': b => { needCurrent(b); if (!b.password || b.password.length < 10) throw new Fail(422, 'invalid', 'password'); backup('password-' + b.kind); db.passwords[b.kind] = { changedAt: now(), default: false }; if (b.kind === 'admin') db.pass = b.password; },
  'PUT /admin-user': b => { needCurrent(b); backup('admin-user'); db.user = b.user; },
  'GET /settings': () => db.settings,
  'PUT /settings': b => { backup('settings'); const restartRequired = b.port !== db.settings.port ; Object.assign(db.settings, b); db.restartNeeded ||= restartRequired; return { restartRequired }; },
  'GET /mail': () => db.mail,
  'PUT /mail': ({ password, ...b }) => { if (db.mail.hasPassword && !password && b.host !== undefined && b.host !== db.mail.host) throw new Fail(422, 'password_again', 'password'); db.mail = { ...db.mail, ...b, hasPassword: !!password || db.mail.hasPassword, dkim: { ...db.mail.dkim, ...b.dkim } }; },
  'POST /mail/test': b => { if (/fail/.test(b.to)) throw new Fail(502, 'smtp_failed', undefined, '535 5.7.8 Authentication failed'); },
  'POST /mail/dkim': b => { const dnsRecord = 'v=DKIM1; k=rsa; p=' + 'MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA'.repeat(8); Object.assign(db.mail.dkim, b, { hasKey: true, dnsRecord }); return { dnsRecord }; },
  'GET /backups': () => ({ items: db.backups }),
  'POST /backups/restore': b => { needCurrent(b); backup('restore'); db.restartNeeded = true; return { restartRequired: true }; },
  'POST /backup/export': (b, q, req, res) => { needCurrent(b); res.setHeader('Content-Disposition', 'attachment; filename="icecast-backup.json"'); return { format: 'icecast-panel-backup', settings: db.settings }; },
  'POST /backup/import': b => { needCurrent(b); if (/exec/.test(b.icecastXml)) throw new Fail(422, 'exec_event'); if (b.format !== 'icecast-panel-backup') throw new Fail(422, 'invalid'); db.restartNeeded = true; return { restartRequired: true }; },
  'GET /logs': (b, q) => ({ lines: ['new', 'empty'].includes(db.scenario) ? [] : logs(q.get('name')).slice(-Number(q.get('lines') || 200)) }),
  'GET /info': () => ({ ...db.info, uptime: now() - db.serverStart, panelUptime: now() - db.info.panelStart }),
  'GET /update': () => db.update,
  'POST /update/check': () => { db.update.checkedAt = now(); return db.update; },
  'PUT /update/channel': b => { db.info.channel = b.channel; Object.assign(db.update, { checkedAt: now(), latest: b.channel === 'test' ? '1.2.0-test.3' : '1.1.0', available: true, state: 'idle', errorCode: '' }); return db.update; },
  'POST /update/install': () => { db.update.state = 'running'; db.awayUntil = Date.now() + 5000; return [202]; },
  'POST /restart': () => { db.down = false; db.restartNeeded = false; db.restartAt = Date.now() + 2500; db.serverStart = now() + 2; return [202]; },
};
const sid = req => /icp_session=(\w+)/.exec(req.headers.cookie || '')?.[1];
const TYPES = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8', '.svg': 'image/svg+xml', '.woff2': 'font/woff2', '.txt': 'text/plain' };

http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://x'), path = decodeURIComponent(url.pathname);
  res.setHeader('Content-Security-Policy', CSP);
  const json = (status, data) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(data === undefined ? '' : JSON.stringify(data)); };
  let raw = '';
  for await (const part of req) raw += part;
  if (path === '/__mock') { reset(JSON.parse(raw || '{}').scenario); return json(200, { scenario: db.scenario }); }
  if (path === '/demo-audio.wav') { res.writeHead(200, { 'Content-Type': 'audio/wav', 'Content-Length': AUDIO.length }); return res.end(AUDIO); }
  if (path.startsWith('/api/')) {
    try {
      const route = path.slice(4);
      updating();
      if (db.scenario !== 'updatefail' && db.update.state === 'running' && Date.now() < db.awayUntil && Date.now() > db.awayUntil - 3500) return req.socket.destroy();   // the panel is away
      if (req.method !== 'GET' && req.headers['x-panel'] !== '1') throw new Fail(403, 'csrf');
      if (route !== '/login' && !db.sessions.has(sid(req))) throw new Fail(401, 'unauthorized');
      if (route === '/listen') { res.writeHead(200, { 'Content-Type': 'audio/wav', 'Content-Length': AUDIO.length }); return res.end(AUDIO); }
      if (route === '/stats.csv') { res.writeHead(200, { 'Content-Type': 'text/csv', 'Content-Disposition': 'attachment; filename="listeners.csv"' }); return res.end('time,total\n'); }
      const fn = ROUTES[`${req.method} ${route}`];
      if (!fn) throw new Fail(404, 'not_found');
      const out = await fn(raw ? JSON.parse(raw) : {}, url.searchParams, req, res);
      if (Array.isArray(out)) return json(out[0], out[1]);
      return out === undefined ? json(204) : json(200, out);
    } catch (e) {
      if (!e.status) console.error(e);
      return json(e.status || 500, { error: { code: e.code || 'internal', field: e.field }, errorDetail: e.detail });
    }
  }
  try {
    const file = join(WEB, normalize(path === '/' ? '/index.html' : path));
    const data = await readFile(file);
    res.writeHead(200, { 'Content-Type': TYPES[extname(file)] || 'application/octet-stream', 'Cache-Control': 'no-store' });
    return res.end(data);
  } catch { res.writeHead(404); return res.end(); }
}).listen(PORT, '127.0.0.1', () => console.log(`mock panel on http://127.0.0.1:${PORT} (admin / demo-password)`));
