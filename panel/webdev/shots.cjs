// Browser check of every screen: console errors, overflow, contrast,
// control names, missing translations, XSS, and the main flows.
//   NODE_PATH=$(npm root -g) node panel/webdev/shots.cjs [baseUrl] [outDir] [--quick]
const { chromium } = require('playwright');
const { mkdirSync, readFileSync, readdirSync } = require('fs');
const { join } = require('path');
const args = process.argv.slice(2).filter(a => !a.startsWith('--'));
const BASE = args[0] || 'http://127.0.0.1:8099', OUT = args[1] || '/tmp/panel-shots', QUICK = process.argv.includes('--quick');
const USER = process.env.PANEL_USER || 'admin', PASS = process.env.PANEL_PASS || 'demo-password';
const SCREENS = ['overview', 'mount/%2Fnoordlicht.mp3', 'stats', 'mounts', 'mounts/new', 'mounts/edit/%2Fnoordlicht.mp3', 'relays', 'website', 'passwords', 'mail', 'settings', 'logs', 'info'];
const problems = [];
mkdirSync(OUT, { recursive: true });

async function open(browser, { theme = 'light', lang = 'en', width = 1440, height = 900, login = true } = {}) {
  const ctx = await browser.newContext({ viewport: { width, height }, timezoneId: 'Europe/Amsterdam', permissions: ['clipboard-read', 'clipboard-write'] });
  await ctx.addInitScript(([t, l]) => { if (!localStorage.getItem('icp.theme')) { localStorage.setItem('icp.theme', JSON.stringify(t)); localStorage.setItem('icp.lang', JSON.stringify(l)); } }, [theme, lang]);
  const page = await ctx.newPage();
  page.tag = `${theme}-${lang}-${width}`;
  page.quiet = false;
  page.on('console', m => { if (m.type() === 'error' && !page.quiet && !/401|ERR_|status of (409|422|502)/.test(m.text())) problems.push(`${page.tag}: console: ${m.text()}`); });
  page.on('pageerror', e => problems.push(`${page.tag}: ${e.message}`));
  await page.goto(BASE);
  await page.waitForSelector('.login form');
  if (login) {
    await page.fill('[name=user]', USER); await page.fill('[name=password]', PASS); await page.click('.login [type=submit]');
    await page.waitForSelector('.core');
  }
  return page;
}
async function go(page, hash) {
  await page.evaluate(h => { location.hash = '#/' + h; }, hash);
  await page.waitForTimeout(350);
  await page.waitForFunction(() => document.querySelector('.view .page'));
}
async function audit(page, name) {
  const bad = await page.evaluate(async () => {
    const out = [];
    if (document.documentElement.scrollWidth > innerWidth) out.push('horizontal overflow ' + document.documentElement.scrollWidth);
    for (const el of document.querySelectorAll('#app *')) {
      const r = el.getBoundingClientRect();
      if (r.width && r.right > innerWidth + 1 && el.checkVisibility({ visibilityProperty: true }) && !el.closest('.scroll,.ice,svg,.side,.sr,.skip')) { out.push('sticks out: ' + el.outerHTML.slice(0, 80)); break; }
    }
    const { missing } = await import('./js/i18n.js');
    if (missing.size) out.push('missing keys ' + [...missing]);
    if (window.__xss) out.push('XSS ran');
    // Every control needs a name; ids must be unique.
    for (const el of document.querySelectorAll('button,a[href],input,select,textarea')) {
      if (el.checkVisibility() && !(el.getAttribute('aria-label') || el.textContent.trim() || el.labels?.length || el.getAttribute('aria-hidden'))) out.push('no name: ' + el.outerHTML.slice(0, 90));
    }
    const ids = [...document.querySelectorAll('[id]')].map(e => e.id);
    if (new Set(ids).size !== ids.length) out.push('duplicate id');
    if (!document.querySelector('.pw img')) out.push('no Powered by');
    // Text contrast against the nearest solid background.
    const cv = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
    const rgb = c => { cv.clearRect(0, 0, 1, 1); cv.fillStyle = c; cv.fillRect(0, 0, 1, 1); return cv.getImageData(0, 0, 1, 1).data; };
    const lum = c => { const [r, g, b] = [...c].slice(0, 3).map(v => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; }); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
    const seen = new Set();
    for (const el of document.querySelectorAll('#app *')) {
      if (![...el.childNodes].some(n => n.nodeType === 3 && n.data.trim()) || !el.checkVisibility({ visibilityProperty: true }) || el.closest('svg,.sr,:disabled,.login footer')) continue;
      let p = el, bg;
      while (p && (bg = rgb(getComputedStyle(p).backgroundColor))[3] < 250) p = p.parentElement;
      const a = lum(rgb(getComputedStyle(el).color)), b = lum(bg || [255, 255, 255]), ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
      const size = parseFloat(getComputedStyle(el).fontSize), need = size >= 24 || (size >= 18.6 && getComputedStyle(el).fontWeight >= 700) ? 3 : 4.5;
      const key = `${el.className || el.tagName} ${ratio.toFixed(2)}`;
      if (ratio < need && !seen.has(key)) { seen.add(key); out.push('contrast ' + key); }
    }
    return out;
  });
  bad.forEach(b => problems.push(`${page.tag} ${name}: ${b}`));
}
const shot = (page, name) => page.screenshot({ path: join(OUT, `${name.replace(/\W+/g, '_')}-${page.tag}.png`), fullPage: true });
const scenario = name => fetch(`${BASE}/__mock`, { method: 'POST', body: JSON.stringify({ scenario: name }) });
const expect = (ok, what) => { if (!ok) problems.push('flow: ' + what); };

function sources() {
  const root = join(__dirname, '..', 'web', 'js'), files = readdirSync(root, { recursive: true }).filter(f => f.endsWith('.js')).map(f => [f, readFileSync(join(root, f), 'utf8')]);
  const dict = l => Object.fromEntries([...files.find(f => f[0].endsWith(`${l}.js`) && f[0].startsWith('lang'))[1].matchAll(/^ {2}'([^']+)': '((?:[^'\\]|\\.)*)'/gm)].map(m => [m[1], m[2]]));
  const en = dict('en'), nl = dict('nl');
  for (const k of new Set([...Object.keys(en), ...Object.keys(nl)])) {
    if (!en[k] || !nl[k]) problems.push(`i18n: ${k} is not in both languages`);
    else if (String(en[k].match(/\{\w+\}/g)?.sort()) !== String(nl[k].match(/\{\w+\}/g)?.sort())) problems.push(`i18n: ${k} has other placeholders`);
    if (/\u2014|\u2013/.test(en[k] + nl[k])) problems.push(`i18n: ${k} has a long dash`);
  }
  for (const [f, src] of files) {
    if (/innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\(|new Function|DOMParser|createContextualFragment/.test(src)) problems.push(`${f}: markup from a string`);
    if (f.startsWith('lang')) continue;
    for (const m of src.matchAll(/\bt\('([\w.-]+)'\s*[,)]/g)) if (!en[m[1]]) problems.push(`${f}: unknown key ${m[1]}`);
  }
}

(async () => {
  sources();
  const browser = await chromium.launch({ args: ['--autoplay-policy=no-user-gesture-required'] });
  await scenario('normal');
  const sets = [];
  for (const width of [1440, 390]) for (const theme of ['light', 'dark']) for (const lang of ['en', 'nl']) sets.push({ width, theme, lang, height: width === 390 ? 844 : 900 });
  await Promise.all((QUICK ? [sets[0], sets[7]] : sets).map(async o => {
    const start = await open(browser, { ...o, login: false });
    await audit(start, 'login'); await shot(start, 'login'); await start.context().close();
    const page = await open(browser, o);
    for (const s of SCREENS) { await go(page, s); await audit(page, s); await shot(page, s); }
    if (o.width === 390) {
      await page.click('.menu'); await page.waitForTimeout(300); await page.screenshot({ path: join(OUT, `menu-${page.tag}.png`) });
      await page.setViewportSize({ width: 360, height: 740 });
      await page.keyboard.press('Escape');
      for (const s of SCREENS) { await go(page, s); await audit(page, s + ' (360)'); }
    }
    await page.context().close();
  }));

  if (!process.env.SKIP_FLOWS) await flows(browser);
  await browser.close();
  await scenario('normal');
  console.log(problems.length ? `${problems.length} problems\n${[...new Set(problems)].join('\n')}` : 'all checks passed');
  process.exit(problems.length ? 1 : 0);
})();

async function flows(browser) {
  /* Player: one at a time, survives a change of screen */
  let page = await open(browser);
  const plays = page.locator('.mount .play');
  await plays.nth(0).click();
  await page.waitForSelector('.player:not([hidden])');
  await page.waitForTimeout(600);
  await plays.nth(1).click();
  await page.waitForTimeout(600);
  expect((await page.textContent('.player b')) === 'Nachtvorst', 'player switches to the second mount');
  expect((await page.textContent('.player .what span')).includes('Kolvik'), 'player really plays: ' + await page.textContent('.player .what span'));
  await page.hover('.strata', { position: { x: 700, y: 150 } });
  await page.waitForSelector('.tip:not([hidden])');
  await page.screenshot({ path: join(OUT, 'flow-player-tooltip.png') });
  const node = await page.evaluateHandle(() => document.querySelector('.mount'));
  await page.waitForTimeout(5600);
  expect(await node.evaluate(n => n.isConnected), 'refresh keeps the rows');
  await go(page, 'stats');
  expect(await page.isVisible('.player'), 'player stays on another screen');
  for (const r of ['7d', '30d', '365d']) { await page.check(`[value="${r}"]`, { force: true }); await page.waitForTimeout(300); await audit(page, 'stats ' + r); await shot(page, 'stats-' + r); }
  await page.check('[value="average"]', { force: true }); await page.selectOption('.tfilters select', '/nachtvorst.opus'); await page.waitForTimeout(300);
  expect((await page.locator('.rt').last().locator('tbody tr').allTextContents()).every(x => x.includes('Nachtvorst')), 'titles of one mount');
  await page.selectOption('.tfilters select', ''); await page.click('text=Show all 16');
  expect(await page.locator('.rt').last().locator('tbody tr').count() === 16, 'all titles');
  await page.click('.data summary');
  await page.waitForSelector('.scroll tbody tr');
  await page.focus('.strata'); await page.keyboard.press('ArrowLeft');
  expect(await page.isVisible('.tip'), 'keyboard reads the chart');
  await page.click('.player .play');
  expect(!await page.isVisible('.player'), 'player closes');

  /* Mount details */
  await go(page, 'mount/%2Fnoordlicht.mp3');
  await page.click('td .linkbtn >> nth=0');
  await shot(page, 'dialog-kick');
  await page.click('dialog .danger');
  await page.waitForTimeout(700);
  expect(await page.locator('.rt tbody tr').count() === 11, 'listener is gone');

  /* Add a mount, get encoder settings */
  await go(page, 'mounts/new');
  await page.fill('[name=path]', '/admin/x'); await page.click('.page-form [type=submit]');
  expect(await page.isVisible('.err:not(:empty)'), 'wrong path is refused');
  await page.fill('[name=path]', 'nieuw.mp3'); await page.fill('[name=name]', 'Nieuw'); await page.click('.page-form [type=submit]');
  await page.waitForSelector('dialog[open]'); await page.waitForTimeout(300);
  await shot(page, 'dialog-encoder'); await audit(page, 'encoder dialog');
  await page.click('dialog .copyrow .linkbtn >> nth=1');
  expect((await page.evaluate(() => navigator.clipboard.readText())) === 'stream.voorbeeld.nl', 'copy');
  await page.click('dialog .btn');
  await go(page, 'mounts/edit/%2Fnieuw.mp3'); await page.click('.page-form .danger'); await page.click('dialog .danger'); await page.waitForTimeout(400);
  expect(!(await page.textContent('.view')).includes('/nieuw.mp3'), 'mount deleted');

  /* Relay: failed and working test, then add */
  await go(page, 'relays');
  await page.fill('[name=url]', 'http://fail.example/a.mp3'); await page.click('.card .pill >> nth=0'); await page.waitForSelector('.result .bad');
  await page.fill('[name=url]', 'https://stream.poolcirkel.example:8443/live.opus');
  expect((await page.inputValue('[name=mount]')) === '/live.opus', 'mount is suggested');
  await page.click('.card .pill >> nth=0'); await page.waitForSelector('.result .good'); await shot(page, 'relay-tested');
  await page.click('.card [type=submit]'); await page.waitForTimeout(400);
  expect(await page.locator('.item').count() === 3, 'relay added');

  /* Player for a website: preview plays, code is right and safe */
  await go(page, 'website/%2Fnachtvorst.opus');
  expect(await page.inputValue('[name=color]') === '#0b7285', 'the standard colour is shown');
  await page.click('.ep-play'); await page.waitForSelector('.ep-on');
  await page.check('[value=card]', { force: true }); await page.check('[value=dark]', { force: true }); await page.fill('[name=color]', '#e8b400');
  await page.fill('[name=base]', 'ftp://x'); await page.press('[name=base]', 'Tab');
  expect(await page.isVisible('.err:not(:empty)'), 'wrong server address is refused');
  await page.fill('[name=base]', 'https://radio.example/ice'); await page.press('[name=base]', 'Tab');
  expect(!await page.isVisible('.stage .note'), 'no warning for https');
  await page.waitForTimeout(200); await shot(page, 'website-card'); await audit(page, 'website card');
  await page.click('.sec .btn');
  expect((await page.evaluate(() => navigator.clipboard.readText())) === '<iframe src="https://radio.example/ice/player.html?mount=%2Fnachtvorst.opus&#38;name=Nachtvorst&#38;layout=card&#38;theme=dark&#38;color=e8b400" title="Nachtvorst" width="100%" height="260" style="border:0;border-radius:12px;max-width:360px" loading="lazy"></iframe>', 'code for the website: ' + await page.inputValue('.code'));

  /* Restart bar */
  await go(page, 'settings');
  await page.fill('[name=port]', '8010'); await page.click('.page-form [type=submit]'); await page.click('dialog .btn');
  await page.waitForSelector('.bars .btn'); await shot(page, 'restart-bar');
  await page.click('.bars .btn'); await page.click('dialog .btn'); await page.waitForTimeout(300); await shot(page, 'restarting');
  await page.waitForSelector('.toast.good >> text=again', { timeout: 15000 });
  expect(!await page.isVisible('.bars .note'), 'restart bar goes away');

  /* A backup that would start a program */
  await page.setInputFiles('input[type=file]', { name: 'b.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify({ format: 'icecast-panel-backup', icecastXml: '<event type="exec"/>' })) });
  await page.fill('dialog [name=currentPassword]', 'wrong'); await page.click('dialog .btn'); await page.waitForSelector('dialog >> text=not the current administrator password');
  await page.fill('dialog [name=currentPassword]', PASS); await page.click('dialog .btn'); await page.waitForSelector('dialog >> text=starts a program'); await shot(page, 'import-exec'); await audit(page, 'import exec');
  await page.keyboard.press('Escape');
  await page.click('text=Download backup'); await page.fill('dialog [name=currentPassword]', PASS); await shot(page, 'export');
  const [dl] = await Promise.all([page.waitForEvent('download'), page.click('dialog .btn')]);
  expect(/^icecast-backup-\d{4}-\d\d-\d\d\.json$/.test(dl.suggestedFilename()), 'export downloads a file');

  /* Mail */
  await go(page, 'mail');
  await page.fill('[name=to]', 'fail@x.nl'); await page.click('text=Send test mail'); await page.waitForSelector('.card .note.bad');
  await page.click('summary:has-text("DKIM")'); await page.click('text=Create key'); await page.waitForTimeout(300); await shot(page, 'mail-dkim'); await audit(page, 'mail dkim');
  await page.context().close();

  /* Default password */
  await scenario('setup');
  page = await open(browser);
  await shot(page, 'setup-overview');
  await go(page, 'passwords');
  await shot(page, 'setup-passwords');
  for (const n of [0, 1]) {
    const card = page.locator('.pwcard').nth(n);
    await card.getByText('Generate').click();
    if (!n) await shot(page, 'password-generated');
    const value = await card.locator('input').inputValue();
    expect(value.length > 18, 'generated ' + value);
    await card.locator('.btn').click();
    if (!n) { await page.fill('dialog input', 'wrong'); await page.click('dialog [type=submit]'); await page.waitForSelector('dialog .err:not(:empty)'); await shot(page, 'password-dialog'); }
    await page.fill('dialog input', n ? page.newPass : 'demo-password'); await page.click('dialog [type=submit]');
    await page.waitForSelector('dialog', { state: 'detached' });
    if (!n) page.newPass = value;
    await page.waitForTimeout(300);
  }
  expect(!await page.isVisible('.bars .note'), 'setup banner goes away');
  await page.context().close();

  /* New server, stopped server, updates */
  await scenario('new');
  page = await open(browser);
  for (const s of ['overview', 'stats', 'mounts', 'relays', 'settings', 'logs']) { await go(page, s); await audit(page, 'new ' + s); await shot(page, 'new-' + s); }
  await page.context().close();
  await scenario('down'); page = await open(browser); await shot(page, 'down'); await page.context().close();
  await scenario('unsupported'); page = await open(browser); await go(page, 'info'); await shot(page, 'info-unsupported'); await page.context().close();
  for (const [name, wait] of [['updatefail', '.updatebox .note.bad'], ['updatelost', '.updatebox .note.bad'], ['normal', '.toast.good']]) {
    await scenario(name); page = await open(browser); page.quiet = true; await go(page, 'info');
    await page.click('.updatebox .btn'); await page.click('dialog .btn'); await page.waitForTimeout(400); await shot(page, 'info-running-' + name);
    if (name !== 'updatefail') {      // the panel restarted: the page reloads itself and asks to sign in again
      await page.waitForSelector('.login .note >> text=restarted for the update', { timeout: 20000 });
      expect(await page.evaluate(() => performance.getEntriesByType('navigation')[0].type) === 'reload', 'the update loads the new interface');
      await shot(page, 'login-after-' + name); await audit(page, 'login after update');
      await page.fill('[name=user]', USER); await page.fill('[name=password]', PASS); await page.click('.login [type=submit]');
    }
    await page.waitForSelector(wait, { timeout: 20000 }); await shot(page, 'info-after-' + name);
    expect((await page.locator('.toast.good >> text=1.1.0').count() === 1) === (name === 'normal'), `${name}: success only with the new version`);
    expect(await page.evaluate(() => sessionStorage.getItem('icp.updating')) === null, `${name}: update is settled`);
    await page.context().close();
  }

  /* Hostile texts */
  await scenario('xss');
  page = await open(browser);
  for (const s of [...SCREENS, 'logs/access']) { await go(page, s); await page.waitForTimeout(150); await audit(page, 'xss ' + s); if (/overview|mount\//.test(s)) await shot(page, 'xss-' + s); }
  await go(page, 'website');
  const inert = await page.evaluate(() => { const d = document.implementation.createHTMLDocument(''); const el = d.createElement('div'); el['inner' + 'HTML'] = document.querySelector('.code').value; return el.querySelectorAll('*').length === 1 && el.firstChild.title.includes('<script>'); });
  expect(inert, 'a hostile stream name cannot break out of the website code');
  await go(page, 'overview'); await page.locator('.mount .play').first().click(); await page.hover('.strata', { position: { x: 500, y: 200 } }); await audit(page, 'xss player');
  expect(await page.locator('.view script, .view img, .player img, a[href^="javascript"]').count() === 0, 'no foreign elements');
  await page.context().close();
}
