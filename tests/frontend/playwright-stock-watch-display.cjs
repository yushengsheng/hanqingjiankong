'use strict';
// Loopback synthetic payloads only; block nonlocal traffic and all writes.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { createServer } = require('node:http');
const { createHash } = require('node:crypto');
const { chromium } = require('playwright-core');
const assetsDir = process.env.MW_PANEL_ASSETS || path.resolve(__dirname, '../../internal/webpanel/assets');
const evidence = process.env.MW_WATCH_EVIDENCE || path.resolve(__dirname, '../../../gates-iteration');
const assets = Object.fromEntries(['index.html', 'app.js', 'app.css'].map(name => [name, fs.readFileSync(path.join(assetsDir, name))]));
const now = '2026-11-28T02:00:00.123Z', query = '2026-11-28T01:59:00.456789Z', historical = '2026-11-27T22:00:00.987654321Z';
const strategy = { id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m' };
const symbols = ['AAPL', 'NVDA', 'VOO', 'QQQ'];
const config = { revision: 'chrome-watch-r1', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s', markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols, strategies: [strategy] } } };
const quote = symbol => ({ market: 'alpaca', symbol, price: 0, feed: 'binance-stock-midpoint', phase: 'C', status: 'market_closed' });
const references = [
  { symbol: 'AAPL', price: 358.2, price_kind: 'bid', state: 'snapshot', queried_at: query, display_only: true },
  { symbol: 'NVDA', price: 149.8, price_kind: 'bid', state: 'fresh', quote_time: now, display_only: true },
  { symbol: 'VOO', price: 500, price_kind: 'bid', state: 'historical', quote_time: historical, display_only: true },
  { symbol: 'QQQ', price: 600, price_kind: 'price', state: 'historical', quote_time: historical, display_only: true },
];
const base = { running: true, dry_run: true, watch_quotes: symbols.map(quote), last_results: symbols.map(symbol => ({ ...quote(symbol), window: '1h' })), stock_extreme_status: { connected: true, catalog_count: 4, fresh_count: 0, quote_live_count: 0, historical_count: 2, unavailable_count: 0, gainers: {}, losers: {}, bid_rank: { gainers: {}, losers: {} } } };

test('Chromium 320px: four reference sources retain real times, unchanged alert cells and an empty live board', async t => {
  let includeReferences = false;
  const requests = [], blocked = [], errors = [];
  const server = createServer((req, res) => {
    requests.push({ method: req.method, url: req.url });
    if (req.method !== 'GET') { blocked.push(req.method + ' ' + req.url); res.writeHead(405).end(); return; }
    if (req.url === '/favicon.ico') { res.writeHead(204).end(); return; }
    const file = { '/': 'index.html', '/assets/app.js': 'app.js', '/assets/app.css': 'app.css' }[req.url];
    if (file) { res.writeHead(200, { 'Content-Type': file.endsWith('html') ? 'text/html; charset=utf-8' : file.endsWith('js') ? 'application/javascript' : 'text/css' }).end(assets[file]); return; }
    const body = { '/api/session': { csrf: 'synthetic' }, '/api/settings': config, '/api/status': { ...base, ...(includeReferences ? { stock_watch_display: references } : {}) }, '/api/binance-stocks-catalog': { revision: 'chrome-catalog', configured: true, symbol_count: 4, checked_at: query }, '/api/webhook/status': { configured: false, revision: config.revision, dry_run: true, cooldown_seconds: 0, last_test: null }, '/api/stock-extreme-symbols': { total: 0, items: [] }, '/api/spot-extreme-symbols': { total: 0, items: [] } }[new URL(req.url, 'http://fixture.test').pathname];
    if (body === undefined) { blocked.push(req.url); res.writeHead(404).end(); return; }
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(body));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise(resolve => { server.close(resolve); server.closeAllConnections(); }));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({ executablePath: process.env.MW_CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--no-first-run'] });
  t.after(() => browser.close());
  const context = await browser.newContext({ viewport: { width: 320, height: 900 }, timezoneId: 'America/Los_Angeles', serviceWorkers: 'block' });
  await context.route('**/*', route => {
    if (new URL(route.request().url()).origin === origin && route.request().method() === 'GET') return route.continue();
    blocked.push(route.request().method() + ' ' + route.request().url()); return route.abort();
  });
  await context.routeWebSocket('**/*', socket => { blocked.push(socket.url()); socket.close(); });
  await context.addInitScript(stamp => {
    const RealDate = Date;
    window.Date = class extends RealDate { constructor(...args) { super(...(args.length ? args : [stamp])); } static now() { return RealDate.parse(stamp); } };
  }, now);
  const page = await context.newPage(); page.setDefaultTimeout(5000);
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()); });
  await page.goto(origin);
  await page.waitForFunction(() => document.querySelector('#status-updated')?.textContent.startsWith('状态读取于') && !document.querySelector('#refresh-status').disabled);
  await page.click('[data-market-switch="alpaca"]');
  const alertCells = () => page.locator('#watch-table tbody tr').evaluateAll(rows => rows.map(row => [...row.querySelectorAll('td[data-column="change"], td[data-column="status"], td[data-column="actions"]')].map(cell => cell.outerHTML)));
  const baseline = await alertCells(); includeReferences = true;
  await page.click('#refresh-status');
  await page.waitForFunction(() => !document.querySelector('#refresh-status').disabled && document.querySelector('.quote-provenance'));
  assert.deepEqual(await alertCells(), baseline);
  const rows = await page.locator('#watch-table tbody tr').evaluateAll(rows => rows.map(row => ({ symbol: row.dataset.symbol, price: row.querySelector('.quote-price').textContent, provenance: row.querySelector('.quote-provenance').textContent, stamp: row.querySelector('.quote-stamp').textContent, raw: row.querySelector('.quote-stamp').dateTime, details: row.querySelector('.quote-details').textContent, change: row.querySelector('td[data-column="change"]').textContent })));
  assert.deepEqual(rows.map(row => row.price), ['358.2 USD', '149.8 USD', '500 USD', '600 USD']);
  for (const [index, label] of ['买一快照', '买一参考', '历史买一', '历史原价'].entries()) {
    assert.match(rows[index].provenance, new RegExp(label + '.*仅展示.*不用于警报'));
    assert.equal(rows[index].change, '—'); assert.equal(rows[index].raw, references[index].queried_at || references[index].quote_time);
    assert.match(rows[index].details, /原警报报价：—.*market_closed/);
  }
  assert.match(rows[0].stamp, /^查询时间：2026-11-28 09:59:00.456789 北京时间$/);
  assert.doesNotMatch(rows[0].stamp, /报价/);
  const summary = page.locator('#watch-table tbody tr').first().locator('.quote-details > summary');
  await summary.click(); assert.equal(await summary.evaluate(el => el.parentElement.open), true);
  assert.match(await page.locator('#watch-table thead').textContent(), /参考价（USD）/);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, 'no page-level overflow at 320px');
  fs.mkdirSync(evidence, { recursive: true });
  await page.screenshot({ path: path.join(evidence, 'stock-watch-320px.png'), fullPage: true, animations: 'disabled' });
  await page.click('#tab-extreme'); await page.click('[data-extreme-market="binance_stocks"]');
  assert.equal(await page.locator('#extreme-gainers-list .rank-symbol').count(), 0);
  assert.equal(await page.locator('#extreme-losers-list .rank-symbol').count(), 0);
  assert.match(await page.locator('#extreme-gainers-empty').textContent(), /没有新鲜.*不据此判断交易时段/);
  assert.deepEqual(blocked, []); assert.deepEqual(errors, []);
  fs.writeFileSync(path.join(evidence, 'stock-watch-320px.json'), JSON.stringify({ synthetic: true, width: 320, manifest: Object.fromEntries(Object.entries(assets).map(([name, bytes]) => [name, createHash('sha256').update(bytes).digest('hex')])), rows, unchangedAlertCells: true, liveBoardEmpty: true, requests, blocked, errors }, null, 2) + '\n');
});
