'use strict';
// Real assets served entirely by route.fulfill. No requests escape fixture.test.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright-core');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const out = process.env.MW_EVIDENCE_DIR || path.resolve(__dirname, 'evidence-mw');
fs.mkdirSync(out, { recursive: true });
const evidence = { isolation: 'All requests fulfilled with synthetic data or original assets; no production credentials or services', cases: [] };
let browser;
before(async () => { browser = await chromium.launch({ executablePath: '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage'] }); });
after(async () => { await browser?.close(); fs.writeFileSync(path.join(out, 'chromium.json'), JSON.stringify(evidence, null, 2)); });
const initial = () => ({ revision: 'browser-r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, webhook_configured: true, alpaca_configured: false, markets: { binance: { symbols: ['BTCUSDT'], strategies: [] }, alpaca: { symbols: [], strategies: [] } }, alerts: [], webhooks: [{ id: 'default', name: 'Fixture target', configured: true, headers_configured: true }], templates: [{ id: 'tpl_one', name: 'Fixture template', strategies: [{ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }] }], extreme: { enabled: true, notify_wechat: true, threshold_5m: 20, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80, webhook_id: 'default', cooldown: 14400000000000 } });
async function fixture(width = 1280, custom) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, serviceWorkers: 'block' });
  const page = await context.newPage();
  const f = { page, context, stored: initial(), calls: [], errors: [], offline: false, unknown: [] };
  page.on('pageerror', e => f.errors.push(e.message));
  const item = { symbol: 'VERYLONGCOINNAME12345678901234567890USDT', market: 'binance', price: 999999999999.12345, change: 12345.67, quote_time: new Date().toISOString(), has_5m: true, change_5m: 24, has_1h: true, change_1h: 50 };
  await context.route('**/*', async route => {
    const req = route.request(); const url = new URL(req.url());
    const call = { url: url.pathname, method: req.method(), body: req.postData(), headers: req.headers() }; f.calls.push(call);
    const json = (body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    if (url.origin !== 'https://fixture.test') { f.unknown.push(req.url()); return route.abort(); }
    if (custom && await custom(call, f, route, json)) return;
    if (url.pathname === '/') return route.fulfill({ contentType: 'text/html', body: fs.readFileSync(path.join(assets, 'index.html')) });
    if (['/assets/app.js', '/assets/app.css'].includes(url.pathname)) return route.fulfill({ contentType: url.pathname.endsWith('.js') ? 'application/javascript' : 'text/css', body: fs.readFileSync(path.join(assets, path.basename(url.pathname))) });
    if (url.pathname === '/api/session') return json({ csrf: 'synthetic-browser-csrf' });
    if (url.pathname === '/api/binance-stocks-catalog' && call.method === 'GET') return json({ revision: 'fixture-catalog', configured: false });
    if (url.pathname === '/api/spot-extreme-symbols' && call.method === 'GET') return json({ total: 0, items: [] });
    if (url.pathname === '/api/settings' && call.method === 'GET') return json(f.stored);
    if (url.pathname === '/api/status') return json(f.offline ? {} : { running: true, dry_run: true, last_results: [], recent_events: [{ event_id: 'fixture-event', market: 'binance_futures', symbol: item.symbol, window: '5m', price: item.price, change_percent: 24, threshold_percent: 20, created_at: new Date().toISOString(), webhook_status: 'not_queued' }], extreme_status: { enabled: true, config: f.stored.extreme, last_updated: new Date().toISOString(), spot_count: 518, futures_count: 758, gainers: { '24h': [item] }, losers: { '24h': [{ ...item, change: -80 }] } } }, f.offline ? 503 : 200);
    if (url.pathname === '/api/extreme-settings' && call.method === 'POST') {
      const { revision, market, section, ...extreme } = JSON.parse(call.body); f.stored = { ...f.stored, revision: 'browser-r2', extreme: { ...f.stored.extreme, ...extreme } }; return json({ revision: f.stored.revision });
    }
    f.unknown.push(req.url()); return json({ error: 'unexpected fixture route' }, 599);
  });
  await page.goto('https://fixture.test/'); await page.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled && !document.querySelector('#refresh-status').disabled);
  return f;
}
async function geometry(page) {
  return page.evaluate(() => ({ width: document.documentElement.clientWidth, scroll: document.documentElement.scrollWidth, rankOverflow: [...document.querySelectorAll('.rank-item *')].filter(el => el.getClientRects().length).map(el => { const r = el.getBoundingClientRect(); const b = el.closest('.rank-item').getBoundingClientRect(); return { class: el.className, left: r.left, right: r.right, parentLeft: b.left, parentRight: b.right }; }).filter(r => r.left < r.parentLeft - 1 || r.right > r.parentRight + 1), inlineStyles: [...document.querySelectorAll('[style]')].filter(el => el.getAttribute('style')?.trim()).map(el => ({ tag: el.tagName, class: el.className, style: el.getAttribute('style') })), innerOverflow: [...document.querySelectorAll('body *')].filter(el => el.getClientRects().length && el.scrollWidth > el.clientWidth + 2 && !['inline','contents'].includes(getComputedStyle(el).display) && !el.closest('details:not([open])')).map(el => ({ tag: el.tagName, class: el.className, id: el.id, width: el.clientWidth, scroll: el.scrollWidth, text: el.textContent.slice(0, 60) })), overflowing: [...document.querySelectorAll('body *')].filter(el => el.getClientRects().length && el.getBoundingClientRect().right > document.documentElement.clientWidth + 1).map(el => ({ tag: el.tagName, class: el.className, id: el.id, right: el.getBoundingClientRect().right, text: el.textContent.slice(0, 50), scroll: el.scrollWidth, client: el.clientWidth, whiteSpace: getComputedStyle(el).whiteSpace })) }));
}
for (const width of [320, 390, 768, 1280]) for (const textScale of [1, 2]) {
  test(`MW17 Chromium real assets ${width}px text ${textScale * 100}%`, async () => {
    const f = await fixture(width); const p = f.page; const result = { name: `${width}-${textScale}`, width, textScale, geometry: [] };
    evidence.cases.push(result);
    try {
      await p.click('#tab-extreme');
      const notifyToggle = p.locator('#extreme-notifications-toggle');
      assert.equal(await notifyToggle.getAttribute('aria-expanded'), 'false');
      assert.equal(await p.locator('#extreme-toggle-btn-on').isVisible(), false);
      if (textScale === 2) await p.evaluate(() => {
        const sizes = [...document.querySelectorAll('body,body *')].map(el => [el, parseFloat(getComputedStyle(el).fontSize)]);
        const sheet = document.createElement('style'); sheet.textContent = sizes.map(([el, size], i) => { el.classList.add('qa-font-' + i); return `.qa-font-${i}{font-size:${size * 2}px!important}`; }).join('\n'); document.head.append(sheet);
      });
      result.geometry.push({ view: 'extreme', ...await geometry(p) });
      await p.screenshot({ path: path.join(out, `extreme-${width}-${textScale}.png`), fullPage: true });
      assert.ok(result.geometry[0].scroll <= width, JSON.stringify(result.geometry[0]));
      assert.deepEqual(result.geometry[0].rankOverflow, []);
      assert.deepEqual(result.geometry[0].inlineStyles, []);
      await notifyToggle.click();
      assert.equal(await notifyToggle.getAttribute('aria-expanded'), 'true');
      const buttons = await p.locator('#extreme-toggle-control button,#save-extreme-btn,#reload-extreme-btn').evaluateAll(els => els.map(el => ({ text: el.textContent, width: el.getBoundingClientRect().width, height: el.getBoundingClientRect().height })));
      assert.equal(buttons.length, 4);
      assert.ok(buttons.every(b => b.width >= 100 && b.height >= 44), JSON.stringify(buttons));
      result.geometry.push({ view: 'extreme-notifications-open', ...await geometry(p) });
      assert.ok(result.geometry.at(-1).scroll <= width, JSON.stringify(result.geometry.at(-1)));
      for (const tab of ['monitor', 'strategies', 'connections']) {
        await p.click('#tab-' + tab);
        if (tab === 'monitor') await p.locator('#alert-history-details').evaluate(el => { el.open = true; });
        result.geometry.push({ view: tab, ...await geometry(p) }); assert.ok(result.geometry.at(-1).scroll <= width, JSON.stringify(result.geometry.at(-1)));
        assert.deepEqual(result.geometry.at(-1).inlineStyles, []);
      }
      assert.deepEqual(f.errors, []); assert.deepEqual(f.unknown, []); result.pass = true;
    } catch (e) { result.error = e.message; throw e; } finally { await f.context.close(); }
  });
}

for (const code of [401, 409]) test(`Chromium extreme POST ${code} clears private DOM or fences retry`, async () => {
  const f = await fixture(390, async (call, f, route, json) => {
    if (call.url === '/api/extreme-settings') { await json({ error: 'synthetic rejection' }, code); return true; }
  });
  const p = f.page; const result = { name: 'http-' + code }; evidence.cases.push(result);
  try {
    await p.click('#tab-extreme'); await p.click('#extreme-notifications-toggle'); await p.click('#extreme-toggle-btn-off'); await p.click('#save-extreme-btn');
    if (code === 401) { await p.waitForSelector('#login-view:not([hidden])'); assert.equal(await p.locator('#configuration-slot > *').count(), 0); }
    else { await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('暂不重复')); assert.equal(await p.locator('#save-extreme-btn').isDisabled(), true); await p.locator('#save-extreme-btn').dispatchEvent('click'); }
    assert.equal(f.calls.filter(c => c.url === '/api/extreme-settings').length, 1); assert.deepEqual(f.errors, []); assert.deepEqual(f.unknown, []); result.pass = true;
  } catch (e) { result.error = e.message; throw e; } finally { await f.context.close(); }
});

test('Chromium readback barrier keeps submit-time and later extreme edits separate with global mutex', async () => {
  let release; const gate = new Promise(r => { release = r; }); let held = false;
  const f = await fixture(390, async (call, f, route, json) => {
    if (call.url === '/api/settings' && f.calls.some(c => c.url === '/api/extreme-settings')) { held = true; await gate; await json(f.stored); return true; }
  });
  const p = f.page; const result = { name: 'readback-mutex-inflight-edits' }; evidence.cases.push(result);
  try {
    await p.click('#tab-extreme'); await p.click('#extreme-notifications-toggle'); await p.click('#extreme-toggle-btn-off'); await p.click('#save-extreme-btn');
    for (let i = 0; i < 100 && !held; i++) await p.waitForTimeout(10); assert.equal(held, true);
    assert.doesNotMatch(await p.locator('#extreme-message').textContent(), /已保存/);
    assert.equal(await p.locator('#logout-button').isDisabled(), true); assert.equal(await p.locator('#reload-extreme-btn').isDisabled(), true);
    await p.click('#extreme-threshold-toggle');
    await p.fill('#extreme-thresh-5m', '99');
    await p.locator('#settings-form').dispatchEvent('submit'); assert.equal(f.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length, 0);
    release(); await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('仍有独立草稿未保存'));
    assert.equal(await p.inputValue('#extreme-thresh-5m'), '99'); await p.click('#tab-connections'); await p.click('#tab-extreme'); assert.equal(await p.inputValue('#extreme-thresh-5m'), '99');
    result.payload = JSON.parse(f.calls.find(c => c.url === '/api/extreme-settings').body); assert.deepEqual(result.payload, { revision: 'browser-r1', market: 'binance', section: 'notifications', notify_wechat: false });
    assert.deepEqual(f.errors, []); assert.deepEqual(f.unknown, []); result.pass = true;
  } catch (e) { result.error = e.message; throw e; } finally { release(); await f.context.close(); }
});

test('Chromium nondefault settings survive page reload and mute draft is not saved effect', async () => {
  const f = await fixture(390); const p = f.page; const result = { name: 'nondefault-reload-mute' }; evidence.cases.push(result);
  try {
    for (let reload = 0; reload < 2; reload++) {
      await p.click('#tab-extreme');
      assert.deepEqual(await p.locator('.extreme-thresholds-grid input').evaluateAll(els => els.map(e => e.value)), ['20', '25', '50', '80']);
      if (!reload) { await p.reload(); await p.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled); }
    }
    await p.click('#extreme-notifications-toggle'); await p.click('#extreme-toggle-btn-off'); assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*开启/); assert.match(await p.locator('#extreme-status-desc').textContent(), /未保存.*静音/);
    assert.equal(f.calls.filter(c => c.url === '/api/extreme-settings').length, 0);
    await p.click('#save-extreme-btn'); await p.waitForFunction(() => document.querySelector('#extreme-message').textContent.includes('已保存'));
    result.payload = JSON.parse(f.calls.find(c => c.url === '/api/extreme-settings').body);
    assert.deepEqual(result.payload, { revision: 'browser-r1', market: 'binance', section: 'notifications', notify_wechat: false });
    assert.ok(f.calls.filter(c => c.url === '/api/settings').length >= 3);
    await p.reload(); await p.waitForFunction(() => document.querySelector('#settings-fields') && !document.querySelector('#settings-fields').disabled); await p.click('#tab-extreme');
    assert.match(await p.locator('#extreme-status-badge').textContent(), /已保存.*静音/);
    f.offline = true; await p.evaluate(() => document.querySelector('#refresh-status').click()); await p.waitForFunction(() => document.querySelector('#extreme-data-health').textContent.includes('读取失败'));
    result.pass = true; assert.deepEqual(f.errors, []); assert.deepEqual(f.unknown, []);
  } catch (e) { result.error = e.message; throw e; } finally { await f.context.close(); }
});
