'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM, VirtualConsole } = require('jsdom');

const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const html = fs.readFileSync(path.join(assets, 'index.html'), 'utf8');
const script = fs.readFileSync(path.join(assets, 'app.js'), 'utf8');
const defaultSettings = {
  telegram: { configured: false, enabled: false, sync_all: true }, alerts: [], webhooks: [], templates: [],
  revision: 'fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s',
  markets: { binance: { symbols: [] }, alpaca: { symbols: [] } },
};

async function waitFor(condition, label) {
  for (let i = 0; i < 200; i++) {
    if (condition()) return;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.fail(`Timed out waiting for ${label}`);
}

async function boot(t, { status = {}, settings = defaultSettings, routes = {}, now } = {}) {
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
      ...marketResponses,
      '/api/session': { csrf: 'fixture' },
      '/api/settings': settings,
      '/api/status': { running: true, dry_run: true, ...status },
      ...routes,
    };
    assert.ok(Object.hasOwn(bodies, target.pathname), `Unexpected fixture route: ${url}`);
    const body = bodies[target.pathname];
    const result = await (typeof body === 'function' ? body(target) : body);
    return { ok: true, status: 200, json: async () => structuredClone(result) };
  };
  w.eval(script);
  await waitFor(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'runtime status');
  return { $, w, calls };
}

const stockTime = '2026-11-19T16:00:00Z';
const deferred = () => {
  let release;
  const promise = new Promise(resolve => { release = resolve; });
  return { promise, release };
};

test('runtime diagnostics is collapsed, lazy read-only and keeps unknown metrics distinct from zero', async t => {
  const { $, calls, w } = await boot(t, { routes: { '/api/diagnostics': {} } });
  assert.equal(calls.some(([, url]) => url === '/api/diagnostics'), false);
  const details = $('#runtime-diagnostics');
  assert.ok(details);
  assert.equal(details.open, false);
  $('#tab-runtime').click();
  $('#poll-interval-amount').value = '37';
  $('#poll-interval-amount').dispatchEvent(new w.Event('input', { bubbles: true }));
  $('#nav-settings').click();
  $('#tab-status').click();
  $('#runtime-diagnostics > summary').click();
  assert.equal(details.open, true);
  await waitFor(() => calls.some(([, url]) => url === '/api/diagnostics') && !$('#refresh-diagnostics').disabled, 'lazy diagnostics read');
  assert.match($('#diagnostics-message').textContent, /未知|不完整/);
  $('#tab-runtime').click();
  assert.equal(details.open, false);
  assert.equal($('#poll-interval-amount').value, '37');
  assert.ok(calls.every(([method]) => method === 'GET'));
});

const { checkedAt, diagnosticsFixture } = require('./diagnostics-fixture.cjs');
const diagnosticValue = ($, key) => $(`[data-diagnostic="${key}"]`)?.textContent;
async function openDiagnostics({ $, calls }) {
  $('#nav-settings').click();
  $('#tab-status').click();
  $('#runtime-diagnostics > summary').click();
  await waitFor(() => calls.some(([, url]) => url === '/api/diagnostics') && !$('#refresh-diagnostics').disabled, 'diagnostic snapshot');
}

test('diagnostics shows independent queues and shared storage', async t => {
  const page = await boot(t, { now: stockTime, routes: { '/api/diagnostics': diagnosticsFixture } });
  await openDiagnostics(page);
  const { $, calls } = page;
  for (const [key, expected] of Object.entries({
    'telegram.pending': '2', 'telegram.retryable': '3', 'telegram.sending': '1', 'telegram.unknown': '5',
    'telegram.accepted': '9', 'telegram.failed': '6', 'webhook.pending': '11', 'webhook.failed': '1',
  })) assert.equal(diagnosticValue($, key), expected);
  assert.match(diagnosticValue($, 'telegram.health'), /需关注/);
  assert.match(diagnosticValue($, 'webhook.database_bytes'), / B$/);
  assert.match($('#diagnostics-updated').textContent, /2026-11-20 00:00:00/);
  assert.ok(calls.every(([method]) => method === 'GET'));
});

test('diagnostics distinguishes an unavailable queue from zero jobs', async t => {
  const snapshot = diagnosticsFixture();
  snapshot.telegram = { available: false };
  snapshot.webhook.counts.pending = 0;
  const page = await boot(t, { routes: { '/api/diagnostics': () => snapshot } });
  await openDiagnostics(page);
  assert.match(diagnosticValue(page.$, 'telegram.available'), /未知/);
  assert.equal(diagnosticValue(page.$, 'webhook.pending'), '0');
  assert.match(page.$('#diagnostics-message').textContent, /不完整/);
});

test('diagnostics late responses cannot replace a newer manual read after collapse', async t => {
  const old = deferred(), replacement = deferred();
  let reads = 0;
  const { $ } = await boot(t, { routes: { '/api/diagnostics': () => [old.promise, replacement.promise][reads++] } });
  const panel = $('#runtime-diagnostics');
  $('#nav-settings').click();
  $('#tab-status').click();
  $('#runtime-diagnostics > summary').click();
  await waitFor(() => reads === 1, 'first diagnostics');
  panel.querySelector('summary').click();
  await waitFor(() => !$('#refresh-diagnostics').disabled, 'collapsed read released');
  panel.querySelector('summary').click();
  await waitFor(() => reads === 2, 'replacement diagnostics');
  try {
    old.release(diagnosticsFixture());
    await new Promise(resolve => setImmediate(resolve));
    assert.equal($('[data-diagnostic="telegram.sending"]'), null);
    assert.equal($('#refresh-diagnostics').disabled, true);
    assert.match($('#diagnostics-message').textContent, /正在读取/);
  } finally { replacement.release({}); }
  await waitFor(() => !$('#refresh-diagnostics').disabled, 'replacement diagnostics result');
  assert.match($('#diagnostics-message').textContent, /未知/);
});

test('diagnostics errors are private and an expired session clears the diagnostic DOM', async t => {
  let failure = Object.assign(new Error('secret upstream body'), { status: 503 });
  const page = await boot(t, { routes: { '/api/diagnostics': () => { throw failure; } } });
  const { $, w } = page;
  await openDiagnostics(page);
  assert.match($('#diagnostics-message').textContent, /读取失败.*未知/);
  assert.doesNotMatch(w.document.body.textContent, /secret upstream/);
  assert.equal($('#login-view').hidden, true);
  failure = Object.assign(new Error('expired'), { status: 401 });
  $('#refresh-diagnostics').click();
  await waitFor(() => !$('#login-view').hidden, 'diagnostics session expiry');
  assert.equal($('#runtime-diagnostics'), null);
  assert.equal($('#configuration-slot').children.length, 0);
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

const fixedNow = '2026-11-19T16:02:04.567Z';
const zeroTime = '0001-01-01T00:00:00Z';

test('watch and runtime timestamps show Beijing time instead of local or collection-time substitutes', async t => {
  const quote = { market: 'binance', symbol: 'BTCUSDT', status: 'watching', price: 123, quote_time: midnight };
  const { $ } = await boot(t, {
    now: fixedNow, settings: { ...defaultSettings, markets: { ...defaultSettings.markets, binance: { symbols: ['BTCUSDT', 'ETHUSDT'] } } },
    status: { last_tick: eastOffset, watch_quotes: [quote, { ...quote, symbol: 'ETHUSDT', quote_time: ambiguous }], last_results: [
      { ...quote, status: 'observed', window: '5m', anchor_time: westOffset },
      { ...quote, status: 'warming_up', window: '1h', quote_time: ambiguous, anchor_time: zeroTime },
    ] },
  });
  $('[data-scope="watch"]').click();
  assertTime($('[data-symbol="BTCUSDT"] .quote-stamp'), midnight, `报价 ${midnightDisplay}`);
  assert.equal($('[data-symbol="BTCUSDT"] .quote-stamp').title, midnightDisplay);
  assertTime($('[data-symbol="BTCUSDT"] .quote-details time'), midnight, midnightDisplay);
  assert.equal($('[data-symbol="ETHUSDT"] .quote-stamp').textContent, '报价 时间无效');
  assert.equal($('[data-symbol="ETHUSDT"] .quote-stamp').hasAttribute('datetime'), false);
  assert.equal($('#last-tick').textContent, `最近采集：${eastDisplay}`);
  assert.match($('#status-updated').textContent, /状态读取于 2026-11-20 00:02:04\.567 北京时间；.*每 5 秒/);
  $('#tab-status').click();
  $('#result-details > summary').click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assertTime($('#result-list .result-card:first-child dd time'), midnight, midnightDisplay);
  assertTime($('#result-list .result-card:first-child dd time[datetime="' + westOffset + '"]'), westOffset, westDisplay);
  const invalidResult = $('#result-list .result-card:last-child');
  assert.equal(invalidResult.querySelector('time'), null);
  assert.match(invalidResult.textContent, /成交时间时间无效参考时间—/);
});

test('alert history preserves source instants and the relative age for valid events', async t => {
  const event = { market: 'binance', symbol: 'BTCUSDT', window: '5m', price: 120, anchor_price: 100, change_percent: 20, threshold_percent: 10,
    created_at: eastOffset, quote_time: westOffset, anchor_time: midnight };
  const stockEvent = { ...event, market: 'alpaca', symbol: 'AAPL', rule_id: 'watch-AAPL', feed: 'binance-stock-midpoint' };
  const { $ } = await boot(t, { now: fixedNow, status: { recent_events: [event, stockEvent, { ...event, created_at: ambiguous, quote_time: ambiguous }] } });
  $('#tab-history').click();
  await new Promise(resolve => setTimeout(resolve, 0));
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

test('webhook readback shows Beijing timestamps without touching cooldown durations', async t => {
  const webhook = { configured: true, dry_run: true, revision: 'fixture', cooldown_seconds: 17,
    last_test: { revision: 'fixture', status: 'accepted', event_id: 'synthetic-event', started_at: midnight, finished_at: westOffset } };
  const routes = {
    '/api/webhook/status': target => {
      const id = target.searchParams.get('webhook_id');
      assert.ok(id);
      return { ...webhook, webhook_id: id, last_test: { ...webhook.last_test, webhook_id: id } };
    },
  };
  const { $ } = await boot(t, { routes, settings: { ...defaultSettings, alerts: [], webhooks: [{ id: 'default', name: 'Fixture target', configured: true, headers_configured: false }] } });
  $('#tab-connections').click();
  $('[data-refresh-endpoint="default"]').click();
  await waitFor(() => $('[data-endpoint-result]').textContent.includes('synthetic-event'), 'target status');
  {
    const text = $('[data-endpoint-result]').textContent;
    assert.ok(text.includes(`开始：${midnightDisplay}；完成：${westDisplay}。`));
    assert.match(text, /冷却剩余 17 秒/);
  }
});

const stockWatch = { ...defaultSettings, markets: { ...defaultSettings.markets, alpaca: { symbols: ['AAPL'] } } };
const stockQuote = { market: 'alpaca', symbol: 'AAPL', feed: 'binance-stock-midpoint', status: 'watching',
  price: 123, bid: 122, ask: 124, quote_time: stockTime };

test('a closed watch quote retains its own source time without claiming to be live', async t => {
  const { $ } = await boot(t, { settings: stockWatch, now: fixedNow, status: { watch_quotes: [{ ...stockQuote, status: 'market_closed' }] } });
  $('[data-market-switch="alpaca"]').click();
  const row = $('#watch-table tbody tr[data-symbol="AAPL"]');
  assert.equal(row.querySelector('.quote-price').textContent, '123 USD');
  assert.match(row.querySelector('.quote-provenance').textContent, /历史.*仅参考/);
  assert.equal(row.querySelector('.quote-stamp').dateTime, stockTime);
  assert.match(row.querySelector('.quote-details').textContent, /binance-stock-midpoint.*保留报价.*不可评估/);
});

test('a status read crossing suspension cannot mark stock observations as live', async t => {
  const previous = deferred(), resumed = deferred();
  const status = price => ({ running: true, dry_run: true, watch_quotes: [{ ...stockQuote, price }] });
  let reads = 0;
  const { $, w } = await boot(t, { settings: stockWatch, now: stockTime,
    routes: { '/api/status': () => [status(123), previous.promise, resumed.promise][reads++] } });
  $('[data-market-switch="alpaca"]').click();
  const source = () => $('#watch-table tbody .quote-provenance').textContent;
  assert.doesNotMatch(source(), /历史|上次读取|非实时/);
  let hidden = false;
  Object.defineProperty(w.document, 'hidden', { get: () => hidden });
  $('#refresh-status').click();
  await waitFor(() => reads === 2, 'prior read');
  for (hidden of [true, false]) w.document.dispatchEvent(new w.Event('visibilitychange'));
  previous.release(status(124));
  await waitFor(() => reads === 3, 'replacement read');
  assert.match(source(), /上次读取.*非实时/);
  resumed.release(status(125));
  await waitFor(() => !$('#refresh-status').disabled, 'resumed read');
  assert.equal($('#watch-table tbody .quote-price').textContent, '125 USD');
  assert.doesNotMatch(source(), /历史|上次读取|非实时/);
});
