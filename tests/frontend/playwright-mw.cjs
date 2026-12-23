'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Real assets served entirely by route.fulfill. No requests escape fixture.test.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright-core');
const { navigate, sections } = require('./playwright-navigation.cjs');
const { diagnosticsFixture } = require('./diagnostics-fixture.cjs');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const out = process.env.MW_EVIDENCE_DIR || path.resolve(__dirname, 'evidence-mw');
fs.mkdirSync(out, { recursive: true });
const evidence = { isolation: 'All requests fulfilled with synthetic data or original assets; no production credentials or services', cases: [] };
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage'] }); });
after(async () => { await browser?.close(); fs.writeFileSync(path.join(out, 'chromium.json'), JSON.stringify(evidence, null, 2)); });
const initial = () => ({ revision: 'browser-r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, telegram: { configured: false, enabled: false, sync_all: true }, markets: { binance: { symbols: ['BTCUSDT'] }, alpaca: { symbols: [] } }, alerts: [], webhooks: [{ id: 'default', name: 'Fixture target', configured: true, headers_configured: true }], templates: [{ id: 'tpl_one', name: 'Fixture template', strategies: [{ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }] }] });
async function fixture(width) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, serviceWorkers: 'block' });
  const page = await context.newPage();
  const f = { page, context, stored: initial(), calls: [], errors: [], unknown: [] };
  page.on('pageerror', e => f.errors.push(e.message));
  const item = { symbol: 'VERYLONGCOINNAME12345678901234567890USDT', market: 'binance', price: 999999999999.12345 };
  await context.route('**/*', async route => {
    const req = route.request(); const url = new URL(req.url());
    const call = { url: url.pathname, method: req.method(), body: req.postData(), headers: req.headers() }; f.calls.push(call);
    const json = (body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    if (url.origin !== 'https://fixture.test') { f.unknown.push(req.url()); return route.abort(); }
    if (url.pathname === '/') return route.fulfill({ contentType: 'text/html', body: fs.readFileSync(path.join(assets, 'index.html')) });
    if (url.pathname === '/assets/logo.png' && call.method === 'GET') return route.fulfill({ contentType: 'image/png', path: path.join(assets, 'logo.png') });
    if (['/assets/app.js', '/assets/app.css'].includes(url.pathname)) return route.fulfill({ contentType: url.pathname.endsWith('.js') ? 'application/javascript' : 'text/css', body: fs.readFileSync(path.join(assets, path.basename(url.pathname))) });
    if (call.method === 'GET' && marketResponses[url.pathname]) return json(marketResponses[url.pathname]);
    if (url.pathname === '/api/black-friday' && call.method === 'GET') return json({
      sources: [{ name: '示例来源', ok: true, count: 1 }],
      items: [{ name: 'AI 创作套餐', brand: '示例厂商', cat: 'AI 创作', price: '$25/月', code: 'DEMO', url: 'https://offer.fixture.test/' }]
    });
    if (url.pathname === '/api/session') return json({ csrf: 'synthetic-browser-csrf' });
    if (url.pathname === '/api/settings' && call.method === 'GET') return json(f.stored);
    if (url.pathname === '/api/diagnostics' && call.method === 'GET') return json(diagnosticsFixture());
    if (url.pathname === '/api/status') return json({ running: true, dry_run: true, last_results: [], recent_events: [{ event_id: 'fixture-event', market: 'binance', symbol: item.symbol, window: '5m', price: item.price, change_percent: 24, threshold_percent: 20, created_at: new Date().toISOString(), webhook_status: 'not_queued' }] });
    f.unknown.push(req.url()); return json({ error: 'unexpected fixture route' }, 599);
  });
  await page.goto('https://fixture.test/'); await page.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled && !document.querySelector('#refresh-status').disabled);
  await page.click('[data-scope="watch"]');
  return f;
}
async function geometry(page) {
  return page.evaluate(() => ({ width: document.documentElement.clientWidth, scroll: document.documentElement.scrollWidth, inlineStyles: [...document.querySelectorAll('[style]')].filter(el => el.getAttribute('style')?.trim()).map(el => ({ tag: el.tagName, class: el.className, style: el.getAttribute('style') })) }));
}
for (const width of [320, 390, 768, 1280]) for (const textScale of [1, 2]) {
  test(`MW17 Chromium real assets ${width}px text ${textScale * 100}%`, async () => {
    const f = await fixture(width); const p = f.page; const result = { name: `${width}-${textScale}`, width, textScale, geometry: [] };
    evidence.cases.push(result);
    try {
      if (textScale === 2) await p.evaluate(() => {
        const sizes = [...document.querySelectorAll('body,body *')].map(el => [el, parseFloat(getComputedStyle(el).fontSize)]);
        const sheet = document.createElement('style'); sheet.textContent = sizes.map(([el, size], i) => { el.classList.add('qa-font-' + i); return `.qa-font-${i}{font-size:${size * 2}px!important}`; }).join('\n'); document.head.append(sheet);
      });
      const links = p.locator('nav.section-nav > button');
      assert.deepEqual(await links.evaluateAll(nodes => nodes.map(el => el.id)), ['tab-monitor', 'nav-alerts', 'nav-settings', 'tab-black-friday', 'add-nav-link']);
      for (const tab of sections) {
        await navigate(p, tab);
        if (tab === 'history') {
          await p.waitForSelector('#alert-history-details[open]');
          await p.waitForSelector('#alert-history-list .history-card');
        }
        if (tab === 'status') await p.waitForSelector('#result-details');
        if (tab === 'black-friday') await p.waitForSelector('#deals-grid .deal-card a');
        if (tab === 'diagnostics') await p.waitForSelector('#runtime-diagnostics[open] .diagnostics-card');
        if (['monitor', 'alerts', 'history'].includes(tab)) await p.screenshot({ path: path.join(out, `${tab}-${width}-${textScale}.png`), fullPage: true });
        result.geometry.push({ view: tab, ...await geometry(p) }); assert.ok(result.geometry.at(-1).scroll <= width, JSON.stringify(result.geometry.at(-1)));
        assert.deepEqual(result.geometry.at(-1).inlineStyles, []);
      }
      assert.deepEqual(f.calls.filter(call => call.method !== 'GET'), []);
      assert.deepEqual(f.errors, []); assert.deepEqual(f.unknown, []); result.pass = true;
    } catch (e) { result.error = e.message; throw e; } finally { await f.context.close(); }
  });
}
