'use strict';
// Real bundled DOM, synthetic read-only responses; no upstream or notifications.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM, VirtualConsole } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const now = '2026-11-28T02:00:00.123Z';
const queried = '2026-11-28T01:59:00.456789Z';
const strategy = { id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m' };
const settings = () => ({ revision: 'watch-r1', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s', markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: ['AAPL'], strategies: [strategy] } } });
const quote = (symbol = 'AAPL') => ({ market: 'alpaca', symbol, status: 'market_closed', price: 0, bid: 0, ask: 0, phase: 'C', feed: 'binance-stock-midpoint' });
const snapshot = (symbol = 'AAPL', price = 358.2) => ({ symbol, price, state: 'snapshot', price_kind: 'bid', queried_at: queried, phase: 'C', display_only: true });
const status = () => ({ running: true, dry_run: true, watch_quotes: [quote()], last_results: [{ ...quote(), window: '1h' }], stock_watch_display: [snapshot()], stock_extreme_status: { connected: true, catalog_count: 1, fresh_count: 0, historical_count: 0, unavailable_count: 0, quote_live_count: 0, bid_rank: { gainers: {}, losers: {} }, gainers: {}, losers: {} } });
const until = async (fn, label) => { for (let i = 0; i < 200; i++) { if (fn()) return; await new Promise(r => setTimeout(r, 5)); } assert.fail('Timed out: ' + label); };
const deferred = () => { let release; const promise = new Promise(resolve => { release = resolve; }); return { promise, release }; };
async function boot(t, { data = status(), config = settings(), statusRoute, catalogRoute } = {}) {
  const errors = [], calls = [];
  const vc = new VirtualConsole(); vc.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'), { url: 'https://watch.fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: vc });
  const w = dom.window, $ = selector => w.document.querySelector(selector), RealDate = w.Date;
  w.Date = class extends RealDate { constructor(...args) { super(...(args.length ? args : [now])); } static now() { return RealDate.parse(now); } };
  t.after(async () => { await new Promise(resolve => setImmediate(resolve)); w.close(); assert.deepEqual(errors, []); assert.ok(calls.every(call => call.method === 'GET')); });
  w.fetch = async (url, options) => {
    const target = new URL(url, w.location.href); calls.push({ url, method: options.method });
    assert.equal(target.origin, w.location.origin); assert.equal(options.method, 'GET');
    const bodies = { '/api/session': { csrf: 'synthetic' }, '/api/settings': config, '/api/status': statusRoute || (() => data), '/api/webhook/status': { configured: false, dry_run: true, revision: config.revision, last_test: null, cooldown_seconds: 0 }, '/api/binance-stocks-catalog': catalogRoute || { revision: 'catalog-r1', configured: true, symbol_count: 1, checked_at: queried }, '/api/spot-extreme-symbols': { total: 0, items: [] }, '/api/stock-extreme-symbols': { total: 0, items: [] } };
    assert.ok(Object.hasOwn(bodies, target.pathname), url);
    const body = bodies[target.pathname];
    return { ok: true, status: 200, json: async () => structuredClone(await (typeof body === 'function' ? body() : body)) };
  };
  w.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
  await until(() => $('#status-updated')?.textContent.startsWith('状态读取于') && !$('#refresh-status').disabled, 'initial status');
  $('[data-market-switch="alpaca"]').click();
  const row = symbol => $(`#watch-table tbody tr[data-symbol="${symbol}"]`);
  const refresh = async () => { $('#refresh-status').click(); await until(() => !$('#refresh-status').disabled, 'status refresh'); };
  return { $, w, row, calls, refresh };
}

test('zero closed alert quote displays the directory bid snapshot without altering alert cells', async t => {
  const data = status(), before = structuredClone(data);
  const { $, row } = await boot(t, { data });
  const cell = row('AAPL').querySelector('td[data-column="price"]');
  assert.equal(cell.querySelector('.quote-price').textContent, '358.2 USD');
  assert.match(cell.querySelector('.quote-provenance').textContent, /买一快照.*仅展示.*不用于警报/);
  assert.match(cell.querySelector('.quote-stamp').textContent, /^查询时间：2026-11-28 09:59:00.456789 北京时间$/);
  assert.equal(cell.querySelector('.quote-stamp').dateTime, queried);
  assert.doesNotMatch(cell.querySelector('.quote-stamp').textContent, /报价/);
  assert.match(cell.querySelector('.quote-details').textContent, /展示参考价：358.2 USD/);
  assert.match(cell.querySelector('.quote-details').textContent, /原警报报价.*—.*market_closed/s);
  assert.equal(row('AAPL').querySelector('td[data-column="change"]').textContent, '—');
  assert.match(row('AAPL').querySelector('.row-status').textContent, /市场休市.*不可评估/);
  assert.match($('#watch-table thead').textContent, /参考价（USD）/);
  assert.deepEqual(data, before, 'display selection cannot mutate the alert payload');
  $('#tab-extreme').click(); $('[data-extreme-market="binance_stocks"]').click();
  assert.equal($('#extreme-gainers-list').children.length, 0);
  assert.equal($('#extreme-losers-list').children.length, 0);
  assert.match($('#extreme-gainers-empty').textContent, /没有新鲜.*不据此判断交易时段/);
});

test('directory references label fresh bid, historical bid and historical original price with their real source times', async t => {
  const config = settings(); config.markets.alpaca.symbols = ['AAPL', 'NVDA', 'VOO', 'QQQ'];
  const source = '2026-11-27T23:59:00.987654321Z';
  const data = status();
  data.watch_quotes = config.markets.alpaca.symbols.map(quote);
  data.last_results = config.markets.alpaca.symbols.map(symbol => ({ ...quote(symbol), window: '1h' }));
  data.stock_watch_display = [snapshot(), { symbol: 'NVDA', price: 149.8, price_kind: 'bid', state: 'fresh', quote_time: now, display_only: true }, { symbol: 'VOO', price: 500, price_kind: 'bid', state: 'historical', quote_time: source, display_only: true }, { symbol: 'QQQ', price: 600, price_kind: 'price', state: 'historical', quote_time: source, display_only: true }];
  const { row } = await boot(t, { data, config });
  for (const [symbol, label, time] of [['AAPL', '买一快照', queried], ['NVDA', '买一参考', now], ['VOO', '历史买一', source], ['QQQ', '历史原价', source]]) {
    const cell = row(symbol).querySelector('td[data-column="price"]');
    assert.match(cell.querySelector('.quote-provenance').textContent, new RegExp(label + '.*仅展示.*不用于警报'));
    assert.doesNotMatch(cell.textContent, /实时买一|新鲜价格|正在观察/);
    assert.equal(cell.querySelector('.quote-stamp').dateTime, time);
    if (symbol !== 'AAPL') assert.match(cell.querySelector('.quote-stamp').textContent, /源时间/);
    assert.equal(row(symbol).querySelector('td[data-column="change"]').textContent, '—');
  }
});

test('qualified fresh midpoint stays primary and directory price cannot change aggregates, alert status or price sorting', async t => {
  const data = status(), config = settings(); config.markets.alpaca.symbols = ['AAPL', 'NVDA'];
  const midpoint = { ...quote(), status: 'watching', price: 100, bid: 99, ask: 101, quote_time: now };
  data.watch_quotes = [midpoint, { ...quote('NVDA'), price: 50, quote_time: queried }];
  data.last_results = [{ ...midpoint, status: 'observed', anchor_price: 80, change_percent: 25, window: '1h' }, { ...quote('NVDA'), price: 50, window: '1h' }];
  data.stock_watch_display = [snapshot('AAPL', 9999), snapshot('NVDA', 1)];
  const baseline = structuredClone(data); delete baseline.stock_watch_display;
  const old = await boot(t, { data: baseline, config }), next = await boot(t, { data, config });
  const alertMarkup = row => [...row.querySelectorAll('td[data-column="change"], td[data-column="status"], td[data-column="actions"]')].map(cell => cell.outerHTML);
  for (const symbol of config.markets.alpaca.symbols) assert.deepEqual(alertMarkup(next.row(symbol)), alertMarkup(old.row(symbol)));
  assert.equal(next.row('AAPL').querySelector('.quote-price').textContent, '100 USD');
  assert.match(next.row('AAPL').querySelector('.quote-provenance').textContent, /原警报报价.*中间价/);
  assert.equal(next.row('NVDA').querySelector('.quote-price').textContent, '1 USD');
  for (const view of [old, next]) view.$('[data-sort="price"]').click();
  assert.deepEqual([...next.$('#watch-table tbody').children].map(row => row.dataset.symbol), [...old.$('#watch-table tbody').children].map(row => row.dataset.symbol));
  assert.equal(next.row('AAPL').querySelector('td[data-column="change"]').textContent, '+25%');
});

for (const [name, change] of Object.entries({
  'unknown state': item => ({ ...item, state: 'live' }),
  'unknown metric': item => ({ ...item, price_kind: 'midpoint' }),
  'non-display item': item => ({ ...item, display_only: false }),
  NaN: item => ({ ...item, price: NaN }),
  Infinity: item => ({ ...item, price: Infinity }),
  'string price': item => ({ ...item, price: '358.2' }),
  'zero price': item => ({ ...item, price: 0 }),
  'future query': item => ({ ...item, queried_at: '2026-11-28T02:00:01Z' }),
  'submillisecond future query': item => ({ ...item, queried_at: '2026-11-28T02:00:00.123000001Z' }),
  'timezone-less query': item => ({ ...item, queried_at: '2026-11-28T01:59:00' }),
  'missing query': item => ({ ...item, queried_at: undefined }),
  'ambiguous times': item => ({ ...item, quote_time: now }),
  'wrong market': item => ({ ...item, market: 'alpaca' }),
  'wrong symbol': item => ({ ...item, symbol: 'aapl' }),
  'future source': item => ({ ...item, state: 'historical', queried_at: undefined, quote_time: '2026-11-28T02:00:01Z' }),
  'unavailable price': item => ({ ...item, state: 'unavailable' }),
})) test('reference validation fails closed: ' + name, async t => {
  const data = status(); data.stock_watch_display = [change(snapshot())];
  const { row } = await boot(t, { data });
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
  assert.equal(row('AAPL').querySelector('.quote-provenance'), null);
});

for (const items of [[snapshot(), snapshot('AAPL', 1)], [snapshot(), snapshot('NOT-SAVED', 1)]]) test('duplicate or mismatched identities reject the entire reference set', async t => {
  const data = status(); data.stock_watch_display = items;
  const { row } = await boot(t, { data });
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
});

test('old status without the additive field keeps historical original metadata but never invents a live source', async t => {
  const data = status(); delete data.stock_watch_display;
  data.watch_quotes = [{ ...quote(), price: 123, bid: 122, ask: 124, quote_time: queried }];
  const { row } = await boot(t, { data });
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '123 USD');
  assert.match(row('AAPL').querySelector('.quote-provenance').textContent, /历史原警报报价/);
  assert.equal(row('AAPL').querySelector('.quote-stamp').dateTime, queried);
  assert.match(row('AAPL').querySelector('.quote-details').textContent, /binance-stock-midpoint.*保留报价.*不可评估/);
});

test('pre-hide status cannot replace a reference while the resumed status is held', async t => {
  const old = deferred(), resumed = deferred(); let reads = 0;
  const { $, w, row } = await boot(t, { statusRoute: () => [status(), old.promise, resumed.promise][reads++] });
  let hidden = false; Object.defineProperty(w.document, 'hidden', { get: () => hidden });
  const visibility = value => { hidden = value; w.document.dispatchEvent(new w.Event('visibilitychange')); };
  $('#refresh-status').click(); await until(() => reads === 2, 'old status starts');
  visibility(true); visibility(false);
  const late = status(); late.stock_watch_display = [snapshot('AAPL', 999)];
  old.release(late);
  await until(() => reads === 3, 'replacement status starts');
  assert.equal($('#refresh-status').disabled, true);
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '358.2 USD');
  assert.match(row('AAPL').querySelector('.quote-provenance').textContent, /上次读取.*非实时/);
  const fresh = status(); fresh.stock_watch_display = [snapshot('AAPL', 444)]; resumed.release(fresh);
  await until(() => !$('#refresh-status').disabled, 'replacement settles');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '444 USD');
  assert.doesNotMatch(row('AAPL').querySelector('.quote-provenance').textContent, /上次读取|实时买一/);
});

test('verified settings revision discards reference and fences a held old response', async t => {
  const old = deferred(), current = deferred(), config = settings(); let reads = 0;
  const { $, row, refresh } = await boot(t, { config, statusRoute: () => [status(), old.promise, current.promise][reads++] });
  $('#refresh-status').click(); await until(() => reads === 2, 'old revision status');
  config.revision = 'watch-r2'; $('#reload-button').click();
  await until(() => $('#revision-label').textContent.includes('watch-r2') && !$('#settings-fields').disabled, 'new settings applied');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
  old.release(status()); await until(() => reads === 3, 'new revision status pending');
  assert.equal($('#refresh-status').disabled, true, 'reload has started its replacement request');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
  current.release(status()); await until(() => !$('#refresh-status').disabled, 'new revision settles');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '358.2 USD');
});

test('credential revision fences pre-change status and clear must be observed applied before replacing the reference', async t => {
  let catalog = { revision: 'catalog-r1', configured: true, symbol_count: 1, checked_at: queried };
  const old = deferred(), applying = deferred(), cleared = deferred(); let reads = 0;
  const { $, row } = await boot(t, { catalogRoute: () => catalog, statusRoute: () => [status(), old.promise, applying.promise, cleared.promise][reads++] });
  await until(() => !$('#binance-catalog-refresh').disabled, 'initial credential read');
  $('#refresh-status').click(); await until(() => reads === 2, 'old credential status starts');
  catalog = { revision: 'catalog-r2', configured: false };
  $('#tab-connections').click(); $('#binance-catalog-refresh').click();
  await until(() => $('#binance-catalog-badge').textContent === '未配置', 'credential clear observed');
  assert.match(row('AAPL').querySelector('.quote-provenance').textContent, /上次读取.*非实时/);
  const late = status(); late.stock_watch_display = [snapshot('AAPL', 999)]; old.release(late);
  await until(() => reads === 3, 'post-credential status starts');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '358.2 USD');
  assert.match(row('AAPL').querySelector('.quote-provenance').textContent, /上次读取.*非实时/);
  applying.release(late); await until(() => !$('#refresh-status').disabled, 'pre-apply scanner response settles');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '358.2 USD');
  assert.match(row('AAPL').querySelector('.quote-provenance').textContent, /上次读取.*非实时/);
  $('#tab-monitor').click(); $('#refresh-status').click(); await until(() => reads === 4, 'applied scanner pending');
  const empty = status(); empty.stock_watch_display = []; empty.stock_extreme_status = { catalog_count: 0, connected: false, bid_connections: 0, quote_live_count: 0 };
  cleared.release(empty); await until(() => !$('#refresh-status').disabled, 'clear applied');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
});

test('restored session clears display references and old-session status cannot refill the new pending session', async t => {
  const old = deferred(), restored = deferred(); let reads = 0;
  const { $, w, row } = await boot(t, { statusRoute: () => [status(), old.promise, restored.promise][reads++] });
  $('#refresh-status').click(); await until(() => reads === 2, 'old session pending');
  const event = new w.Event('pageshow'); Object.defineProperty(event, 'persisted', { value: true }); w.dispatchEvent(event);
  await until(() => reads === 3, 'restored session status pending');
  $('[data-market-switch="alpaca"]').click();
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
  const late = status(); late.stock_watch_display = [snapshot('AAPL', 999)]; old.release(late);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal($('#refresh-status').disabled, true);
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '—');
  restored.release(status()); await until(() => !$('#refresh-status').disabled, 'restored session verified');
  assert.equal(row('AAPL').querySelector('.quote-price').textContent, '358.2 USD');
});
