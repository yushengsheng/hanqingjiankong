'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM, VirtualConsole } = require('jsdom');

const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const html = fs.readFileSync(path.join(assets, 'index.html'), 'utf8');
const script = fs.readFileSync(path.join(assets, 'app.js'), 'utf8');
const defaultSettings = {
  revision: 'fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s',
  markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } },
};

async function waitFor(condition, label) {
  for (let i = 0; i < 200; i++) {
    if (condition()) return;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.fail(`Timed out waiting for ${label}`);
}

async function boot(t, { status = {}, settings = defaultSettings, directory = [], routes = {}, now, fakeTimers = false } = {}) {
  const errors = [];
  const console = new VirtualConsole();
  console.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(html, { url: 'https://fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: console });
  const w = dom.window;
  let clock;
  if (now) {
    const RealDate = w.Date;
    clock = RealDate.parse(now);
    w.Date = class extends RealDate {
      constructor(...args) { super(...(args.length ? args : [clock])); }
      static now() { return clock; }
    };
  }
  const timers = new Map();
  if (fakeTimers) {
    assert.ok(now, 'fake timers require a fixed starting time');
    let serial = 0;
    w.setTimeout = (callback, delay) => {
      const id = ++serial;
      timers.set(id, { callback, at: clock + Math.max(0, delay) });
      return id;
    };
    w.clearTimeout = id => timers.delete(id);
  }
  const $ = selector => w.document.querySelector(selector);
  t.after(async () => {
    await new Promise(resolve => setImmediate(resolve));
    w.close();
    assert.deepEqual(errors, []);
  });
  const calls = [];
  w.fetch = async (url, options) => {
    const target = new URL(url, w.location.href);
    calls.push([options?.method, target.pathname]);
    assert.equal(target.origin, w.location.origin);
    assert.equal(options?.method, 'GET');
    const bodies = {
      '/api/session': { csrf: 'fixture' },
      '/api/settings': settings,
      '/api/status': { running: true, dry_run: true, ...status },
      '/api/webhook/status': { configured: false, dry_run: true, revision: 'fixture', last_test: null, cooldown_seconds: 0 },
      '/api/binance-stocks-catalog': { revision: 'fixture-catalog', configured: false },
      '/api/stock-extreme-symbols': { total: directory.length, items: directory },
      '/api/spot-extreme-symbols': { total: 0, items: [] },
      ...routes,
    };
    assert.ok(Object.hasOwn(bodies, target.pathname), `Unexpected fixture route: ${url}`);
    const body = bodies[target.pathname];
    const result = await (typeof body === 'function' ? body(target) : body);
    return { ok: true, status: 200, json: async () => structuredClone(result) };
  };
  w.eval(script);
  await waitFor(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'runtime status');
  const advanceClock = ms => {
    const target = clock + ms;
    for (;;) {
      const next = [...timers.entries()].sort(([, a], [, b]) => a.at - b.at)[0];
      if (!next || next[1].at > target) break;
      const [id, { callback, at }] = next;
      clock = at;
      timers.delete(id);
      callback();
    }
    clock = target;
  };
  return { $, w, calls, advanceClock };
}

const stockTime = '2026-11-19T16:00:00Z';
const stockRow = { market: 'binance_stocks', symbol: 'AAPL', price: 123, change: 1.25, quote_time: stockTime };
const stockStatusAt = quote_time => ({ connected: true, catalog_count: 5, fresh_count: 4, historical_count: 1, unavailable_count: 0,
  gainers: { '5m': [{ ...stockRow, quote_time }] }, losers: { '5m': [{ ...stockRow, quote_time, symbol: 'MSFT', change: -1.25 }] },
});
const stockStatus = stockStatusAt(stockTime);
const selectWindow = ($, window) => $(`[data-extreme-window="${window}"]`).click();
const selectedWindow = $ => $('[data-extreme-window][aria-pressed="true"]').dataset.extremeWindow;
const openStocks = $ => { $('#tab-extreme').click(); $('[data-extreme-market="binance_stocks"]').click(); };
const deferred = () => {
  let release;
  const promise = new Promise(resolve => { release = resolve; });
  return { promise, release };
};
const visibility = w => {
  let hidden = false;
  Object.defineProperty(w.document, 'hidden', { get: () => hidden });
  return value => {
    hidden = value;
    w.document.dispatchEvent(new w.Event('visibilitychange'));
  };
};

test('rank windows default by market and retain an explicit selection', async t => {
  const { $, calls } = await boot(t, { now: stockTime, status: { stock_extreme_status: stockStatus } });
  $('#tab-extreme').click();
  assert.equal(selectedWindow($), '24h', 'crypto keeps its 24h initial window');
  openStocks($);
  assert.equal(selectedWindow($), '5m', 'stock rank initially opens the 5m window');
  assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'AAPL');
  assert.equal($('#extreme-losers-list .rank-symbol').textContent, 'MSFT');
  selectWindow($, '24h');
  $('[data-extreme-market="binance"]').click();
  selectWindow($, '4h');
  openStocks($);
  assert.equal(selectedWindow($), '24h', 'explicit 24h must not be overridden');
  $('[data-extreme-market="binance"]').click();
  assert.equal(selectedWindow($), '4h');
  assert.ok(calls.every(([method]) => method === 'GET'), 'switching ranking windows never writes rank or alert settings');
});

test('stocks use one labelled buy-bid board for both directions, with original price available for a window without bids', async t => {
  const bid = { ...stockRow, symbol: 'NVDA', price: 201, quote_time: '2026-11-19T16:00:00.123Z' };
  const { $ } = await boot(t, { now: '2026-11-19T16:00:05Z', status: { stock_extreme_status: {
    ...stockStatus, quote_live_count: 1,
    gainers: { ...stockStatus.gainers, '1h': [stockRow] },
    bid_rank: { gainers: { '5m': [bid] }, losers: { '5m': [] } },
  } } });
  openStocks($);
  assert.match($('#extreme-gainers-title').textContent, /实时买一/);
  assert.match($('#extreme-losers-title').textContent, /实时买一/);
  assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'NVDA');
  assert.equal($('#extreme-losers-list').children.length, 0, 'never fill the opposite side from original prices');
  assert.match($('#extreme-losers-empty').textContent, /买一.*参考/);
  const time = $('#extreme-gainers-list time');
  assert.equal(time.getAttribute('datetime'), bid.quote_time);
  assert.equal(time.textContent, '2026-11-20 00:00:00.123 北京时间');
  selectWindow($, '1h');
  assert.match($('#extreme-gainers-title').textContent, /原始价格/);
  assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'AAPL');
  selectWindow($, '24h');
  assert.match($('#extreme-gainers-empty').textContent, /买一.*参考/);
  $('[data-extreme-market="binance"]').click();
  assert.equal($('#extreme-gainers-title').textContent, '涨幅榜');
});

test('successful status containing only stale buy-one rows falls back to both original-price directions', async t => {
  const oldBid = { ...stockRow, symbol: 'NVDA' };
  const now = '2026-11-19T16:02:00Z';
  const { $ } = await boot(t, { now, status: { stock_extreme_status: {
    ...stockStatusAt(now),
    bid_rank: { gainers: { '5m': [oldBid] }, losers: { '5m': [{ ...oldBid, symbol: 'TSLA', change: -4 }] } },
  } } });
  openStocks($);
  assert.match($('#extreme-gainers-title').textContent, /原始价格/);
  assert.match($('#extreme-losers-title').textContent, /原始价格/);
  assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'AAPL');
  assert.equal($('#extreme-losers-list .rank-symbol').textContent, 'MSFT');
  assert.equal($('#connection-badge').textContent, '服务器已连接');
});

test('suspended stock rankings stay last-read until a held status refresh is verified', async t => {
  const at = '2026-11-19T16:00:00Z';
  const bid = { ...stockRow, symbol: 'NVDA', quote_time: at };
  const statusFor = row => ({ running: true, dry_run: true, stock_extreme_status: {
    ...stockStatus, bid_rank: { gainers: { '5m': [row] } },
  } });
  let response = statusFor(bid);
  const { $, w, advanceClock } = await boot(t, { now: at, routes: { '/api/status': () => response } });
  openStocks($);
  assert.match($('#extreme-gainers-title').textContent, /实时买一/);
  assert.equal($('#extreme-losers-list').children.length, 0);
  const notice = $('#extreme-overview-notify').textContent;

  const visibilityChange = visibility(w);
  visibilityChange(true);
  advanceClock(120_000);
  let release;
  response = new Promise(resolve => { release = resolve; });
  const recovered = statusFor({ ...bid, symbol: 'AMZN', quote_time: new w.Date().toISOString() });
  try {
    visibilityChange(false);
    assert.equal($('#refresh-status').disabled, true, 'status refresh is pending');
    for (const side of ['gainers', 'losers']) {
      assert.match($(`#extreme-${side}-title`).textContent, /买一（上次读取）/);
      assert.doesNotMatch($(`#extreme-${side}-title`).textContent, /实时买一/);
    }
    assert.match($('#extreme-gainers-list .rank-quote-time').textContent, /上次读取 · 非实时/);
    assert.equal($('#extreme-gainers-list time').getAttribute('datetime'), at);
    assert.equal($('#extreme-losers-list').children.length, 0, 'retained bid board does not mix directions with original prices');
    assert.equal($('#extreme-overview-notify').textContent, notice);
  } finally { release(recovered); }
  await waitFor(() => $('#extreme-gainers-list .rank-symbol')?.textContent === 'AMZN', 'fresh bid after resume');
  assert.match($('#extreme-gainers-title').textContent, /实时买一/);
});

test('a fresh-stamped status started before hiding cannot verify the resumed stock board', async t => {
  const at = '2026-11-19T16:00:00Z';
  const statusFor = (symbol, quote_time) => ({ running: true, dry_run: true, stock_extreme_status: {
    ...stockStatus, bid_rank: { gainers: { '5m': [{ ...stockRow, symbol, quote_time }] } },
  } });
  const initial = statusFor('NVDA', at);
  const old = deferred();
  const resumed = deferred();
  let reads = 0;
  const { $, w, advanceClock } = await boot(t, { now: at, fakeTimers: true, routes: {
    '/api/status': () => [initial, old.promise, resumed.promise][reads++],
  } });
  openStocks($);
  assert.match($('#extreme-gainers-title').textContent, /实时买一/);
  const visibilityChange = visibility(w);
  try {
    $('#refresh-status').click();
    await waitFor(() => reads === 2, 'pre-hide status request');
    visibilityChange(true);
    advanceClock(120_000);
    visibilityChange(false);
    assert.equal(reads, 2, 'the pre-hide request is still in flight');
    assert.match($('#extreme-gainers-title').textContent, /买一（上次读取）/);

    old.release(statusFor('TSLA', new w.Date().toISOString()));
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(reads, 2, 'the post-resume request has not started');
    assert.match($('#extreme-gainers-title').textContent, /买一（上次读取）/);
    assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'NVDA');
    advanceClock(0);
    await waitFor(() => reads === 3, 'one post-resume request after the old request retires');
    assert.equal($('#refresh-status').disabled, true, 'the post-resume request has not completed');
  } finally {
    old.release(initial);
    resumed.release(statusFor('AMZN', new w.Date().toISOString()));
  }
  await waitFor(() => $('#extreme-gainers-list .rank-symbol')?.textContent === 'AMZN', 'verified resumed board');
  assert.match($('#extreme-gainers-title').textContent, /实时买一/);
  assert.equal(reads, 3);
});

test('restoring the authenticated page starts a new stock status read despite a held old request', async t => {
  const statusFor = symbol => ({ running: true, dry_run: true, stock_extreme_status: {
    ...stockStatus, gainers: { '5m': [{ ...stockRow, symbol }] },
  } });
  const old = deferred();
  let reads = 0;
  const { $, w } = await boot(t, { now: stockTime, fakeTimers: true, routes: {
    '/api/status': () => [statusFor('AAPL'), old.promise, statusFor('MSFT')][reads++],
  } });
  openStocks($);
  try {
    $('#refresh-status').click();
    await waitFor(() => reads === 2, 'old authenticated status request');
    w.dispatchEvent(new w.PageTransitionEvent('pagehide', { persisted: true }));
    assert.match($('#extreme-gainers-title').textContent, /原始价格（上次读取）/);
    w.dispatchEvent(new w.PageTransitionEvent('pageshow', { persisted: true }));
    await waitFor(() => reads === 3 && !$('#refresh-status').disabled, 'restored authenticated status');
    openStocks($);
    assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'MSFT');
  } finally { old.release(statusFor('TSLA')); }
  await new Promise(resolve => setImmediate(resolve));
  assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'MSFT');
  assert.match($('#extreme-gainers-title').textContent, /原始价格$/);
});

test('a failed resume status keeps the original-price board last-read until the next normal poll', async t => {
  const statusAt = quote_time => ({ running: true, dry_run: true, stock_extreme_status: stockStatusAt(quote_time) });
  const resumed = deferred();
  const polled = deferred();
  let reads = 0;
  const { $, w, advanceClock } = await boot(t, { now: stockTime, fakeTimers: true, routes: {
    '/api/status': () => [statusAt(stockTime), resumed.promise, polled.promise][reads++],
  } });
  openStocks($);
  assert.match($('#extreme-gainers-list .rank-symbol').textContent, /AAPL/);
  const assertLastRead = () => {
    for (const side of ['gainers', 'losers']) {
      assert.match($(`#extreme-${side}-title`).textContent, /原始价格（上次读取）/);
      assert.match($(`#extreme-${side}-list .rank-quote-time`).textContent, /上次读取 · 非实时/);
    }
    assert.equal($('#extreme-panel .rank-columns').children[1].textContent, '上次读取报价 · USD');
  };
  const visibilityChange = visibility(w);
  try {
    visibilityChange(true);
    advanceClock(120_000);
    visibilityChange(false);
    await waitFor(() => reads === 2, 'resume status read');
    assertLastRead();

    resumed.release({}); // Invalid status must take the same last-read path as a failed read.
    await waitFor(() => $('#connection-badge').textContent === '状态读取失败', 'failed resume status');
    assertLastRead();
    advanceClock(4_999);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(reads, 2, 'a failed read in the current generation does not retry early');
    advanceClock(1);
    await waitFor(() => reads === 3, 'regular status poll');
    assertLastRead();
  } finally {
    resumed.release({});
    polled.release(statusAt(new w.Date().toISOString()));
  }
  await waitFor(() => $('#connection-badge').textContent === '服务器已连接', 'successful regular poll');
  assert.match($('#extreme-gainers-title').textContent, /原始价格$/);
  assert.equal($('#extreme-panel .rank-columns').children[1].textContent, '最新价 · USD');
  assert.equal($('#extreme-gainers-list time').getAttribute('datetime'), new w.Date().toISOString());
});

test('the visible stock board ages out an individual bid while the status refresh is pending', async t => {
  const expiryBid = { ...stockRow, symbol: 'TSLA', change: -4, quote_time: '2026-11-19T16:00:00Z' };
  const freshBid = { ...stockRow, symbol: 'NVDA', quote_time: '2026-11-19T16:00:15Z' };
  const status = { running: true, dry_run: true, stock_extreme_status: {
    ...stockStatus, bid_rank: { gainers: { '5m': [freshBid] }, losers: { '5m': [expiryBid] } },
  } };
  let response = status;
  const { $, advanceClock } = await boot(t, { now: '2026-11-19T16:00:19.900Z', fakeTimers: true, routes: { '/api/status': () => response } });
  openStocks($);
  assert.equal($('#extreme-losers-list .rank-symbol').textContent, 'TSLA');

  let release;
  response = new Promise(resolve => { release = resolve; });
  try {
    $('#refresh-status').click();
    advanceClock(101);
    assert.equal($('#extreme-losers-list').children.length, 0, 'source timestamp expires before the status read completes');
    assert.equal($('#refresh-status').disabled, true);
    assert.match($('#extreme-losers-title').textContent, /实时买一/);
    assert.equal($('#extreme-gainers-list .rank-symbol').textContent, 'NVDA');
  } finally { release(status); }
});

test('after the last bid expires only fresh original-price rows may take over, until their own expiry', async t => {
  const at = '2026-11-19T16:00:00Z';
  const price = (symbol, quote_time, change = 1.25) => ({ ...stockRow, symbol, quote_time, change });
  const status = { running: true, dry_run: true, stock_extreme_status: {
    ...stockStatus,
    bid_rank: { gainers: { '5m': [price('NVDA', at)] } },
    gainers: { '5m': [price('EXPIRES_WITH_BID', at), price('FUTURE', '2026-11-19T16:00:21Z')] },
    losers: { '5m': [price('FRESH', '2026-11-19T16:00:00.100Z', -4), price('MISSING', undefined, -2), price('INVALID', 'bogus', -1)] },
  } };
  const pending = deferred();
  let response = status;
  const { $, advanceClock } = await boot(t, {
    now: '2026-11-19T16:00:19.900Z', fakeTimers: true, routes: { '/api/status': () => response },
  });
  openStocks($);
  const symbols = side => [...$(`#extreme-${side}-list`).querySelectorAll('.rank-symbol')].map(row => row.textContent);
  assert.deepEqual(symbols('gainers'), ['NVDA']);
  assert.deepEqual(symbols('losers'), [], 'the bid board must not fill an empty side from original prices');
  try {
    response = pending.promise;
    $('#refresh-status').click();
    advanceClock(100);
    assert.deepEqual(symbols('gainers'), ['NVDA'], 'a source exactly 20 seconds old is still fresh');
    advanceClock(1);
    assert.equal($('#refresh-status').disabled, true);
    for (const side of ['gainers', 'losers']) assert.match($(`#extreme-${side}-title`).textContent, /原始价格/);
    assert.deepEqual(symbols('gainers'), [], 'neither the expired nor the future original price is current');
    assert.deepEqual(symbols('losers'), ['FRESH'], 'missing and invalid source times do not qualify');
    advanceClock(100);
    assert.equal($('#refresh-status').disabled, true, 'no status read has finished since switching source');
    assert.deepEqual(symbols('gainers'), []);
    assert.deepEqual(symbols('losers'), [], 'the original-price board expires without waiting for status');
  } finally { pending.release(status); }
});

test('an empty stock direction lists possible eligibility gaps without asserting a cause', async t => {
  const { $ } = await boot(t, { now: stockTime, status: { stock_extreme_status: stockStatus } });
  openStocks($);
  selectWindow($, '1h');
  for (const [direction, label] of [['gainers', '上涨'], ['losers', '下跌']]) {
    const empty = $(`#extreme-${direction}-empty`);
    assert.equal(empty.hidden, false);
    assert.match(empty.textContent, new RegExp(`1h.*${label}.*新鲜报价.*可能.*同源历史参考价.*积累.*持平`));
  }
  $('[data-extreme-market="binance"]').click();
  assert.match($('#extreme-gainers-empty').textContent, /24h.*状态未核实/);
});

test('empty stock boards explain verified freshness, disconnection and direction without guessing a closure', async t => {
  let scanner = { connected: true, fresh_count: 0, quote_live_count: 0, bid_rank: {} };
  const { $ } = await boot(t, { now: stockTime, routes: { '/api/status': () => ({ running: true, dry_run: true, stock_extreme_status: scanner }) } });
  openStocks($);
  assert.match($('#extreme-gainers-empty').textContent, /没有新鲜.*买一/);
  assert.doesNotMatch($('#extreme-gainers-empty').textContent, /休市/);
  scanner = { ...scanner, connected: false };
  $('#refresh-status').click();
  await waitFor(() => !$('#refresh-status').disabled, 'disconnected status');
  assert.match($('#extreme-gainers-empty').textContent, /连接.*断开/);
  scanner = { ...scanner, connected: true, quote_live_count: 1, bid_rank: { gainers: { '5m': [stockRow] } } };
  $('#refresh-status').click();
  await waitFor(() => !$('#refresh-status').disabled, 'direction status');
  assert.match($('#extreme-losers-empty').textContent, /暂无.*下跌.*上涨.*参考/);
  selectWindow($, '1h');
  assert.match($('#extreme-gainers-empty').textContent, /缺少.*历史参考价.*积累/);
});

test('rank source explanation stays beside boards and crypto uses an honest parent label', async t => {
  const { $ } = await boot(t, { now: stockTime, status: { stock_extreme_status: stockStatus } });
  $('#tab-extreme').click();
  assert.equal($('[data-extreme-market="binance"]').textContent, '币安数字货币');
  $('[data-extreme-crypto="binance_futures"]').click();
  assert.match($('#extreme-scope-label').textContent, /USDⓈ-M.*合约/);
  openStocks($);
  const note = $('#extreme-rank-price-note');
  assert.ok(note && !note.hidden && !note.closest('details'));
  assert.match(note.textContent, /买一.*原始价格.*Telegram.*原始价格.*不使用买一或快照/);
  assert.match($('#extreme-stock-directory .field-hint').textContent, /实时买一.*排行/);
  $('[data-extreme-market="binance"]').click();
  assert.equal(note.hidden, true);
  assert.match($('#extreme-scope-label').textContent, /合约/);
});

test('stock empty state is explicitly unverified while a resumed read is held', async t => {
  const initial = { running: true, dry_run: true, stock_extreme_status: { connected: true, fresh_count: 0, quote_live_count: 0, bid_rank: {} } };
  let response = initial;
  const { $, w } = await boot(t, { now: stockTime, routes: { '/api/status': () => response } });
  openStocks($);
  const changeVisibility = visibility(w);
  const held = deferred();
  response = held.promise;
  try {
    changeVisibility(true);
    changeVisibility(false);
    assert.match($('#extreme-gainers-empty').textContent, /状态未核实/);
    assert.doesNotMatch($('#extreme-gainers-empty').textContent, /没有新鲜/);
  } finally { held.release(initial); }
  await waitFor(() => !$('#refresh-status').disabled, 'verified resumed status');
  assert.match($('#extreme-gainers-empty').textContent, /没有新鲜/);
});

test('crypto empty boards explain only the selected feed connection and real-history requirement', async t => {
  const { $ } = await boot(t, { now: stockTime, status: { extreme_status: { spot_connected: false, futures_connected: true, futures_count: 3 } } });
  $('#tab-extreme').click();
  assert.match($('#extreme-gainers-empty').textContent, /现货.*连接.*断开/);
  $('[data-extreme-crypto="binance_futures"]').click();
  selectWindow($, '5m');
  assert.match($('#extreme-gainers-empty').textContent, /缺少.*历史参考.*积累/);
  assert.doesNotMatch($('#extreme-gainers-empty').textContent, /断开|休市/);
});

test('runtime diagnostics is collapsed, lazy read-only and keeps unknown metrics distinct from zero', async t => {
  const { $, calls, w } = await boot(t, { routes: { '/api/diagnostics': {} } });
  assert.equal(calls.some(([, url]) => url === '/api/diagnostics'), false);
  const details = $('#runtime-diagnostics');
  assert.ok(details);
  assert.equal(details.open, false);
  $('#tab-connections').click();
  $('#runtime-toggle').click();
  $('#poll-interval-amount').value = '37';
  $('#poll-interval-amount').dispatchEvent(new w.Event('input', { bubbles: true }));
  details.open = true;
  details.dispatchEvent(new w.Event('toggle'));
  await waitFor(() => calls.some(([, url]) => url === '/api/diagnostics') && !$('#refresh-diagnostics').disabled, 'lazy diagnostics read');
  assert.match($('#diagnostics-message').textContent, /未知|不完整/);
  assert.equal($('#poll-interval-amount').value, '37');
  assert.ok(calls.every(([method]) => method === 'GET'));
});

const { checkedAt, diagnosticsFixture } = require('./diagnostics-fixture.cjs');
const diagnosticValue = ($, key) => $(`[data-diagnostic="${key}"]`)?.textContent;
async function openDiagnostics({ $, w }) {
  const panel = $('#runtime-diagnostics');
  panel.open = true; panel.dispatchEvent(new w.Event('toggle'));
  await waitFor(() => !$('#refresh-diagnostics').disabled, 'diagnostic snapshot');
}

test('diagnostics maps retained and unresolved queues, poll-start liveness, cursor and database bytes', async t => {
  const page = await boot(t, { now: stockTime, routes: { '/api/diagnostics': diagnosticsFixture() } });
  await openDiagnostics(page);
  const { $, w, calls } = page;
  for (const [key, value] of Object.entries({ 'telegram.pending': '2', 'telegram.retryable': '3', 'telegram.waiting_session': '4', 'telegram.sending': '1',
    'telegram.unresolved_unknown': '5', 'telegram.unresolved_failed': '106', 'telegram.unresolved_invalid': '207', 'telegram.expired': '8', 'telegram.accepted': '9',
    'telegram.cursor': '523', 'telegram.source_max_rowid': '530', 'telegram.unconsumed_rows': '7', 'telegram.oldest_pending_age': '125.5 秒',
    'telegram.database_bytes': '339968 B', 'telegram.wal_bytes': '0 B', 'webhook.pending': '11', 'webhook.accepted': '39', 'webhook.failed': '1',
    'webhook.database_bytes': '60858368 B', 'webhook.wal_bytes': '4140632 B' })) assert.equal(diagnosticValue($, key), value, key);
  assert.match(diagnosticValue($, 'telegram.health'), /需关注/);
  assert.match(diagnosticValue($, 'telegram.sending_note'), /在途|中断.*不确定/);
  assert.match(diagnosticValue($, 'telegram.last_poll'), /开始.*91 秒.*超过 90 秒/);
  assert.match(diagnosticValue($, 'telegram.target_pause'), /暂停.*2026-11-22 00:00:00/);
  assert.match($('#diagnostics-values').textContent, /未做实际发送测试.*不保证.*送达/);
  assert.equal($('#diagnostics-updated time').dateTime, checkedAt);
  assert.equal(w.document.querySelectorAll('[style], [onclick]').length, 0);
  assert.ok(calls.every(([method]) => method === 'GET'));
});

test('diagnostics market source times and per-window samples use only the current verified status generation', async t => {
  const resumed = deferred(), old = deferred();
  let reads = 0;
  const row = { ...stockRow, quote_time: stockTime };
  const price = { gainers: { '5m': [row] }, losers: { '5m': [] } };
  const crypto = { market: 'binance', quote_time: stockTime, symbol: 'BTCUSDT' };
  const status = { running: true, dry_run: true, stock_extreme_status: { connected: true, last_receive: stockTime, fresh_count: 4, catalog_count: 5,
    ...price, bid_rank: { gainers: { '5m': [{ ...row, symbol: 'MSFT' }, { ...row, quote_time: '2026-11-19T15:59:39Z' }, { ...row, quote_time: '2026-11-19T16:00:01Z' }] }, losers: { '5m': [] } } },
    extreme_status: { spot_connected: true, futures_connected: false, spot_count: 8, last_receive: stockTime, spot_last_receive: stockTime,
      spot_gainers: { '5m': [crypto] }, spot_losers: { '5m': [] } } };
  const page = await boot(t, { now: stockTime, routes: { '/api/status': () => ++reads === 1 ? status : reads === 2 ? old.promise : resumed.promise, '/api/diagnostics': diagnosticsFixture() } });
  await openDiagnostics(page);
  const { $, w } = page;
  assert.match(diagnosticValue($, 'stock.current'), /已核实/);
  assert.equal(diagnosticValue($, 'stock.fresh_count'), '4');
  assert.match(diagnosticValue($, 'stock.bid_5m'), /^1 上涨 \/ 0 下跌/);
  assert.match(diagnosticValue($, 'stock.price_5m'), /^1 上涨 \/ 0 下跌/);
  assert.equal($('[data-diagnostic="stock.source_time"] time').dateTime, stockTime);
  assert.match(diagnosticValue($, 'spot.window_5m'), /^1 上涨 \/ 0 下跌/);
  assert.equal(diagnosticValue($, 'futures.window_5m'), '未知');
  assert.equal(diagnosticValue($, 'stock.bid_1h'), '未知');
  $('#refresh-status').click(); await waitFor(() => reads === 2, 'old status started');
  const setHidden = visibility(w); setHidden(true); setHidden(false);
  old.release(status);
  await waitFor(() => reads === 3, 'replacement status held');
  assert.match(diagnosticValue($, 'stock.current'), /上次读取.*未知/);
  assert.match(diagnosticValue($, 'spot.current'), /上次读取.*未知/);
  assert.match(diagnosticValue($, 'stock.fresh_count'), /上次读取.*4/);
  resumed.release(status);
  await waitFor(() => !$('#refresh-status').disabled && /已核实/.test(diagnosticValue($, 'stock.current')), 'current diagnostic market recovery');
});

test('diagnostics legacy, unavailable and malformed metadata stay unknown instead of zero healthy', async t => {
  const snapshot = diagnosticsFixture();
  snapshot.telegram = { ...snapshot.telegram, oldest_pending_age_seconds: null, pending_age_unavailable_count: 9, last_poll: null,
    target_paused_until: 'invalid', database_bytes: -1, unresolved_counts: null };
  snapshot.webhook = { available: false, error: 'synthetic-private-error', counts: { pending: 0 }, database_bytes: 0 };
  const page = await boot(t, { now: stockTime, routes: { '/api/diagnostics': snapshot } });
  await openDiagnostics(page);
  const { $, w } = page;
  for (const key of ['telegram.unresolved_failed', 'telegram.health', 'telegram.last_poll', 'telegram.oldest_pending_age', 'telegram.target_pause', 'telegram.database_bytes', 'webhook.pending', 'webhook.database_bytes']) assert.match(diagnosticValue($, key), /未知/, key);
  assert.equal(diagnosticValue($, 'telegram.pending_age_unavailable_count'), '9');
  assert.doesNotMatch(w.document.body.textContent, /synthetic-private-error|NaN|Infinity/);
  assert.match($('#diagnostics-message').textContent, /不完整.*未知/);
});

test('diagnostics zero queue is not delivery or liveness proof and keeps past pause deadlines', async t => {
  const snapshot = diagnosticsFixture();
  Object.keys(snapshot.telegram.counts).forEach(key => { snapshot.telegram.counts[key] = 0; });
  snapshot.telegram.unresolved_counts = { unknown: 0, failed: 0, invalid: 0 };
  Object.assign(snapshot.telegram, { last_poll: null, oldest_pending_age_seconds: null, target_paused: false, target_paused_until: '2026-11-18T16:00:00Z' });
  const page = await boot(t, { now: stockTime, routes: { '/api/diagnostics': snapshot } });
  await openDiagnostics(page);
  assert.equal(diagnosticValue(page.$, 'telegram.pending'), '0');
  assert.equal(diagnosticValue(page.$, 'telegram.oldest_pending_age'), '无等待记录');
  assert.match(diagnosticValue(page.$, 'telegram.health'), /不代表送达或发送器正常/);
  assert.match(diagnosticValue(page.$, 'telegram.last_poll'), /未知/);
  assert.match(diagnosticValue(page.$, 'telegram.target_pause'), /上次暂停截止.*2026-11-19 00:00:00/);
});

test('diagnostics current market counters expire while the replacement status is held and recover on readback', async t => {
  const pending = deferred(); let reads = 0;
  const status = { running: true, dry_run: true, extreme_status: { spot_connected: true, spot_count: 8,
    spot_gainers: { '5m': [{ market: 'binance', symbol: 'BTCUSDT', quote_time: stockTime }] }, spot_losers: { '5m': [] } } };
  const page = await boot(t, { now: stockTime, fakeTimers: true, routes: { '/api/diagnostics': diagnosticsFixture(), '/api/status': () => ++reads === 1 ? status : pending.promise } });
  await openDiagnostics(page);
  page.advanceClock(11000);
  assert.match(diagnosticValue(page.$, 'spot.current'), /上次读取.*未知/);
  assert.match(diagnosticValue(page.$, 'spot.fresh_count'), /上次读取.*8/);
  assert.match(diagnosticValue(page.$, 'spot.window_5m'), /未知/);
  pending.release(status);
  await waitFor(() => !page.$('#refresh-status').disabled, 'held status release');
  assert.match(diagnosticValue(page.$, 'spot.current'), /已核实/);
});

test('diagnostics status read failure demotes market metrics immediately and a fresh read restores them', async t => {
  let fail = false;
  const status = { running: true, dry_run: true, stock_extreme_status: { connected: true, fresh_count: 3, last_receive: stockTime,
    gainers: { '5m': [] }, losers: { '5m': [] } } };
  const page = await boot(t, { now: stockTime, routes: { '/api/diagnostics': diagnosticsFixture(), '/api/status': () => { if (fail) throw Object.assign(new Error('synthetic private status error'), { status: 503 }); return status; } } });
  await openDiagnostics(page);
  assert.equal(diagnosticValue(page.$, 'stock.fresh_count'), '3');
  fail = true; page.$('#refresh-status').click();
  await waitFor(() => !page.$('#refresh-status').disabled, 'status failure');
  assert.match(diagnosticValue(page.$, 'stock.current'), /上次读取.*未知/);
  assert.match(diagnosticValue(page.$, 'stock.fresh_count'), /上次读取.*3/);
  assert.match(diagnosticValue(page.$, 'stock.price_5m'), /未知/);
  fail = false; page.$('#refresh-status').click();
  await waitFor(() => !page.$('#refresh-status').disabled, 'status recovered');
  assert.equal(diagnosticValue(page.$, 'stock.fresh_count'), '3');
  assert.match(diagnosticValue(page.$, 'stock.price_5m'), /^0 上涨 \/ 0 下跌.*非全市场/);
});

test('diagnostics late responses cannot replace a newer manual read after collapse', async t => {
  const old = deferred(), replacement = deferred();
  let reads = 0;
  const { $, w } = await boot(t, { routes: { '/api/diagnostics': () => [old.promise, replacement.promise][reads++] } });
  const panel = $('#runtime-diagnostics');
  panel.open = true; panel.dispatchEvent(new w.Event('toggle'));
  await waitFor(() => reads === 1, 'first diagnostics');
  panel.open = false; panel.dispatchEvent(new w.Event('toggle'));
  panel.open = true; panel.dispatchEvent(new w.Event('toggle'));
  await waitFor(() => reads === 2, 'replacement diagnostics');
  try {
    old.release(diagnosticsFixture());
    await new Promise(resolve => setImmediate(resolve));
    assert.equal($('[data-diagnostic="telegram.cursor"]'), null);
    assert.equal($('#refresh-diagnostics').disabled, true);
    assert.match($('#diagnostics-message').textContent, /正在读取/);
  } finally { replacement.release({}); }
  await waitFor(() => !$('#refresh-diagnostics').disabled, 'replacement diagnostics result');
  assert.match($('#diagnostics-message').textContent, /未知/);
});

test('diagnostics errors are private and an expired session clears the diagnostic DOM', async t => {
  let failure = Object.assign(new Error('secret upstream body'), { status: 503 });
  const { $, w } = await boot(t, { routes: { '/api/diagnostics': () => { throw failure; } } });
  const panel = $('#runtime-diagnostics');
  panel.open = true; panel.dispatchEvent(new w.Event('toggle'));
  await waitFor(() => !$('#refresh-diagnostics').disabled, 'diagnostics unavailable');
  assert.match($('#diagnostics-message').textContent, /读取失败.*未知/);
  assert.doesNotMatch(w.document.body.textContent, /secret upstream/);
  assert.equal($('#login-view').hidden, true);
  failure = Object.assign(new Error('expired'), { status: 401 });
  $('#refresh-diagnostics').click();
  await waitFor(() => !$('#login-view').hidden, 'diagnostics session expiry');
  assert.equal($('#runtime-diagnostics'), null);
  assert.equal($('#configuration-slot').children.length, 0);
});

test('stock freshness coverage does not claim a fresh original price when the count may be bids', async t => {
  const { $ } = await boot(t, { now: stockTime, status: { stock_extreme_status: { connected: true, fresh_count: 2, quote_live_count: 2 } } });
  openStocks($);
  assert.match($('#extreme-gainers-empty').textContent, /新鲜报价.*原始价格榜.*历史参考/);
  assert.doesNotMatch($('#extreme-gainers-empty').textContent, /已收到新鲜原始价格/);
});

const midnight = '2026-11-19T16:00:00.123456789Z';
const westOffset = '2026-11-19T11:01:02.0700-05:00';
const eastOffset = '2026-11-20T01:02:03.9+09:00';
const midnightDisplay = '2026-11-20 00:00:00.123456789 北京时间';
const westDisplay = '2026-11-20 00:01:02.0700 北京时间';
const eastDisplay = '2026-11-20 00:02:03.9 北京时间';
const ambiguous = '2026-11-19T16:00:00';
const assertTime = (element, raw, expected) => {
  assert.ok(element, `Missing <time> for ${raw}`);
  assert.equal(element.getAttribute('datetime'), raw);
  assert.equal(element.textContent, expected);
};

test('directory labels quote and query with Beijing dates, without changing raw timestamps', async t => {
  const { $ } = await boot(t, { directory: [
    { symbol: 'AAPL', state: 'fresh', price: 100, price_kind: 'bid', quote_time: midnight, phase: 'PRE' },
    { symbol: 'MSFT', state: 'snapshot', price: 101, price_kind: 'bid', queried_at: westOffset },
    { symbol: 'AMZN', state: 'historical', price: 102, price_kind: 'price', quote_time: eastOffset },
    { symbol: 'BABA', state: 'historical', price: 103, price_kind: 'price', quote_time: ambiguous, phase: 'O' },
    { symbol: 'META', state: 'historical', price: 104, price_kind: 'price', quote_time: '2026-02-30T08:00:00Z' },
    { symbol: 'GOOG', state: 'historical', price: 105, price_kind: 'price', quote_time: `${midnight}\n` },
  ] });
  openStocks($);
  await waitFor(() => $('#extreme-stock-table tbody').rows.length === 6, 'stock directory');
  const rows = [...$('#extreme-stock-table tbody').rows];
  assertTime(rows[0].cells[3].querySelector('time'), midnight, midnightDisplay);
  assert.match(rows[0].cells[3].textContent, /盘前$/);
  assertTime(rows[1].cells[3].querySelector('time'), westOffset, westDisplay);
  assert.match(rows[1].cells[3].textContent, /^查询时间：/);
  assert.doesNotMatch(rows[1].cells[3].textContent, /行情时间/);
  assertTime(rows[2].cells[3].querySelector('time'), eastOffset, eastDisplay);
  for (const row of rows.slice(3)) {
    assert.equal(row.cells[3].querySelector('time'), null);
    assert.equal(row.cells[3].textContent, '时间无效');
  }
  assert.match($('.page-footer').textContent, /时间.*北京时间/);
});

const fixedNow = '2026-11-19T16:02:04.567Z';
const zeroTime = '0001-01-01T00:00:00Z';

test('watch and runtime timestamps show Beijing time instead of local or collection-time substitutes', async t => {
  const quote = { market: 'binance', symbol: 'BTCUSDT', status: 'watching', price: 123, quote_time: midnight };
  const { $ } = await boot(t, {
    now: fixedNow, settings: { ...defaultSettings, markets: { ...defaultSettings.markets, binance: { symbols: ['BTCUSDT', 'ETHUSDT'], strategies: [] } } },
    status: { last_tick: eastOffset, watch_quotes: [quote, { ...quote, symbol: 'ETHUSDT', quote_time: ambiguous }], last_results: [
      { ...quote, status: 'observed', window: '5m', anchor_time: westOffset },
      { ...quote, status: 'warming_up', window: '1h', quote_time: ambiguous, anchor_time: zeroTime },
    ] },
  });
  assertTime($('[data-symbol="BTCUSDT"] .quote-stamp'), midnight, `报价 ${midnightDisplay}`);
  assert.equal($('[data-symbol="BTCUSDT"] .quote-stamp').title, midnightDisplay);
  assertTime($('[data-symbol="BTCUSDT"] .quote-details time'), midnight, midnightDisplay);
  assert.equal($('[data-symbol="ETHUSDT"] .quote-stamp').textContent, '报价 时间无效');
  assert.equal($('[data-symbol="ETHUSDT"] .quote-stamp').hasAttribute('datetime'), false);
  assert.equal($('#last-tick').textContent, `最近采集：${eastDisplay}`);
  assert.match($('#status-updated').textContent, /状态读取于 2026-11-20 00:02:04\.567 北京时间；.*每 5 秒/);
  assertTime($('#result-list .result-card:first-child dd time'), midnight, midnightDisplay);
  assertTime($('#result-list .result-card:first-child dd time[datetime="' + westOffset + '"]'), westOffset, westDisplay);
  const invalidResult = $('#result-list .result-card:last-child');
  assert.equal(invalidResult.querySelector('time'), null);
  assert.match(invalidResult.textContent, /成交时间时间无效参考时间—/);
});

test('alert history preserves source instants and the relative age for valid events', async t => {
  const event = { market: 'binance', symbol: 'BTCUSDT', window: '5m', price: 120, anchor_price: 100, change_percent: 20, threshold_percent: 10,
    created_at: eastOffset, quote_time: westOffset, anchor_time: midnight };
  const stockEvent = { ...event, market: 'binance_stocks', symbol: 'AAPL', rule_id: 'extreme-binance_stocks-AAPL-5m' };
  const { $ } = await boot(t, { now: fixedNow, status: { recent_events: [event, stockEvent, { ...event, created_at: ambiguous, quote_time: ambiguous }] } });
  for (const n of [1, 2]) {
    const card = $(`#alert-history-list .history-card:nth-child(${n})`);
    const times = card.querySelectorAll('time');
    assert.equal(times.length, 3);
    assertTime(times[0], eastOffset, eastDisplay);
    assertTime(times[1], westOffset, westDisplay);
    assertTime(times[2], midnight, midnightDisplay);
    assert.match(card.querySelector('.history-time-group').textContent, /\(刚刚\)$/);
  }
  const group = $('#alert-history-list .history-card:nth-child(3) .history-time-group');
  assert.equal(group.querySelector('time'), null);
  assert.equal(group.textContent, '时间无效');
  assert.match($('#alert-history-list .history-card:nth-child(3) .history-prices').textContent, /行情时间：时间无效/);
});

test('rank quote timestamps and feed diagnostics use Beijing time for both markets', async t => {
  const crypto = { ...stockRow, market: 'binance', symbol: 'BTCUSDT', quote_time: eastOffset };
  const stock = { ...stockRow, quote_time: '2026-11-19T11:02:02.0700-05:00' };
  const { $ } = await boot(t, { now: fixedNow, status: {
    extreme_status: { spot_connected: true, futures_connected: true, last_updated: eastOffset, last_receive: eastOffset,
      spot_last_receive: westOffset, futures_last_receive: midnight, gainers: { '24h': [crypto] } },
    stock_extreme_status: { ...stockStatus, catalog_at: midnight, last_receive: eastOffset, gainers: { '5m': [stock] } },
  } });
  $('#tab-extreme').click();
  const cryptoDiagnostic = $('#extreme-source-diagnostics').textContent;
  for (const time of [eastDisplay, westDisplay, midnightDisplay]) assert.ok(cryptoDiagnostic.includes(time));
  assertTime($('#extreme-data-health time'), eastOffset, eastDisplay);
  assertTime($('#extreme-gainers-list .rank-quote-time time'), eastOffset, eastDisplay);
  openStocks($);
  assert.equal($('#extreme-source-diagnostics').textContent, `目录更新：${midnightDisplay}。最近接收：${eastDisplay}。`);
  assertTime($('#extreme-gainers-list .rank-quote-time time'), stock.quote_time, '2026-11-20 00:02:02.0700 北京时间');
});

test('connection verification and webhook readback show Beijing timestamps without touching cooldown durations', async t => {
  const webhook = { configured: true, dry_run: true, revision: 'fixture', cooldown_seconds: 17,
    last_test: { revision: 'fixture', status: 'accepted', event_id: 'synthetic-event', started_at: midnight, finished_at: westOffset } };
  const routes = {
    '/api/binance-stocks-catalog': { revision: 'fixture-catalog', configured: true, symbol_count: 42, checked_at: eastOffset },
    '/api/webhook/status': target => {
      const id = target.searchParams.get('webhook_id');
      return id ? { ...webhook, webhook_id: id, last_test: { ...webhook.last_test, webhook_id: id } } : webhook;
    },
  };
  const { $ } = await boot(t, { routes, settings: { ...defaultSettings, alerts: [], webhooks: [{ id: 'default', name: 'Fixture target', configured: true, headers_configured: false }] } });
  $('#tab-connections').click();
  await waitFor(() => $('#binance-catalog-badge').textContent.includes('42'), 'catalog verification');
  assert.equal($('#binance-catalog-badge').title, `上次验证：${eastDisplay}`);
  assert.equal($('#binance-catalog-message').textContent, `上次目录验证：${eastDisplay}。`);
  $('[data-refresh-endpoint="default"]').click();
  await waitFor(() => $('[data-endpoint-result]').textContent.includes('synthetic-event'), 'target status');
  const legacy = await boot(t, { routes, settings: { ...defaultSettings, webhook_configured: true } });
  legacy.$('#tab-connections').click();
  await waitFor(() => legacy.$('#webhook-test-result').textContent.includes('synthetic-event'), 'legacy webhook status');
  for (const text of [$('[data-endpoint-result]').textContent, legacy.$('#webhook-test-result').textContent]) {
    assert.ok(text.includes(`开始：${midnightDisplay}；完成：${westDisplay}。`));
    assert.match(text, /冷却剩余 17 秒/);
  }
});
