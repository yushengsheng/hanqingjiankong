'use strict';
// Run with playwright-core available via NODE_PATH and Chrome via MW_CHROME (optional).
// All requests are intercepted; no server, real notifications or production settings.
const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright-core');

const assetDir = process.env.MW_STOCK_EXTREME_ASSETS || path.resolve(__dirname, '../../internal/webpanel/assets');
const assets = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(name => [name, fs.readFileSync(path.join(assetDir, name))]));
const origin = 'https://stock-extreme.fixture.test';
let browser;
before(async () => {
  browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
});
after(async () => { await browser?.close(); });

const extreme = { enabled: true, notify_wechat: false, threshold_5m: 20, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80, webhook_id: 'default', cooldown: 14400000000000 };
const settings = () => ({ revision: 'r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, webhook_configured: false, alpaca_configured: false,
  markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } }, alerts: [], templates: [], webhooks: [], extreme: { ...extreme }, stock_extreme: { ...extreme, threshold_5m: 8, webhook_id: '' } });

async function fixture(t, { list = () => [], status = () => ({}), viewport, timezoneId, now, catalogConfigured = false, diagnostics = () => ({}) } = {}) {
  const context = await browser.newContext({ serviceWorkers: 'block', viewport, timezoneId });
  const unknown = [], errors = [], writes = [];
  t.after(async () => { await context.close(); assert.deepEqual(unknown, []); assert.deepEqual(errors, []); });
  const page = await context.newPage();
  if (now) await page.clock.setFixedTime(new Date(now));
  page.setDefaultTimeout(4000);
  page.on('pageerror', error => errors.push(error.message));
  if (context.routeWebSocket) await context.routeWebSocket('**/*', ws => { unknown.push(ws.url()); ws.close(); });
  const initial = settings();
  let saved = initial;
  await context.route('**/*', async route => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (body, status = 200) => route.fulfill({ json: body, status });
    if (url.origin === origin && method === 'GET') {
      if (url.pathname === '/') return route.fulfill({ body: assets['index.html'], contentType: 'text/html' });
      if (url.pathname === '/assets/app.js') return route.fulfill({ body: assets['app.js'], contentType: 'application/javascript' });
      if (url.pathname === '/assets/app.css') return route.fulfill({ body: assets['app.css'], contentType: 'text/css' });
      if (url.pathname === '/api/session') return json({ csrf: 'synthetic-csrf' });
      if (url.pathname === '/api/settings') return json(saved);
      if (url.pathname === '/api/status') return json({ running: true, dry_run: true, last_results: [], ...status() });
      if (url.pathname === '/api/binance-stocks-catalog') return json({ revision: 'catalog', configured: catalogConfigured });
      if (url.pathname === '/api/diagnostics') return json(diagnostics());
      if (url.pathname === '/api/spot-extreme-symbols') return json({ total: 0, items: [] });
      if (url.pathname === '/api/stock-extreme-symbols') {
        const items = list();
        return json({ total: items.length, items });
      }
    }
    if (url.origin === origin && method === 'POST') {
      const body = request.postDataJSON();
      writes.push([url.pathname, body]);
      if (url.pathname === '/api/settings') return json({ error: 'Unexpected global save' }, 400);
      if (url.pathname === '/api/extreme-settings') {
        const expected = { revision: initial.revision, market: 'binance_stocks', section: 'thresholds', threshold_5m: 9, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80 };
        if (JSON.stringify(Object.entries(body).sort()) !== JSON.stringify(Object.entries(expected).sort())) return json({ error: 'Expected only stock threshold fields' }, 400);
        saved = { ...initial, revision: 'r2', stock_extreme: { ...initial.stock_extreme, threshold_5m: body.threshold_5m } };
        return json({ revision: saved.revision });
      }
    }
    unknown.push(`${method} ${url.href}`);
    return route.abort();
  });
  await page.goto(origin);
  await page.waitForFunction(() => !document.querySelector('#settings-fields')?.disabled && !document.querySelector('#refresh-status').disabled);
  return { page, writes };
}

test('Enter in an Extreme threshold cannot submit the dirty ordinary form', async t => {
  const { page, writes } = await fixture(t);
  await page.click('#tab-connections');
  await page.click('#runtime-toggle');
  await page.fill('#poll-interval-amount', '37');
  assert.equal(await page.locator('#save-button').isEnabled(), true);
  await page.click('#tab-extreme');
  await page.click('[data-extreme-market="binance_stocks"]');
  await page.click('#extreme-threshold-toggle');
  await page.fill('#extreme-thresh-5m', '9');
  // Let Chromium itself perform the implicit-submit algorithm. Record whether
  // it delivered a native submit, without racing an asynchronously reported request.
  await page.evaluate(() => {
    window.extremeTestNativeSubmits = 0;
    document.querySelector('#settings-form').addEventListener('submit', event => {
      if (event.isTrusted) window.extremeTestNativeSubmits += 1;
    });
  });
  await page.press('#extreme-thresh-5m', 'Enter');
  assert.equal(await page.evaluate(() => window.extremeTestNativeSubmits), 0, 'Enter implicitly submitted the ordinary settings form');
  assert.deepEqual(writes, []);
  // Defense in depth: even an explicitly dispatched ordinary submit is blocked on Extreme.
  await page.locator('#settings-form').dispatchEvent('submit', { bubbles: true, cancelable: true });
  await page.click('#save-extreme-thresholds');
  await page.waitForFunction(() => document.querySelector('#extreme-threshold-message').textContent.includes('已读回核对'));
  assert.deepEqual(writes.map(([url]) => url), ['/api/extreme-settings']);
  await page.click('#tab-connections');
  await page.click('#runtime-toggle');
  assert.equal(await page.inputValue('#poll-interval-amount'), '37');
  assert.equal(await page.locator('#save-button').isEnabled(), true);
});

const liveTime = '2026-11-19T16:35:22.123456789Z';
const rankNow = '2026-11-19T16:35:23Z';
const priceRank = { symbol: 'AAPL', market: 'binance_stocks', price: 123, change: 3, quote_time: liveTime };

test('stock browser shows the streaming bid, not as the rank price', async t => {
  const { page, writes } = await fixture(t, {
    now: rankNow,
    list: () => [{ symbol: 'AAPL', price: 121.25, price_kind: 'bid', state: 'fresh', quote_time: liveTime }],
    status: () => ({ stock_extreme_status: { catalog_count: 1, fresh_count: 1, historical_count: 0, unavailable_count: 0, connected: true, gainers: { '5m': [priceRank] } } })
  });
  await page.click('#tab-extreme');
  await page.click('[data-extreme-market="binance_stocks"]');
  await page.waitForSelector('#extreme-stock-table tbody tr');
  const row = page.locator('#extreme-stock-table tbody tr');
  assert.equal(await row.locator('td').nth(0).innerText(), '121.25 USD');
  assert.equal(await row.locator('td').nth(1).innerText(), '实时买一');
  assert.equal(await row.locator('time').getAttribute('datetime'), liveTime);
  assert.equal(await row.locator('time').innerText(), '2026-11-20 00:35:22.123456789 北京时间');
  assert.equal(await page.locator('#extreme-gainers-list .rank-price').innerText(), '123 USD');
  assert.deepEqual(writes, []);
});

test('stock empty reasons and always-visible source note remain clear on mobile without writing drafts', async t => {
  let scanner = { connected: true, quote_live_count: 0, fresh_count: 0, bid_rank: {} };
  const { page, writes } = await fixture(t, { now: rankNow, catalogConfigured: true, viewport: { width: 320, height: 900 }, status: () => ({ stock_extreme_status: scanner }) });
  await page.click('#tab-connections');
  await page.click('#runtime-toggle');
  await page.fill('#poll-interval-amount', '37');
  await page.click('#tab-extreme');
  assert.equal(await page.locator('[data-extreme-market="binance"]').innerText(), '币安数字货币');
  await page.click('[data-extreme-crypto="binance_futures"]');
  assert.match(await page.locator('#extreme-scope-label').innerText(), /合约/);
  await page.click('[data-extreme-market="binance_stocks"]');
  // Reading a missing catalog key may invalidate the initial stock generation.
  await page.locator('#refresh-status').dispatchEvent('click');
  await page.waitForFunction(() => document.querySelector('#extreme-gainers-empty').textContent.includes('没有新鲜'));
  assert.match(await page.locator('#extreme-gainers-empty').innerText(), /没有新鲜买一/);
  assert.equal(await page.locator('#extreme-rank-price-note').isVisible(), true);
  assert.equal(await page.locator('#extreme-source-details').getAttribute('open'), null);
  assert.match(await page.locator('#extreme-rank-price-note').innerText(), /Telegram.*原始价格.*不使用买一或快照/);
  scanner = { ...scanner, quote_live_count: 1, bid_rank: { gainers: { '5m': [{ ...priceRank, symbol: 'NVDA' }] } } };
  await page.locator('#refresh-status').dispatchEvent('click');
  await page.waitForFunction(() => document.querySelector('#extreme-gainers-list .rank-symbol')?.textContent === 'NVDA');
  assert.match(await page.locator('#extreme-losers-empty').innerText(), /下跌.*上涨.*参考/);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await page.click('#tab-connections');
  await page.click('#runtime-toggle');
  assert.equal(await page.inputValue('#poll-interval-amount'), '37');
  assert.deepEqual(writes, []);
});

test('diagnostics disclosure is read-only on mobile and never submits an unrelated dirty form', async t => {
  let reads = 0;
  const { page, writes } = await fixture(t, { viewport: { width: 320, height: 900 }, diagnostics: () => { reads++; return {}; } });
  assert.equal(reads, 0);
  await page.click('#tab-connections');
  await page.click('#runtime-toggle');
  await page.fill('#poll-interval-amount', '37');
  await page.click('#runtime-diagnostics > summary');
  await page.waitForFunction(() => document.querySelector('#diagnostics-message').textContent.includes('未知'));
  assert.equal(reads, 1);
  await page.click('#refresh-diagnostics');
  await page.waitForFunction(() => !document.querySelector('#refresh-diagnostics').disabled);
  assert.equal(reads, 2);
  assert.equal(await page.inputValue('#poll-interval-amount'), '37');
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  assert.deepEqual(writes, []);
});

const { diagnosticsFixture } = require('./diagnostics-fixture.cjs');
for (const textScale of [100, 200]) test(`diagnostics populated cards fit 320px at ${textScale}% text without writes`, async t => {
  const { page, writes } = await fixture(t, { viewport: { width: 320, height: 900 }, timezoneId: 'America/Los_Angeles', now: '2026-11-19T16:00:00Z', diagnostics: diagnosticsFixture });
  await page.click('#tab-connections');
  await page.click('#runtime-diagnostics > summary');
  await page.waitForSelector('[data-diagnostic="telegram.cursor"]');
  if (textScale === 200) await page.addStyleTag({ content: '.runtime-diagnostics, .runtime-diagnostics * { font-size: 200% !important; } .runtime-diagnostics * * { font-size: inherit !important; }' });
  assert.equal(await page.locator('[data-diagnostic="telegram.cursor"]').textContent(), '523');
  assert.match(await page.locator('[data-diagnostic="telegram.target_pause"]').textContent(), /2026-11-22 00:00:00/);
  const geometry = await page.evaluate(() => {
    const cards = [...document.querySelectorAll('.diagnostics-card')];
    return { viewport: innerWidth, scrollWidth: document.documentElement.scrollWidth, cardCount: cards.length,
      valuesFit: cards.every(card => [...card.querySelectorAll('dd')].every(dd => {
        const box = dd.getBoundingClientRect(), parent = card.getBoundingClientRect();
        return box.left >= parent.left && box.right <= parent.right && dd.scrollWidth <= dd.clientWidth + 1;
      })) };
  });
  t.diagnostic(JSON.stringify(geometry));
  assert.equal(geometry.cardCount, 5);
  assert.equal(geometry.valuesFit, true);
  assert.ok(geometry.scrollWidth <= geometry.viewport, JSON.stringify(geometry));
  assert.equal(await page.locator('[style], [onclick]').count(), 0);
  assert.deepEqual(writes, []);
});

const snapshotTime = '2026-11-19T17:36:22.987654321+01:00';
const displayRows = [
  [{ symbol: 'AAPL', price: 121.25, state: 'fresh', price_kind: 'bid', quote_time: liveTime }, '121.25 USD', '实时买一', '2026-11-20 00:35:22.123456789 北京时间'],
  [{ symbol: 'BRK/B', price: 501.25, state: 'snapshot', price_kind: 'bid', queried_at: snapshotTime }, '501.25 USD', '买一快照', '2026-11-20 00:36:22.987654321 北京时间'],
  [{ symbol: 'GOOG', price: 110, state: 'historical', price_kind: 'bid', quote_time: liveTime }, '110 USD', '历史买一', '2026-11-20 00:35:22.123456789 北京时间'],
  [{ symbol: 'MSFT', price: 111, state: 'historical', price_kind: 'bid', queried_at: snapshotTime }, '111 USD', '历史买一快照', '2026-11-20 00:36:22.987654321 北京时间'],
  [{ symbol: 'OLD', price: 112, state: 'historical', price_kind: 'price', quote_time: liveTime }, '112 USD', '历史价格', '2026-11-20 00:35:22.123456789 北京时间'],
  [{ symbol: 'PRICE', price: 113, state: 'fresh', price_kind: 'price', quote_time: liveTime, phase: 'PRE' }, '113 USD', '新鲜价格', '2026-11-20 00:35:22.123456789 北京时间'],
  [{ symbol: 'UNAVAILABLE-LONG/SYMBOL', state: 'unavailable' }, '—', '尚无可用报价']
];

for (const [width, timezoneId] of [[320, 'America/Los_Angeles'], [768, 'Asia/Shanghai'], [1440, 'Europe/Paris']]) {
  test(`stock browser renders all directory states at ${width}px in ${timezoneId}`, async t => {
    const { page, writes } = await fixture(t, {
      viewport: { width, height: 900 }, timezoneId, now: rankNow,
      list: () => displayRows.map(([item]) => item),
      status: () => ({ stock_extreme_status: {
        catalog_count: displayRows.length, fresh_count: 2, quote_live_count: 1, snapshot_count: 1, historical_count: 3, unavailable_count: 1,
        connected: true, last_receive: rankNow, bid_connections: 1, bid_subscribed: displayRows.length,
        snapshot_error: 'fixture only, must not be rendered', gainers: { '5m': [priceRank] }
      } })
    });
    await page.click('#tab-extreme');
    await page.click('[data-extreme-market="binance_stocks"]');
    await page.waitForSelector('#extreme-stock-table tbody tr');
    assert.equal(await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone), timezoneId);
    const rows = page.locator('#extreme-stock-table tbody tr');
    assert.equal(await rows.count(), displayRows.length);
    for (const [i, [item, price, label, stamp]] of displayRows.entries()) {
      const row = rows.nth(i), cells = row.locator('td'), time = row.locator('time');
      assert.equal(await row.getByRole('rowheader').innerText(), item.symbol);
      assert.equal(await cells.nth(0).innerText(), price);
      assert.equal(await cells.nth(1).innerText(), label);
      if (stamp) {
        assert.equal(await time.innerText(), stamp);
        assert.equal(await time.getAttribute('datetime'), item.queried_at ?? item.quote_time);
        assert.equal((await cells.nth(2).innerText()).startsWith('查询时间：'), Boolean(item.queried_at));
        if (item.phase) assert.match(await cells.nth(2).innerText(), /盘前/);
        else assert.doesNotMatch(await cells.nth(2).innerText(), /盘前|盘中|休市|停牌/);
      } else {
        assert.equal(await time.count(), 0);
        assert.equal(await cells.nth(2).innerText(), '—');
      }
    }
    assert.equal(await page.locator('#extreme-gainers-list .rank-price').innerText(), '123 USD');
    assert.match(await page.locator('#extreme-market-counts').innerText(), /目录 7.*新鲜 2（其中实时买一 1）.*买一快照 1.*历史 3.*尚无可用报价 1/);
    assert.match(await page.locator('#extreme-data-health').innerText(), /价格行情已连接.*买一快照查询失败/);
    assert.doesNotMatch(await page.locator('#extreme-panel').textContent(), /fixture only/);
    await page.locator('#extreme-source-details summary').click();
    assert.match(await page.locator('#extreme-source-diagnostics').innerText(), /买一连接数：1.*已订阅标的：7/);
    assert.match(await page.locator('#extreme-source-scope').innerText(), /榜单优先使用实时买一.*Telegram 通知仍只用原始价格.*不使用买一或快照/);
    const geometry = await page.evaluate(() => {
      const root = document.documentElement, table = document.querySelector('#extreme-stock-table');
      const tableBox = table.getBoundingClientRect();
      const timesFit = [...table.querySelectorAll('time')].every(time => {
        const cell = time.closest('td').getBoundingClientRect();
        const range = document.createRange();
        range.selectNodeContents(time);
        const rects = [...range.getClientRects()];
        return rects.length > 0 && rects.every(rect => rect.left >= cell.left && rect.right <= cell.right && rect.top >= cell.top && rect.bottom <= cell.bottom) &&
          parseFloat(getComputedStyle(time).fontSize) >= 12;
      });
      return { viewport: root.clientWidth, scrollWidth: root.scrollWidth, tableLeft: tableBox.left, tableRight: tableBox.right, timesFit };
    });
    t.diagnostic(JSON.stringify(geometry));
    assert.equal(geometry.viewport, width);
    assert.ok(geometry.scrollWidth <= width && geometry.tableLeft >= 0 && geometry.tableRight <= width && geometry.timesFit, JSON.stringify(geometry));
    assert.equal(await page.locator('[style], [onclick]').count(), 0);
    assert.deepEqual(writes, []);
  });
}
