'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Isolated real-Chromium acceptance. Synthetic visual fixtures are NOT live results.
// NODE_PATH=... MW_DESIGN_PHASE=red|green [MW_DESIGN_ASSETS=...] node --test this-file
// No import of playwright-mw.cjs: that module runs its own suite on require.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { chromium } = require('playwright-core');
const { openMenu, navigate } = require('./playwright-navigation.cjs');
const root = path.resolve(__dirname, '../..');
const phase = process.env.MW_DESIGN_PHASE || 'green';
const assets = path.resolve(process.env.MW_DESIGN_ASSETS || path.join(root, 'internal/webpanel/assets'));
const out = path.resolve(process.env.MW_DESIGN_OUT || path.join(__dirname, 'evidence-design', phase));
for (const [name, value] of Object.entries({ assets, out })) {
  assert.ok(value.startsWith(root + path.sep), `${name} must stay inside the isolated copy: ${value}`);
}
fs.mkdirSync(out, { recursive: true });
const symbols = ['BTCUSDT', 'ETHUSDT', 'SOLUSDT', '1000PEPEUSDT', '1000SHIBUSDT', 'DOGEUSDT', 'AVAXUSDT', 'POLUSDT', 'FARTCOINUSDT', '1000BONKUSDT'];
const assetBodies = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(n => [n, fs.readFileSync(path.join(assets, n))]));
// Freeze source bytes for the run: parent may keep editing its owned assets.
// Persist exact tested bytes alongside hashes, never mix builds across cases.
fs.mkdirSync(path.join(out, 'tested-assets'), { recursive: true });
for (const [name, body] of Object.entries(assetBodies)) fs.writeFileSync(path.join(out, 'tested-assets', name), body);
const report = {
  phase, generated_at: new Date().toISOString(), source_root: root, assets,
  isolation: 'Actual local HTML/CSS/JS in Chromium; all page requests route.fulfill, unknown URLs fail closed. All quotes, events, target names and revisions are synthetic visual/test fixtures, not production observations. No login or notification service used.',
  source_sha256: Object.fromEntries(Object.entries(assetBodies).map(([n, body]) => [n, crypto.createHash('sha256').update(body).digest('hex')])),
  browser: null, cases: [],
};
let browser;
before(async () => {
  browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
  report.browser = await browser.version();
});
after(async () => {
  await browser?.close();
  report.summary = { total: report.cases.length, passed: report.cases.filter(x => x.pass).length, failed: report.cases.filter(x => !x.pass).length, unexpected_requests: report.cases.flatMap(x => x.unknown || []), console_errors: report.cases.flatMap(x => x.console_errors || []), page_errors: report.cases.flatMap(x => x.page_errors || []) };
  fs.writeFileSync(path.join(out, 'qa-design.json'), JSON.stringify(report, null, 2));
  console.log(`DESIGN_QA_JSON=${path.join(out, 'qa-design.json')}`);
});
const initial = () => ({ revision: 'design-r1', equity_source: 'binance_stocks', poll_interval: '47s', dry_run: true, telegram: { configured: false, enabled: false, sync_all: true }, markets: { binance: { symbols: symbols.slice() }, alpaca: { symbols: ['AAPL', 'BRK.B'] } }, alerts: [], webhooks: [{ id: 'default', name: '视觉验收专用 · Synthetic target', configured: true, headers_configured: true }], templates: [{ id: 'tpl_one', name: '常用警报 · Synthetic template', strategies: [{ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }] }] });
async function fixture({ width, height = 900, dialog }) {
  const context = await browser.newContext({ viewport: { width, height }, timezoneId: 'America/Los_Angeles', serviceWorkers: 'block' });
  const page = await context.newPage(); page.setDefaultTimeout(5000);
  const f = { page, context, stored: initial(), calls: [], errors: [], console: [], unknown: [] };
  page.on('pageerror', e => f.errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') f.console.push(m.text()); });
  page.on('dialog', dialog);
  if (context.routeWebSocket) await context.routeWebSocket('**/*', ws => { f.unknown.push('WebSocket:' + ws.url()); ws.close(); });
  await context.route('**/*', async route => {
    const req = route.request(); const url = new URL(req.url());
    const call = { url: url.pathname, method: req.method() }; f.calls.push(call);
    const json = (body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    const reject = () => { f.unknown.push(req.url()); return json({ error: 'Unknown URL blocked by isolated design acceptance' }, 599); };
    if (url.origin !== 'https://design.fixture.test') return reject();
    if (url.pathname === '/' && call.method === 'GET') return route.fulfill({ contentType: 'text/html', body: assetBodies['index.html'] });
    if (url.pathname === '/assets/logo.png' && call.method === 'GET') return route.fulfill({ contentType: 'image/png', path: path.join(assets, 'logo.png') });
    if (['/assets/app.js', '/assets/app.css'].includes(url.pathname) && call.method === 'GET') return route.fulfill({ contentType: url.pathname.endsWith('.js') ? 'application/javascript' : 'text/css', body: assetBodies[path.basename(url.pathname)] });
    if (call.method === 'GET' && marketResponses[url.pathname]) return json(marketResponses[url.pathname]);
    if (url.pathname === '/api/session' && call.method === 'GET') return json({ csrf: 'synthetic-design-csrf' });
    if (url.pathname === '/api/settings' && call.method === 'GET') return json(f.stored);
    if (url.pathname === '/api/status' && call.method === 'GET') return json({ running: true, dry_run: false, poll_interval: '55s', last_results: [] });
    return reject();
  });
  await page.goto('https://design.fixture.test/');
  await ready(page); return f;
}
async function ready(p) { await p.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled && !document.querySelector('#refresh-status').disabled); }
async function text200(p) {
  // Remove prior per-view fixture scaling before snapshotting newly rendered DOM.
  // Snapshot ALL sizes before mutation: otherwise ancestor inheritance compounds.
  await p.evaluate(() => {
    document.querySelector('#qa-text-200')?.remove();
    document.querySelectorAll('[class*="qa-font-"]').forEach(el => [...el.classList].filter(c => c.startsWith('qa-font-')).forEach(c => el.classList.remove(c)));
    const sizes = [...document.querySelectorAll('body,body *')].map(el => [el, parseFloat(getComputedStyle(el).fontSize)]);
    const sheet = document.createElement('style'); sheet.id = 'qa-text-200';
    sheet.textContent = sizes.map(([el, size], i) => { el.classList.add('qa-font-' + i); return `.qa-font-${i}{font-size:${size * 2}px!important}`; }).join('\n'); document.head.append(sheet);
  });
}
async function geometry(p) {
  return p.evaluate(() => {
    const visible = e => e.getClientRects().length && !e.closest('[hidden],details:not([open]) > :not(summary)');
    const rect = e => { const r = e.getBoundingClientRect(); return { x: r.x, y: r.y, top: r.top + scrollY, width: r.width, height: r.height, right: r.right, bottom: r.bottom }; };
    // SVG path coordinates can extend past a clipped viewBox. Measure its viewport.
    const elements = [...document.querySelectorAll('body *:not(svg *)')].filter(visible);
    const overflow = elements.filter(e => { const r = e.getBoundingClientRect(); return r.right > document.documentElement.clientWidth + 1 || r.left < -1; }).filter(e => !e.closest('.table-scroll') && !e.matches('.skip-link:not(:focus)')).map(e => ({ tag: e.tagName, id: e.id, class: e.className, text: e.textContent.slice(0, 60), ...rect(e) }));
    return { overflow };
  });
}
async function shots(p, result, name) {
  await p.evaluate(() => scrollTo(0, 0));
  for (const fullPage of [false, true]) {
    const file = `${name}-${fullPage ? 'full' : 'viewport'}.png`;
    await p.screenshot({ path: path.join(out, file), fullPage, animations: 'disabled' });
    (result.screenshots ||= []).push(file);
  }
}
async function finish(f, r) {
  r.unknown = f.unknown; r.page_errors = f.errors; r.console_errors = f.console;
  r.calls = f.calls;
  if (r.unknown.length) (r.failures ||= []).push('Unexpected requests: ' + JSON.stringify(r.unknown));
  if (r.page_errors.length || r.console_errors.length) (r.failures ||= []).push('Unexpected console/page errors: ' + JSON.stringify([r.page_errors, r.console_errors]));
  r.pass = !(r.failures?.length || r.error);
  await f.context.close();
}
for (const width of [1280, 901, 900, 390, 320]) {
  test(`Runtime navigation, draft validation and keyboard controls at ${width}px`, async () => {
    const r = { name: `runtime-navigation-${width}`, kind: 'behavior' }; report.cases.push(r);
    const confirmations = [];
    const f = await fixture({ width, dialog: d => { confirmations.push(d.message()); return d.dismiss(); } });
    try {
      const p = f.page;
      const menu = p.locator('#menu-toggle');
      const saved = p.locator('#runtime-saved-summary');
      assert.equal(await p.locator('#runtime-toggle').count(), 0);
      assert.equal(await p.locator('#tab-monitor').getAttribute('aria-current'), 'page');
      if (width === 320) await text200(p);
      await openMenu(p, 'keyboard');
      assert.deepEqual(await p.locator('nav.section-nav button:visible').allTextContents().then(names => names.map(s => s.trim())), ['行情', '警报中心', '设置', '黑色星期五', '添加链接']);
      assert.equal(await p.locator('#tab-black-friday + a').textContent(), '方程式新闻');
      for (const name of ['alerts', 'history', 'strategies', 'connections', 'runtime', 'links', 'status']) {
        assert.equal(await p.locator('#tab-' + name).isVisible(), false, name + ' must be nested');
      }
      const buttonBox = await menu.boundingBox();
      const brand = p.locator('.topbar .brand');
      assert.ok(buttonBox.height >= 44 && buttonBox.width >= 44, 'menu needs a 44px touch target');
      assert.ok(buttonBox.x + buttonBox.width <= (await brand.boundingBox()).x, 'menu must precede the brand');
      const rows = await p.locator('.section-nav > :is(button, a)').evaluateAll(links => links.map(link => link.getBoundingClientRect().toJSON()));
      assert.ok(rows[0].y >= buttonBox.y + buttonBox.height, 'navigation opens below the menu button');
      assert.ok(rows.every((row, i) => !i || row.y >= rows[i - 1].bottom), 'navigation must stack vertically');
      await p.locator('#tab-monitor').focus();
      await p.keyboard.press('Escape');
      assert.equal(await menu.getAttribute('aria-expanded'), 'false');
      assert.ok(await menu.evaluate(el => el === document.activeElement));
      await openMenu(p);
      await brand.click();
      assert.equal(await menu.getAttribute('aria-expanded'), 'false');
      assert.ok(await p.locator('nav.section-nav').isHidden());
      await navigate(p, 'alerts', 'keyboard');
      for (const name of ['alerts', 'history', 'strategies']) {
        assert.ok(await p.locator('#tab-' + name).isVisible(), name + ' must be accessible from alerts');
      }
      assert.equal(await p.locator('#tab-runtime').isVisible(), false);
      await navigate(p, 'connections', 'keyboard');
      for (const name of ['connections', 'runtime', 'links', 'status']) {
        assert.ok(await p.locator('#tab-' + name).isVisible(), name + ' must be accessible from settings');
      }
      assert.equal(await p.locator('#tab-strategies').isVisible(), false);
      assert.ok(await p.locator('#named-webhooks').isVisible());
      assert.ok(await p.locator('#telegram-section').isVisible());
      assert.ok(await p.locator('#test-telegram').isDisabled());
      for (const selector of ['#runtime-section', '#dry-run', '#poll-interval-amount', '#runtime-diagnostics']) {
        assert.equal(await p.locator(selector).isVisible(), false, selector);
      }
      assert.deepEqual((await geometry(p)).overflow, []);
      await shots(p, r, `connections-${width}`);
      await navigate(p, 'runtime', 'keyboard');
      assert.ok(await p.locator('#runtime-section').isVisible());
      assert.ok(await saved.isVisible());
      assert.match(await saved.textContent(), /安全演练.*47 秒/);
      assert.equal(await p.locator('#named-webhooks').isVisible(), false);
      assert.equal(await p.locator('#dry-run').isVisible(), true);
      assert.equal(await p.locator('#poll-interval-amount').isVisible(), true);
      await p.locator('#dry-run').uncheck();
      assert.equal(await p.locator('#mode-warning').isVisible(), true);
      await p.fill('#poll-interval-amount', '0');
      assert.match(await saved.textContent(), /安全演练.*47 秒/, 'editor changes cannot update the saved summary');
      await navigate(p, 'connections');
      assert.equal(await p.locator('#mode-warning').isVisible(), false);
      await p.click('#save-button');
      assert.equal(await p.locator('#tab-runtime').getAttribute('aria-current'), 'page', 'invalid input must reveal its page');
      assert.equal(await p.locator('#poll-interval').getAttribute('aria-invalid'), 'true');
      assert.equal(await p.locator('#poll-interval').evaluate(e => e === document.activeElement), true);
      await p.fill('#poll-interval', '40s');
      await navigate(p, 'monitor');
      await navigate(p, 'runtime');
      assert.equal(await p.inputValue('#poll-interval'), '40s', 'navigating must retain the runtime draft');
      assert.deepEqual((await geometry(p)).overflow, []);
      await shots(p, r, `runtime-${width}`);
      await p.click('#save-button');
      assert.equal(confirmations.length, 1);
      assert.match(confirmations[0], /正式通知配置.*Webhook.*电话/);
      assert.deepEqual(f.calls.filter(c => c.method !== 'GET'), [], 'layout, invalid form and dismissed live-mode warning must never write');
    } catch (e) { r.error = e.message; } finally { await finish(f, r); }
    assert.ok(r.pass, JSON.stringify(r));
  });
}
