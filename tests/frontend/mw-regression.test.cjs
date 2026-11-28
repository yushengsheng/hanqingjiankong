'use strict';
// Real bundled assets. Every network call is synthetic; unknown routes fail closed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const thresholds = ['5m', '1h', '4h', '24h'];
const extreme = () => ({ enabled: true, notify_wechat: true, threshold_5m: 20, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80, cooldown: 14400000000000, webhook_id: 'default' });
const strategy = () => ({ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' });
const settings = () => ({ revision: 'r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, webhook_configured: true, alpaca_configured: false, markets: { binance: { symbols: ['BTCUSDT'], strategies: [] }, alpaca: { symbols: [], strategies: [] } }, alerts: [], webhooks: [{ id: 'default', name: 'Saved target', configured: true, headers_configured: true }], templates: [{ id: 'tpl_one', name: 'Template', strategies: [strategy()] }], extreme: extreme() });
const status = () => ({ running: true, dry_run: true, last_results: [], recent_events: [], extreme_status: { enabled: true, spot_connected: true, futures_connected: true, spot_count: 518, futures_count: 758, last_updated: new Date().toISOString(), config: { ...extreme(), webhook_id: '' }, gainers: {}, losers: {} } });
const wait = async (check, label = 'condition') => { for (let i = 0; i < 200; i++) { if (check()) return; await new Promise(r => setTimeout(r, 5)); } assert.fail('Timed out: ' + label); };
const deferred = () => { let resolve; const promise = new Promise(r => { resolve = r; }); return { promise, resolve }; };
async function page(custom = () => undefined, initial = settings(), initialStatus = status()) {
  const fixture = { stored: structuredClone(initial), status: structuredClone(initialStatus), calls: [], errors: [], confirmations: [], confirm: true };
  const vc = new VirtualConsole(); vc.on('jsdomError', error => fixture.errors.push(error.message));
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'), { url: 'https://fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: vc });
  const w = dom.window, d = w.document;
  fixture.window = w; fixture.document = d; fixture.$ = selector => d.querySelector(selector); fixture.close = () => w.close();
  fixture.input = (selector, value) => { const el = fixture.$(selector); el.value = value; el.dispatchEvent(new w.Event('input', { bubbles: true })); };
  fixture.unload = () => { const event = new w.Event('beforeunload', { cancelable: true }); w.dispatchEvent(event); return event.defaultPrevented; };
  fixture.extremePosts = () => fixture.calls.filter(c => c.url === '/api/extreme-settings' && c.method === 'POST');
  fixture.refresh = async () => { fixture.$('#refresh-status').click(); await wait(() => !fixture.$('#refresh-status')?.disabled); };
  w.confirm = text => { fixture.confirmations.push(text); return fixture.confirm; };
  w.fetch = async (url, options = {}) => {
    const call = { url, ...options }; fixture.calls.push(call);
    let result = await custom(call, fixture);
    if (!result) {
      if (url === '/api/session') result = { status: 200, body: { csrf: 'fake-csrf' } };
      else if (url === '/api/webhook/status') result = { status: 200, body: { configured: fixture.stored.webhook_configured, dry_run: fixture.stored.dry_run, revision: fixture.stored.revision, last_test: null, cooldown_seconds: 0 } };
      else if (url === '/api/binance-stocks-catalog' && options.method === 'GET') result = { status: 200, body: { revision: 'fixture-catalog', configured: false } };
      else if (url === '/api/settings' && options.method === 'GET') result = { status: 200, body: structuredClone(fixture.stored) };
      else if (url === '/api/status') result = { status: 200, body: structuredClone(fixture.status) };
      else if (url.startsWith('/api/spot-extreme-symbols?') && options.method === 'GET') result = { status: 200, body: { total: 0, items: [] } };
      else if (url === '/api/extreme-settings' && options.method === 'POST') {
        const { revision, market, section, ...saved } = JSON.parse(options.body);
        fixture.stored = { ...fixture.stored, revision: 'r2', extreme: { ...fixture.stored.extreme, ...saved } };
        result = { status: 200, body: { revision: 'r2' } };
      } else throw new Error('Unexpected fixture route: ' + url);
    }
    return { ok: result.status >= 200 && result.status < 300, status: result.status, json: async () => structuredClone(result.body) };
  };
  w.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
  await wait(() => fixture.$('#settings-fields') && !fixture.$('#settings-fields').disabled, 'settings loaded');
  await wait(() => fixture.calls.some(c => c.url === '/api/status') && !fixture.$('#refresh-status').disabled, 'status settled');
  return fixture;
}

for (const previousTick of [false, true]) test(`wide stock quotes show the spread but no calculated change (${previousTick ? 'earlier good rule sample' : 'guarded rule sample'})`, async () => {
  const cfg = settings();
  cfg.markets.alpaca.symbols = ['IVV'];
  cfg.alerts = [{ market: 'alpaca', symbol: 'IVV', strategies: [strategy()] }];
  const q = { market: 'alpaca', symbol: 'IVV', status: 'wide_spread', price: 727.075, bid: 693, ask: 761.15, feed: 'binance-stock-midpoint', quote_time: new Date().toISOString(), spread_limit_percent: 1 };
  const result = previousTick ? { ...q, status: 'observed', price: 730, bid: 729.9, ask: 730.1, anchor_price: 700, change_percent: 4.29, quote_time: new Date(Date.parse(q.quote_time) - 1000).toISOString() } : q;
  const p = await page(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [q], last_results: [{ ...result, window: '1h' }] } } : undefined, cfg);
  try {
    p.$('[data-market-switch="alpaca"]').click();
    const row = p.$('#watch-table tbody tr[data-symbol="IVV"]');
    assert.match(row.querySelector('.status-primary').textContent, /价差过宽.*暂停警报/);
    assert.match(row.querySelector('.quote-details').textContent, /价差：9\.37%.*上限 1%/);
    assert.equal(row.querySelector('td[data-column="change"]').textContent, '—');
    if (!previousTick) assert.match(p.$('#result-list .badge').textContent, /价差过宽.*暂停警报/);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('narrow observation after a wide rule sample waits for reevaluation', async () => {
  const cfg = settings();
  cfg.markets.alpaca.symbols = ['IVV'];
  cfg.alerts = [{ market: 'alpaca', symbol: 'IVV', strategies: [strategy()] }];
  const at = Date.now();
  const q = { market: 'alpaca', symbol: 'IVV', status: 'watching', price: 730, bid: 729.9, ask: 730.1, feed: 'binance-stock-midpoint', quote_time: new Date(at).toISOString() };
  const r = { ...q, window: '1h', status: 'wide_spread', price: 727.075, bid: 693, ask: 761.15, spread_limit_percent: 1, quote_time: new Date(at - 1000).toISOString() };
  const p = await page(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [q], last_results: [r] } } : undefined, cfg);
  try {
    p.$('[data-market-switch="alpaca"]').click();
    const row = p.$('#watch-table tbody tr[data-symbol="IVV"]');
    assert.match(row.querySelector('.status-primary').textContent, /等待下一轮评估/);
    assert.equal(row.querySelector('td[data-column="change"]').textContent, '—');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

for (const scenario of ['empty revision', 'unchanged readback', 'changed revision', 'ordinary config changed', 'secret flag changed', 'extreme changed', '409', 'network', '503', 'readback 401']) {
  test('MW05 fences uncertain/conflicting extreme save: ' + scenario, async () => {
    const p = await page((call, f) => {
      if (call.url === '/api/extreme-settings') {
        if (scenario === 'network') throw new Error('synthetic network loss');
        if (scenario === '409' || scenario === '503') return { status: Number(scenario), body: { error: 'fixture' } };
        if (scenario === 'empty revision') return { status: 200, body: {} };
      }
      if (call.url === '/api/settings' && call.method === 'GET' && f.extremePosts().length) {
        if (scenario === 'readback 401') return { status: 401, body: {} };
        const read = structuredClone(f.stored);
        if (scenario === 'unchanged readback') { read.revision = 'r1'; read.extreme.notify_wechat = true; }
        if (scenario === 'changed revision') read.revision = 'r3';
        if (scenario === 'ordinary config changed') read.poll_interval = '60s';
        if (scenario === 'secret flag changed') read.webhook_configured = false;
        if (scenario === 'extreme changed') read.extreme.threshold_1h = 77;
        return { status: 200, body: read };
      }
    });
    try {
      p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
      if (scenario === 'readback 401') {
        await wait(() => !p.$('#login-view').hidden); assert.equal(p.$('#configuration-slot').children.length, 0);
      } else {
        await wait(() => /暂不重复/.test(p.$('#extreme-message').textContent));
        assert.equal(p.$('#save-extreme-btn').disabled, true); assert.equal(p.$('#conflict-reload').hidden, false);
        p.$('#save-extreme-btn').dispatchEvent(new p.window.Event('click')); await new Promise(r => setTimeout(r, 10));
        assert.equal(p.extremePosts().length, 1); assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
        assert.match(p.$('#revision-label').textContent, /r1/); assert.equal(p.unload(), true);
      }
      assert.deepEqual(p.errors, []);
    } finally { p.close(); }
  });
}

for (const scenario of ['POST 401', 'POST 400', 'readback failure', 'numeric revision', 'template changed', 'target flag changed', 'extreme cooldown changed']) {
  test('MW05 additional write/readback boundary: ' + scenario, async () => {
    const p = await page((call, f) => {
      if (call.url === '/api/extreme-settings') {
        if (scenario === 'POST 401' || scenario === 'POST 400') return { status: Number(scenario.slice(-3)), body: { error: 'fixture rejected' } };
        if (scenario === 'numeric revision') return { status: 200, body: { revision: 2 } };
      }
      if (call.url === '/api/settings' && call.method === 'GET' && f.extremePosts().length) {
        if (scenario === 'readback failure') return { status: 503, body: {} };
        const read = structuredClone(f.stored);
        if (scenario === 'template changed') read.templates[0].name = 'concurrent rename';
        if (scenario === 'target flag changed') read.webhooks[0].headers_configured = false;
        if (scenario === 'extreme cooldown changed') read.extreme.cooldown = 28800000000000;
        return { status: 200, body: read };
      }
    });
    try {
      p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
      if (scenario === 'POST 401') { await wait(() => !p.$('#login-view').hidden); assert.equal(p.$('#configuration-slot').children.length, 0); }
      else if (scenario === 'POST 400') { await wait(() => /未保存：/.test(p.$('#extreme-message').textContent)); assert.equal(p.$('#save-extreme-btn').disabled, false); assert.equal(p.unload(), true); }
      else { await wait(() => /暂不重复/.test(p.$('#extreme-message').textContent)); assert.equal(p.$('#save-extreme-btn').disabled, true); }
      assert.deepEqual(p.errors, []);
    } finally { p.close(); }
  });
}

test('MW05 a late old-session response cannot pollute the restored session', async () => {
  const gate = deferred(); let expired = false;
  const p = await page(call => {
    if (call.url === '/api/extreme-settings') return gate.promise;
    if (call.url === '/api/status' && expired) return { status: 401, body: {} };
  });
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click(); await wait(() => p.extremePosts().length);
    expired = true; await p.refresh(); await wait(() => !p.$('#login-view').hidden);
    assert.equal(p.$('#configuration-slot').children.length, 0);
    expired = false; p.$('#session-retry').dispatchEvent(new p.window.Event('click'));
    await wait(() => p.$('#settings-fields') && !p.$('#settings-fields').disabled);
    gate.resolve({ status: 200, body: { revision: 'late-old-session' } }); await new Promise(r => setTimeout(r, 30));
    assert.match(p.$('#revision-label').textContent, /r1/);
    p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
    await wait(() => p.extremePosts().length === 2);
    assert.equal(JSON.parse(p.extremePosts()[1].body).revision, 'r1');
    await wait(() => /暂不重复/.test(p.$('#extreme-message').textContent)); assert.deepEqual(p.errors, []);
  } finally { gate.resolve({ status: 400, body: {} }); await new Promise(r => setTimeout(r, 10)); p.close(); }
});

test('matching Extreme POST and GET with the submitted revision do not prove a save', async () => {
  let advance = false;
  const initial = settings();
  const p = await page((call, f) => {
    if (call.url !== '/api/extreme-settings' || call.method !== 'POST') return;
    assert.deepEqual(JSON.parse(call.body), { revision: initial.revision, market: 'binance', section: 'notifications', notify_wechat: false });
    f.stored = { ...initial, revision: advance ? 'r2' : initial.revision, extreme: { ...initial.extreme, notify_wechat: false } };
    return { status: 200, body: { revision: f.stored.revision } };
  }, initial);
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-notifications-toggle').click();
    p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
    await wait(() => p.$('#extreme-message').matches('.success, .error'));
    assert.doesNotMatch(p.$('#extreme-message').textContent, /已读回核对/, 'the unchanged revision was accepted as a verified write');
    assert.match(p.$('#extreme-message').textContent, /草稿仍保留.*暂不重复提交/);
    assert.match(p.$('#extreme-status-badge').textContent, /已保存.*开启/);
    assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    assert.equal(p.$('#save-extreme-btn').disabled, true);
    p.$('#save-extreme-btn').dispatchEvent(new p.window.Event('click'));
    assert.equal(p.extremePosts().length, 1);
    // Subsequent authoritative reload discards local edits and releases the fence.
    p.stored = initial;
    p.$('#reload-extreme-btn').click();
    await wait(() => p.$('#extreme-conflict').hidden && !p.$('#settings-fields').disabled);
    assert.equal(p.$('#extreme-toggle-btn-on').getAttribute('aria-pressed'), 'true');
    advance = true;
    p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
    await wait(() => p.$('#extreme-message').classList.contains('success'));
    assert.equal(p.extremePosts().length, 2);
    assert.match(p.$('#revision-label').textContent, /r2/);
  } finally { p.close(); }
});

test('MW05 readback fences unexpected removal of legacy extreme metadata while retaining thresholds', async () => {
  const p = await page((call, f) => {
    if (call.url === '/api/settings' && call.method === 'GET' && f.extremePosts().length) return { status: 200, body: { ...f.stored, extreme: { ...f.stored.extreme, webhook_id: '' } } };
  });
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-notifications-toggle').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
    await wait(() => /暂不重复/.test(p.$('#extreme-message').textContent), 'unexpected legacy metadata change');
    assert.deepEqual(thresholds.map(w => p.$('#extreme-thresh-' + w).value), ['20', '25', '50', '80']);
    assert.equal(p.unload(), true); assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW08 new health fields expose disconnected and stale feeds while legacy fallback stays explicit', async () => {
  const legacy = status();
  delete legacy.extreme_status.spot_connected;
  delete legacy.extreme_status.futures_connected;
  const p = await page(undefined, settings(), legacy);
  try {
    p.$('#tab-extreme').click();
    assert.match(p.$('#extreme-data-health').textContent, /连接状态未提供/);
    Object.assign(p.status.extreme_status, { spot_connected: true, futures_connected: false, stale_count: 9, last_receive: new Date().toISOString(), spot_last_receive: new Date().toISOString(), futures_last_receive: '2020-01-01T00:00:00Z' });
    p.status.extreme_status.gainers['24h'] = [{ symbol: 'BTCUSDT', market: 'binance', price: 123, change: 21, quote_time: new Date().toISOString() }];
    await p.refresh();
    assert.match(p.$('#extreme-data-health').textContent, /现货.*已连接.*合约.*断开/);
    assert.match(p.$('#extreme-data-health').textContent, /过期.*9/);
    assert.match(p.$('.rank-item').textContent, /行情时间/);
    assert.match(p.$('#extreme-source-diagnostics').textContent, /最近接收/);
    assert.equal(p.$('#extreme-data-health').closest('details'), null, 'disconnect warning must stay visible');
    p.status.extreme_status.last_updated = '2020-01-01T00:00:00Z';
    p.status.extreme_status.stale_count = 42;
    await p.refresh();
    assert.equal(p.$('#extreme-source-details').open, false);
    assert.match(p.$('#extreme-data-health').textContent, /过期.*不能视为实时/);
    assert.match(p.$('#extreme-data-health').textContent, /合约.*断开/);
    assert.match(p.$('#extreme-data-health').textContent, /过期交易对：42/);
    p.status.extreme_status = null; await p.refresh();
    assert.match(p.$('#extreme-data-health').textContent, /尚未读取|未提供/);
    assert.equal(p.document.querySelectorAll('.rank-item').length, 0, 'missing scanner status must not retain healthy-looking rows');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW08/MW10 extreme ranks show scope, timestamps and explicit stale/offline state', async () => {
  let offline = false;
  const p = await page(call => call.url === '/api/status' && offline ? { status: 503, body: {} } : undefined);
  try {
    p.$('#tab-extreme').click();
    assert.match(p.$('#extreme-panel').textContent, /USDT.*现货.*USD(?:Ⓢ)?-M.*USDT/);
    assert.match(p.$('#extreme-panel').textContent, /不含.*COIN-M/);
    assert.match(p.$('#extreme-data-health').textContent, /榜单更新/);
    p.status.extreme_status.last_updated = '2020-01-01T00:00:00Z'; await p.refresh();
    assert.match(p.$('#extreme-data-health').textContent, /过期|陈旧/);
    offline = true; await p.refresh();
    assert.match(p.$('#extreme-data-health').textContent, /读取失败.*不能视为当前/);
    assert.doesNotMatch(p.$('#extreme-rankings-section').textContent, /每 5 秒随行情流实时刷新/);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('Extreme history preserves Webhook bypass without claiming Telegram delivery', async () => {
  const p = await page();
  try {
    p.status.recent_events = [{ event_id: 'extreme-chat-only', rule_id: 'extreme-binance-BTCUSDT-5m', market: 'binance', symbol: 'BTCUSDT', window: '5m', threshold_percent: 20, change_percent: 21, webhook_status: 'not_queued' }];
    await p.refresh(); const text = p.$('#alert-history-list').textContent;
    assert.match(text, /未入队.*极端.*不触发 Webhook/); assert.match(text, /无 Telegram 送达证明/); assert.deepEqual(p.errors, []);
    assert.match(p.$('#extreme-toggle-btn-on').textContent, /开启 Telegram 通知/);
  } finally { p.close(); }
});

const stockListPath = '/api/stock-extreme-symbols?';
const stockConfig = () => ({ ...extreme(), webhook_id: '' });
const stockRanks = quote => ({ config: stockConfig(), catalog_count: 1, fresh_count: 1, historical_count: 0, unavailable_count: 0, connected: true, last_receive: quote.quote_time, alerts_ready: true, catalog_error: '',
  gainers: { '5m': [quote] }, losers: { '5m': [{ ...quote, change: -3 }] } });
const stockRow = (price = 123) => ({ symbol: 'AAPL', market: 'binance_stocks', price, change: 3, state: 'fresh', quote_time: new Date().toISOString() });
const listResult = (...items) => ({ status: 200, body: { total: items.length, items } });
async function stockPage(custom = () => undefined) {
  const initial = { ...settings(), dry_run: false, stock_extreme: stockConfig() };
  const latestStockStatus = { ...status(), dry_run: false, stock_extreme_status: stockRanks(stockRow()) };
  const p = await page((call, f) => {
    return custom(call, f) || (call.url.startsWith(stockListPath) ? listResult(stockRow()) :
      call.url === '/api/binance-stocks-catalog' ? { status: 200, body: { revision: 'fixture-catalog', configured: true, symbol_count: 1, checked_at: new Date().toISOString() } } : undefined);
  }, initial, latestStockStatus);
  p.$('#tab-extreme').click(); p.$('[data-extreme-market="binance_stocks"]').click();
  await wait(() => p.$('#extreme-stock-table tbody tr'));
  return p;
}

test('stock readiness pauses from the start of a clear through its verified readback', async () => {
  const post = deferred(), readback = deferred();
  const cleared = { status: 200, body: { revision: 'cleared-catalog', configured: false } };
  let clearing = false, readingBack = false;
  const p = await stockPage((call) => {
    if (call.url !== '/api/binance-stocks-catalog') return;
    if (call.method === 'POST') {
      assert.deepEqual(JSON.parse(call.body), { revision: 'fixture-catalog', clear: true });
      clearing = true;
      return post.promise;
    }
    if (clearing) { readingBack = true; return readback.promise; }
  });
  try {
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    assert.equal(badge.classList.contains('success'), true);
    p.$('#tab-connections').click(); p.$('#binance-catalog-clear').click();
    p.$('#tab-extreme').click();
    assert.equal(badge.classList.contains('success'), false, 'clear POST still pending');
    post.resolve(cleared);
    await wait(() => readingBack, 'clear readback started');
    await p.refresh();
    assert.equal(badge.classList.contains('success'), false, 'clear readback still pending');
    assert.match(overview.textContent, /当前暂停.*状态未知/);
    assert.equal(p.calls.filter(c => c.url === '/api/binance-stocks-catalog' && c.method === 'GET').length, 2, 'status poll must not race the write readback');
    readback.resolve(cleared);
    await wait(() => /未配置目录 Key/.test(overview.textContent));
    assert.equal(badge.classList.contains('success'), false);
    assert.deepEqual(p.errors, []);
  } finally { post.resolve(cleared); readback.resolve(cleared); await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('stock status refresh rechecks a previously configured credential without parallel reads or losing drafts', async () => {
  const held = deferred();
  const cleared = { status: 200, body: { revision: 'external-clear', configured: false } };
  let externalClear = false;
  const p = await stockPage(call => {
    if (call.url === '/api/binance-stocks-catalog' && externalClear) return held.promise;
  });
  try {
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    const reads = () => p.calls.filter(c => c.url === '/api/binance-stocks-catalog' && c.method === 'GET').length;
    assert.equal(badge.classList.contains('success'), true);
    p.$('#extreme-toggle-btn-off').click(); p.input('#extreme-thresh-5m', '27');
    externalClear = true;
    const before = reads();
    await p.refresh();
    assert.equal(reads(), before + 1, 'stock status refresh must recheck even a known key');
    assert.equal(badge.classList.contains('success'), false, 'pending saved-state read cannot prove readiness');
    assert.match(overview.textContent, /当前暂停.*状态未知/);
    await p.refresh();
    assert.equal(reads(), before + 1, 'no overlapping poll while the previous read is pending');
    held.resolve(cleared);
    await wait(() => /未配置目录 Key/.test(overview.textContent));
    assert.equal(badge.classList.contains('success'), false);
    assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    assert.equal(p.$('#extreme-thresh-5m').value, '27');
    assert.match(overview.textContent, /有未保存更改/);
  } finally { held.resolve(cleared); await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('a catalog GET started before a stock status outage cannot turn readiness green after recovery', async () => {
  const oldRead = deferred();
  let mode = 'initial';
  const configured = { status: 200, body: { revision: 'fixture-catalog', configured: true, symbol_count: 1, checked_at: '2026-11-22T04:00:00Z' } };
  const p = await stockPage(call => {
    if (call.url === '/api/status' && mode === 'offline') return { status: 503, body: {} };
    if (call.url !== '/api/binance-stocks-catalog') return;
    if (mode === 'old') return oldRead.promise;
    if (mode === 'recovery') return { status: 200, body: { revision: 'external-clear', configured: false } };
  });
  try {
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    assert.equal(badge.classList.contains('success'), true);
    mode = 'old'; await p.refresh();
    assert.equal(p.$('#binance-catalog-refresh').disabled, true, 'pre-outage GET is pending');
    mode = 'offline'; await p.refresh();
    mode = 'recovery'; await p.refresh();
    assert.equal(badge.classList.contains('success'), false);
    oldRead.resolve(configured);
    await wait(() => !p.$('#binance-catalog-refresh').disabled);
    assert.equal(badge.classList.contains('success'), false, 'pre-outage credential response is stale');
    await p.refresh();
    assert.match(overview.textContent, /当前暂停.*未配置目录 Key/);
  } finally { oldRead.resolve(configured); await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('saving dry-run pauses both extreme notification badges before the next status read', async () => {
  const p = await stockPage((call, f) => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      assert.deepEqual(JSON.parse(call.body), { revision: 'r1', dry_run: true, poll_interval: '30s', markets: f.stored.markets });
      f.stored = { ...f.stored, revision: 'r2', dry_run: true };
      return { status: 200, body: { revision: 'r2' } };
    }
  });
  try {
    const badge = p.$('#extreme-status-badge');
    const overview = p.$('#extreme-overview-notify');
    assert.equal(badge.classList.contains('success'), true);
    const statusReads = () => p.calls.filter(call => call.url === '/api/status').length;
    const before = statusReads();
    p.$('#tab-connections').click(); p.$('#runtime-toggle').click();
    p.$('#dry-run').checked = true;
    p.$('#dry-run').dispatchEvent(new p.window.Event('change', { bubbles: true }));
    p.$('#save-button').click();
    await wait(() => p.$('#save-message').classList.contains('success'), 'verified runtime save');
    p.$('#tab-extreme').click();
    for (const market of ['binance_stocks', 'binance']) {
      p.$(`[data-extreme-market="${market}"]`).click();
      assert.equal(badge.classList.contains('success'), false, `${market} cannot be ready after saving dry-run`);
      assert.match(overview.textContent, /已保存.*开启.*当前暂停/);
    }
    assert.equal(statusReads(), before, 'the dry-run pause must not depend on a new status read');
    await wait(() => !p.$('#binance-catalog-refresh').disabled);
  } finally { await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('uncertain runtime settings readback cannot leave an extreme notification badge green', async () => {
  let wrote = false;
  const p = await stockPage(call => {
    if (call.url !== '/api/settings') return;
    if (call.method === 'POST') { wrote = true; return { status: 200, body: { revision: 'r2' } }; }
    if (wrote) return { status: 503, body: {} };
  });
  try {
    assert.equal(p.$('#extreme-status-badge').classList.contains('success'), true);
    p.$('#tab-connections').click(); p.$('#runtime-toggle').click();
    p.$('#dry-run').checked = true;
    p.$('#dry-run').dispatchEvent(new p.window.Event('change', { bubbles: true }));
    p.$('#save-button').click();
    await wait(() => p.$('#save-message').classList.contains('error'));
    p.$('#tab-extreme').click();
    assert.equal(p.$('#extreme-status-badge').classList.contains('success'), false);
    assert.match(p.$('#extreme-overview-notify').textContent, /当前暂停.*状态未知/);
  } finally { await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('status loss pauses previously ready stock notifications and marks both ranked and directory quotes as last-read', async () => {
  let offline = false;
  const listRecovery = deferred();
  let holdList = false;
  const p = await stockPage(call => {
    if (call.url === '/api/status' && offline) return { status: 503, body: {} };
    if (call.url.startsWith(stockListPath) && holdList) return listRecovery.promise;
  });
  try {
    const badge = p.$('#extreme-status-badge'), notice = p.$('#extreme-stock-alert-readiness'), overview = p.$('#extreme-overview-notify');
    const rankRows = () => [...p.document.querySelectorAll('#extreme-panel .rank-item')];
    const directoryRow = () => p.$('#extreme-stock-table tbody tr');
    assert.equal(badge.classList.contains('success'), true);
    assert.equal(notice.hidden, true);
    assert.equal(rankRows().length, 2);
    assert.match(directoryRow().textContent, /新鲜报价/);
    offline = true; await p.refresh();
    assert.match(overview.textContent, /已保存.*开启.*当前暂停.*未知/);
    assert.match(notice.textContent, /当前暂停.*未知/);
    assert.equal(notice.hidden, false);
    assert.equal(badge.classList.contains('success'), false);
    for (const row of rankRows()) assert.match(row.textContent, /上次读取.*非实时/);
    assert.match(directoryRow().textContent, /123 USD.*上次读取.*非实时/);
    assert.doesNotMatch(directoryRow().textContent, /新鲜报价/);
    offline = false; holdList = true; await p.refresh();
    assert.equal(badge.classList.contains('success'), true);
    assert.equal(notice.hidden, true);
    for (const row of rankRows()) assert.doesNotMatch(row.textContent, /非实时/);
    assert.match(directoryRow().textContent, /上次读取.*非实时/, 'status read alone cannot refresh the directory');
    holdList = false; listRecovery.resolve(listResult(stockRow(125)));
    await wait(() => directoryRow()?.textContent.includes('125 USD'));
    assert.match(directoryRow().textContent, /新鲜报价/);
  } finally { listRecovery.resolve(listResult()); p.close(); }
});

test('a failed stock list read marks only its cached page as last-read and a new list can recover it', async () => {
  let failed = false;
  const p = await stockPage(call => call.url.startsWith(stockListPath) && failed ? { status: 503, body: {} } : undefined);
  try {
    failed = true; await p.refresh();
    await wait(() => /目录读取失败/.test(p.$('#extreme-stock-list-message').textContent));
    const row = () => p.$('#extreme-stock-table tbody tr');
    assert.match(row()?.textContent || '', /AAPL.*上次读取.*非实时/);
    assert.doesNotMatch(p.$('#extreme-gainers-list').textContent, /非实时/);
    assert.equal(p.$('#extreme-status-badge').classList.contains('success'), true);
    failed = false; await p.refresh();
    await wait(() => row()?.textContent.includes('新鲜报价'));
    assert.equal(p.$('#extreme-stock-list-message').hidden, true);
  } finally { p.close(); }
});

test('stock notification readiness requires live controller, applied policy, connected feed and available credentials', async () => {
  let catalog = { status: 200, body: { revision: 'fixture-catalog', configured: true, symbol_count: 1, checked_at: new Date().toISOString() } };
  const p = await stockPage(call => call.url === '/api/binance-stocks-catalog' ? catalog : undefined);
  try {
    const badge = p.$('#extreme-status-badge');
    const overview = p.$('#extreme-overview-notify');
    const alertStatus = p.status.stock_extreme_status;
    const live = () => {
      assert.equal(badge.classList.contains('success'), true);
      assert.match(overview.textContent, /运行端已启用/);
      assert.doesNotMatch(overview.textContent, /接受|送达/);
    };
    const paused = cause => {
      assert.equal(badge.classList.contains('success'), false, overview.textContent);
      assert.match(overview.textContent, cause);
    };
    live();
    for (const [object, key, value, cause] of [
      [p.status, 'running', false, /监控未运行/], [p.status, 'dry_run', true, /安全演练/],
      [alertStatus, 'connected', false, /行情连接已断开/], [alertStatus, 'connected', undefined, /状态未知/],
      [alertStatus, 'alerts_ready', false, /记录功能不可用/], [alertStatus, 'alerts_ready', undefined, /状态未知/],
      [alertStatus, 'config', undefined, /状态未知/], [alertStatus.config, 'notify_wechat', false, /运行端未启用/],
      [alertStatus, 'catalog_error', 'Binance Stocks directory rejected its API key', /目录凭据不可用/],
    ]) {
      const original = object[key]; object[key] = value;
      await p.refresh(); paused(cause);
      object[key] = original;
      await p.refresh(); live();
    }
    // The safe saved credential can be absent before the scanner notices its deletion.
    for (const result of [{ status: 200, body: { revision: 'fixture-cleared', configured: false } }, { status: 503, body: {} }, catalog]) {
      catalog = result;
      p.$('#tab-connections').click();
      await wait(() => !p.$('#binance-catalog-refresh').disabled);
      p.$('#binance-catalog-refresh').click();
      await wait(() => !p.$('#binance-catalog-refresh').disabled);
      p.$('#tab-extreme').click();
      await wait(() => !p.$('#binance-catalog-refresh').disabled, 'stock view credential recheck');
      if (result.body.configured) { await p.refresh(); live(); }
      else paused(result.status === 503 ? /状态未知/ : /未配置目录 Key/);
    }
    // Missing coverage in another symbol does not gate the eligible stream.
    alertStatus.catalog_count = 55;
    alertStatus.fresh_count = 1;
    alertStatus.unavailable_count = 54;
    for (const transient of ['Binance Stocks directory rate limited', 'Binance Stocks directory request failed']) {
      alertStatus.catalog_error = transient;
      await p.refresh(); live();
      assert.match(p.$('#extreme-data-health').textContent, /目录更新失败/);
    }
    assert.deepEqual(p.errors, []);
  } finally { await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('crypto readiness needs at least one known active feed, regardless of the selected ranking', async () => {
  const p = await page(undefined, { ...settings(), dry_run: false }, { ...status(), dry_run: false });
  try {
    p.$('#tab-extreme').click();
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    const scanner = p.status.extreme_status;
    assert.equal(badge.classList.contains('success'), true);
    scanner.spot_connected = scanner.futures_connected = false;
    await p.refresh();
    assert.equal(badge.classList.contains('success'), false);
    assert.match(overview.textContent, /当前暂停.*行情连接已断开/);
    delete scanner.futures_connected;
    await p.refresh();
    assert.equal(badge.classList.contains('success'), false);
    assert.match(overview.textContent, /当前暂停.*状态未知/);
    scanner.futures_connected = true;
    p.$('[data-extreme-crypto="binance"]').click();
    await p.refresh();
    assert.equal(badge.classList.contains('success'), true, 'the futures feed is eligible even when viewing spot rankings');
    scanner.spot_connected = true; scanner.futures_connected = false;
    p.$('[data-extreme-crypto="binance_futures"]').click();
    await p.refresh();
    assert.equal(badge.classList.contains('success'), true, 'the spot feed is eligible even when viewing futures rankings');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('crypto notification readiness pauses on status errors and runtime dry-run, then recovers', async () => {
  let offline = false;
  const p = await page(call => call.url === '/api/status' && offline ? { status: 503, body: {} } : undefined,
    { ...settings(), dry_run: false }, { ...status(), dry_run: false });
  try {
    p.$('#tab-extreme').click();
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    assert.equal(badge.classList.contains('success'), true);
    offline = true; await p.refresh();
    assert.equal(badge.classList.contains('success'), false);
    assert.match(overview.textContent, /已保存.*开启.*当前暂停.*状态未知/);
    offline = false; p.status.dry_run = true; await p.refresh();
    assert.equal(badge.classList.contains('success'), false);
    assert.match(overview.textContent, /运行端处于安全演练/);
    p.status.dry_run = false; await p.refresh();
    assert.equal(badge.classList.contains('success'), true);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

for (const market of ['binance', 'binance_stocks']) test(`${market} readiness requires the exact applied thresholds and cooldown`, async () => {
  const p = market === 'binance_stocks' ? await stockPage()
    : await page(undefined, { ...settings(), dry_run: false }, { ...status(), dry_run: false });
  try {
    p.$('#tab-extreme').click();
    if (market === 'binance_stocks') await wait(() => !p.$('#binance-catalog-refresh').disabled);
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    const applied = p.status[market === 'binance_stocks' ? 'stock_extreme_status' : 'extreme_status'].config;
    assert.equal(badge.classList.contains('success'), true, 'chat policy must not depend on Webhook metadata');
    for (const key of [...thresholds.map(win => `threshold_${win}`), 'cooldown']) {
      const original = applied[key];
      applied[key] += 1;
      await p.refresh();
      assert.equal(badge.classList.contains('success'), false, key);
      assert.match(overview.textContent, /当前暂停.*运行端.*阈值或冷却.*不一致/);
      applied[key] = original;
      await p.refresh();
      assert.equal(badge.classList.contains('success'), true, `${key} recovery`);
    }
    delete applied.cooldown;
    await p.refresh();
    assert.equal(badge.classList.contains('success'), false);
    assert.match(overview.textContent, /当前暂停.*状态未知/);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('a directory response started before a status outage cannot overwrite post-recovery quotes', async () => {
  const oldList = deferred();
  let mode = 'initial';
  const p = await stockPage(call => {
    if (call.url === '/api/status' && mode === 'offline') return { status: 503, body: {} };
    if (!call.url.startsWith(stockListPath)) return;
    if (mode === 'old') return oldList.promise;
    if (mode === 'recovery') return listResult(stockRow(128));
  });
  try {
    const rows = () => p.$('#extreme-stock-table tbody').textContent;
    mode = 'old'; await p.refresh();
    assert.equal(p.calls.filter(call => call.url.startsWith(stockListPath)).length, 2);
    mode = 'offline'; await p.refresh();
    mode = 'recovery'; await p.refresh();
    assert.equal(p.calls.filter(call => call.url.startsWith(stockListPath)).length, 3, 'a pending pre-outage response blocked the recovery read');
    await wait(() => rows().includes('128 USD'));
    oldList.resolve(listResult(stockRow(999)));
    await new Promise(resolve => setImmediate(resolve));
    assert.match(rows(), /128 USD.*新鲜报价/);
    assert.doesNotMatch(rows(), /999 USD/);
  } finally { oldList.resolve(listResult()); await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('MW16 extreme 24h basis is exchange statistics with actual anchor time; ordinary rules keep rolling window', async () => {
  const p = await page();
  try {
    const base = { market: 'binance', symbol: 'BTCUSDT', window: '24h', change_percent: 81, threshold_percent: 80, created_at: '2026-11-15T01:00:00Z', anchor_time: '2026-11-14T13:23:45Z', price: 181, anchor_price: 100 };
    p.status.recent_events = [{ ...base, rule_id: 'extreme-binance-BTCUSDT-24h', feed: 'binance-miniTicker' }, { ...base, rule_id: 'extreme-user', feed: 'binance-miniTicker' }];
    await p.refresh();
    const entries = [...p.document.querySelectorAll('.history-card')];
    assert.match(entries[0].textContent, /交易所滚动24小时统计/); assert.doesNotMatch(entries[0].textContent, /滚动窗口/);
    assert.match(entries[1].textContent, /滚动窗口/); assert.doesNotMatch(entries[1].textContent, /交易所滚动24小时统计/);
    assert.ok(entries[0].textContent.includes('参考时间：2026-11-14 21:23:45 北京时间'));
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW16 history includes futures in crypto, labels last-50 sample and separates trigger from delivery', async () => {
  const p = await page();
  try {
    p.status.recent_events = ['accepted', 'pending', 'failed', 'cancelled', 'expired', 'not_queued', undefined].map((webhook_status, i) => ({ event_id: 'event-' + i, market: 'binance_futures', symbol: 'BTCUSDT', window: '5m', change_percent: 21, threshold_percent: 20, test: false, created_at: new Date().toISOString(), ...(webhook_status ? { webhook_status } : {}) }));
    await p.refresh();
    assert.equal(p.$('#alert-history-details').open, false);
    p.$('[data-history-filter="binance"]').click();
    assert.equal(p.document.querySelectorAll('.history-card').length, 7);
    assert.match(p.$('#alert-history-section').textContent, /最近.*50.*不.*全部/);
    assert.match(p.$('#alert-history-count').textContent, /最近.*7/);
    const text = p.$('#alert-history-list').textContent;
    assert.match(text, /HTTP.*接受.*不代表.*送达/); assert.match(text, /待发送/); assert.match(text, /发送失败/); assert.match(text, /已取消/); assert.match(text, /已过期/); assert.match(text, /未入队/); assert.match(text, /投递状态未知/);
    assert.match(text, /触发.*不代表.*Telegram.*送达/); assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('Stock extreme history shows USD and a real rolling window, not exchange crypto statistics', async () => {
  const p = await page();
  try {
    const created_at = '2026-11-19T16:35:22.123456789Z', quote_time = '2026-11-19T16:35:21.107Z', anchor_time = '2026-11-18T16:35:21.2Z';
    p.status.recent_events = [{ event_id: 'stock_extreme_24h', rule_id: 'extreme-binance_stocks-TESTUSDT-24h', market: 'binance_stocks', symbol: 'TESTUSDT', price: 112, anchor_price: 100, window: '24h', threshold_percent: 10, change_percent: 12, webhook_status: 'not_queued', created_at, quote_time, anchor_time }];
    await p.refresh();
    p.$('[data-history-filter="alpaca"]').click();
    const event = p.$('#alert-history-list .history-card');
    assert.ok(event, 'stock extreme belongs to US equity history');
    assert.match(event.textContent, /币安美股.*滚动窗口.*112 USD/);
    assert.doesNotMatch(event.textContent, /交易所滚动24小时统计|112 USDT/);
    assert.match(event.textContent, /极端事件不触发 Webhook/);
    assert.deepEqual([...event.querySelectorAll('time')].map(time => [time.dateTime, time.textContent]), [
      [created_at, '2026-11-20 00:35:22.123456789 北京时间'],
      [quote_time, '2026-11-20 00:35:21.107 北京时间'],
      [anchor_time, '2026-11-19 00:35:21.2 北京时间']
    ]);
  } finally { p.close(); }
});

test('stock directory shows the exact historical source instant in Beijing time', async () => {
  const quote_time = '2026-11-19T16:35:22.105Z';
  const p = await stockPage(call => call.url.startsWith(stockListPath) ? listResult({ ...stockRow(), state: 'historical', quote_time }) : undefined);
  try {
    const row = p.$('#extreme-stock-table tbody tr');
    assert.match(row.textContent, /历史报价/);
    assert.equal(row.querySelector('time').dateTime, quote_time);
    assert.equal(row.querySelector('time').textContent, '2026-11-20 00:35:22.105 北京时间');
  } finally { await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('stock directory marks a streaming bid as last-read when status goes offline', async () => {
  let offline = false;
  const quote_time = '2026-11-19T16:35:22.123456789Z';
  const p = await stockPage(call => {
    if (call.url === '/api/status' && offline) return { status: 503, body: {} };
    if (call.url.startsWith(stockListPath)) return listResult({ ...stockRow(121.25), price_kind: 'bid', quote_time });
  });
  try {
    const row = () => p.$('#extreme-stock-table tbody tr');
    const state = () => row().cells[2].textContent;
    assert.equal(row().cells[1].textContent, '121.25 USD');
    assert.equal(state(), '实时买一');
    assert.equal(row().querySelector('time').dateTime, quote_time);
    assert.equal(row().querySelector('time').textContent, '2026-11-20 00:35:22.123456789 北京时间');
    assert.doesNotMatch(row().cells[3].textContent, /盘前|盘中|休市|查询时间/);
    assert.equal(p.$('#extreme-gainers-list .rank-price').textContent, '123 USD');
    offline = true;
    await p.refresh();
    assert.match(state(), /上次读取.*非实时.*买一/);
    assert.doesNotMatch(state(), /实时买一/);
    assert.equal(row().querySelector('time').dateTime, quote_time);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('stock directory shows snapshot query time through expiry without inventing source time or phase', async () => {
  const queried_at = '2026-11-19T17:35:22.987654321+01:00';
  let state = 'snapshot';
  let failed = false;
  const p = await stockPage(call => call.url.startsWith(stockListPath) ? failed ? { status: 503, body: {} } : listResult({
    symbol: 'BRK/B', price: 501.25, state, price_kind: 'bid', queried_at
  }) : undefined);
  try {
    const row = () => p.$('#extreme-stock-table tbody tr');
    assert.equal(row().cells[1].textContent, '501.25 USD');
    assert.equal(row().cells[2].textContent, '买一快照');
    assert.match(p.$('#extreme-stock-table thead').textContent, /查询时间/);
    assert.match(p.$('#extreme-stock-directory .field-hint').textContent, /查询时间.*不是行情时间/);
    const assertQueryTime = () => {
      assert.equal(row().querySelector('time').dateTime, queried_at);
      assert.equal(row().cells[3].textContent, '查询时间：2026-11-20 00:35:22.987654321 北京时间');
      assert.doesNotMatch(row().textContent, /实时|休市|停牌|16:34/);
    };
    assertQueryTime();
    failed = true;
    await p.refresh();
    await wait(() => /目录读取失败/.test(p.$('#extreme-stock-list-message').textContent));
    assert.match(row().cells[2].textContent, /上次读取.*买一快照/);
    assert.equal(row().querySelector('time').dateTime, queried_at);
    failed = false;
    state = 'historical';
    await p.refresh();
    await wait(() => p.$('#extreme-stock-list-message').hidden);
    assert.equal(row().cells[2].textContent, '历史买一快照');
    assertQueryTime();
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('stock directory distinguishes historical bid from explicitly tagged original prices', async () => {
  const quote_time = '2026-11-19T16:35:22.105Z';
  const p = await stockPage(call => call.url.startsWith(stockListPath) ? listResult(
    { symbol: 'BID', price: 101, state: 'historical', price_kind: 'bid', quote_time },
    { symbol: 'OLD', price: 102, state: 'historical', price_kind: 'price', quote_time },
    { symbol: 'FRESH', price: 103, state: 'fresh', price_kind: 'price', quote_time, phase: 'PRE' },
    { symbol: 'NONE', state: 'unavailable' }
  ) : undefined);
  try {
    const rows = [...p.document.querySelectorAll('#extreme-stock-table tbody tr')];
    assert.deepEqual(rows.map(row => row.cells[2].textContent), ['历史买一', '历史价格', '新鲜价格', '尚无可用报价']);
    assert.deepEqual(rows.map(row => row.cells[1].textContent), ['101 USD', '102 USD', '103 USD', '—']);
    assert.deepEqual(rows.map(row => row.querySelector('time')?.dateTime), [quote_time, quote_time, quote_time, undefined]);
    assert.match(rows[2].cells[3].textContent, /盘前/);
    assert.equal(rows[3].cells[3].textContent, '—');
    assert.doesNotMatch(rows[0].textContent, /查询时间|实时报价|实时买一/);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('stock coverage counts quotes once and reports price connection independently of bids', async () => {
  const p = await stockPage();
  try {
    const coverage = p.$('#extreme-market-counts'), health = p.$('#extreme-data-health');
    const details = p.$('#extreme-source-diagnostics'), scope = p.$('#extreme-source-scope');
    const badge = p.$('#extreme-status-badge'), overview = p.$('#extreme-overview-notify');
    const scanner = p.status.stock_extreme_status;
    assert.equal(coverage.textContent, '目录 1 · 新鲜 1 · 历史 0 · 尚无可用报价 0');
    Object.assign(scanner, { catalog_count: 6, fresh_count: 2, quote_live_count: 1, snapshot_count: 1, historical_count: 2, unavailable_count: 1,
      connected: false, price_ready: false, bid_connections: 2, bid_subscribed: 6, snapshot_error: 'synthetic upstream failure, do not display' });
    await p.refresh();
    assert.match(coverage.textContent, /目录 6.*新鲜 2（其中实时买一 1）.*买一快照 1.*历史 2.*尚无可用报价 1/);
    assert.match(health.textContent, /价格行情连接断开.*买一快照查询失败/);
    assert.equal(health.classList.contains('warning'), true);
    assert.doesNotMatch(p.$('#extreme-panel').textContent, /synthetic upstream failure/);
    assert.match(details.textContent, /买一连接数：2.*已订阅标的：6/);
    assert.match(scope.textContent, /榜单优先使用实时买一.*Telegram 通知仍只用原始价格.*不使用买一或快照/);
    assert.equal(badge.classList.contains('success'), false);
    assert.match(overview.textContent, /当前暂停.*行情连接已断开/);
    Object.assign(scanner, { connected: true, price_ready: true, quote_live_count: 0, snapshot_count: 0, historical_count: 3,
      bid_connections: 0, bid_subscribed: 0, snapshot_error: '' });
    await p.refresh();
    await wait(() => badge.classList.contains('success'), 'price-only notification readiness');
    assert.match(coverage.textContent, /新鲜 2（其中实时买一 0）.*买一快照 0/);
    assert.match(details.textContent, /买一连接数：0.*已订阅标的：0/);
    assert.doesNotMatch(health.textContent, /买一快照查询失败/);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW15 active template edits guard unload and survive close, Escape and reopen without confirming', async () => {
  const p = await page();
  try {
    p.$('#tab-strategies').click(); p.$('[data-edit-template="tpl_one"]').click();
    p.input('#template-name-input', 'Unconfirmed template'); p.input('#template-conditions [data-field="threshold_percent"]', '99');
    assert.equal(p.unload(), true);
    p.$('#close-template-dialog').click(); assert.equal(p.unload(), true);
    p.$('[data-edit-template="tpl_one"]').click();
    assert.equal(p.$('#template-name-input').value, 'Unconfirmed template'); assert.equal(p.$('#template-conditions [data-field="threshold_percent"]').value, '99');
    p.$('#template-dialog').dispatchEvent(new p.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    p.$('[data-edit-template="tpl_one"]').click(); assert.equal(p.$('#template-name-input').value, 'Unconfirmed template');
    p.$('#confirm-template-btn').click(); assert.equal(p.$('#template-dialog').hidden, true); assert.match(p.$('#template-list').textContent, /Unconfirmed template/);
    p.$('[data-remove-template="tpl_one"]').click(); assert.equal(p.$('#template-list').children.length, 0);
    p.$('#tab-monitor').click(); p.$('[data-alert-symbol="BTCUSDT"]').click();
    assert.equal(p.$('#apply-template-select').options.length, 1, 'a valid empty draft must not resurrect saved template');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW15 unconfirmed new template survives backdrop closing and global reload cancellation', async () => {
  const p = await page();
  try {
    p.$('#tab-strategies').click(); p.$('#add-template-button').click(); p.input('#template-name-input', 'New draft');
    p.input('#template-conditions [data-field="threshold_percent"]', 'not numeric');
    p.$('#template-dialog').dispatchEvent(new p.window.MouseEvent('click', { bubbles: true }));
    assert.equal(p.unload(), true);
    p.confirm = false; p.$('#reload-button').click(); assert.equal(p.confirmations.length, 1);
    p.$('#add-template-button').click(); assert.equal(p.$('#template-name-input').value, 'New draft'); assert.equal(p.$('#template-conditions [data-field="threshold_percent"]').value, 'not numeric');
    p.$('#close-template-dialog').click(); p.confirm = true; p.$('#reload-button').click(); await wait(() => /已载入/.test(p.$('#save-message').textContent));
    assert.equal(p.unload(), false); p.$('#add-template-button').click(); assert.equal(p.$('#template-name-input').value, '');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

function ordinarySaveFixture(initial, mutate = () => {}) {
  return page((call, f) => {
    if (call.url.startsWith(stockListPath)) return listResult();
    if (call.url !== '/api/settings' || call.method !== 'POST') return;
    assert.deepEqual(JSON.parse(call.body), { revision: initial.revision, poll_interval: '37s', dry_run: true, markets: initial.markets });
    f.stored = { ...structuredClone(initial), revision: 'ordinary-r2', poll_interval: '37s' };
    mutate(f.stored);
    return { status: 200, body: { revision: f.stored.revision } };
  }, initial);
}

async function saveOrdinaryFromConnections(p) {
  p.$('#tab-connections').click(); p.$('#runtime-toggle').click();
  await wait(() => !p.$('#binance-catalog-refresh').disabled);
  p.input('#poll-interval-amount', '37');
  assert.equal(p.$('#save-button').disabled, false);
  p.$('#save-button').click();
  await wait(() => p.$('#save-message').matches('.success, .error'));
}

test('legacy ordinary save preserves both Extreme markets’ independent drafts and notices', async () => {
  const { alerts, webhooks, templates, ...legacy } = settings();
  legacy.stock_extreme = { ...extreme(), threshold_5m: 8, webhook_id: '' };
  const p = await ordinarySaveFixture(legacy);
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-notifications-toggle').click(); p.$('#extreme-toggle-btn-off').click();
    p.$('[data-extreme-market="binance_stocks"]').click(); p.$('#extreme-threshold-toggle').click();
    p.input('#extreme-thresh-5m', '0'); p.$('#save-extreme-thresholds').click();
    const notice = p.$('#extreme-threshold-message').textContent;
    assert.match(notice, /请检查阈值/);
    await saveOrdinaryFromConnections(p);
    assert.equal(p.$('#save-message').classList.contains('success'), true);
    assert.match(p.$('#runtime-saved-summary').textContent, /已保存.*37 秒/);
    assert.deepEqual(p.stored.extreme, legacy.extreme);
    assert.deepEqual(p.stored.stock_extreme, legacy.stock_extreme);
    p.$('#tab-extreme').click();
    assert.equal(p.$('#extreme-thresh-5m').value, '0', 'ordinary save discarded the stock threshold draft');
    assert.equal(p.$('#extreme-threshold-message').textContent, notice);
    assert.match(p.$('#extreme-threshold-summary').textContent, /5m ≥ 8%.*未保存/);
    p.$('[data-extreme-market="binance"]').click();
    assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    assert.match(p.$('#extreme-status-badge').textContent, /已保存.*开启/);
    assert.equal(p.unload(), true);
    assert.equal(p.extremePosts().length, 0);
    p.$('#reload-extreme-btn').click();
    await wait(() => !p.$('#settings-fields').disabled && p.$('#extreme-toggle-btn-on').getAttribute('aria-pressed') === 'true');
    p.$('[data-extreme-market="binance_stocks"]').click();
    assert.equal(p.$('#extreme-thresh-5m').value, '8');
    assert.equal(p.$('#extreme-threshold-message').hidden, true);
    assert.equal(p.unload(), false);
  } finally { await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

for (const legacy of [true, false]) test(`${legacy ? 'legacy' : 'modern'} ordinary save rejects unexpected changes to persisted Extreme config`, async () => {
  const initial = { ...settings(), stock_extreme: { ...extreme(), threshold_5m: 8, webhook_id: '' } };
  if (legacy) for (const key of ['alerts', 'webhooks', 'templates']) delete initial[key];
  const p = await ordinarySaveFixture(initial, saved => {
    if (legacy) saved.extreme.webhook_id = '';
    else saved.stock_extreme.threshold_5m = 77;
  });
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-notifications-toggle').click(); p.$('#extreme-toggle-btn-off').click();
    await saveOrdinaryFromConnections(p);
    assert.equal(p.$('#save-message').classList.contains('success'), false);
    assert.match(p.$('#save-message').textContent, /异动|极端/);
    assert.equal(p.$('#save-button').disabled, true);
    assert.match(p.$('#revision-label').textContent, /r1$/);
    p.$('#tab-extreme').click();
    assert.equal(p.$('#extreme-conflict').hidden, false);
    assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    assert.match(p.$('#extreme-status-badge').textContent, /已保存.*开启/);
    p.$('[data-extreme-market="binance_stocks"]').click();
    assert.match(p.$('#extreme-threshold-summary').textContent, /5m ≥ 8%/);
  } finally { await new Promise(resolve => setImmediate(resolve)); p.close(); }
});

test('MW14 only extreme drafts do not expose unrelated save bar and cancelled logout retains draft', async () => {
  const p = await page();
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#tab-connections').click();
    assert.equal(p.$('.save-bar').hidden, true);
    p.confirm = false; p.$('#logout-button').click(); assert.equal(p.confirmations.length, 1);
    assert.equal(p.calls.filter(c => c.url === '/api/logout').length, 0); assert.equal(p.unload(), true);
    p.$('#tab-extreme').click(); assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    await wait(() => !p.$('#binance-catalog-refresh').disabled, 'catalog status settled');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW14 unsaved mute never claims active effect; draft guards, discard and save bars are isolated', async () => {
  const p = await page();
  try {
    p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click();
    assert.equal(p.extremePosts().length, 0);
    assert.match(p.$('#extreme-status-badge').textContent, /已保存.*开启/);
    assert.match(p.$('#extreme-status-desc').textContent, /未保存.*静音|静音.*未保存/);
    assert.equal(p.unload(), true);
    p.confirm = false; p.$('#reload-extreme-btn').click();
    assert.equal(p.confirmations.length, 1); assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    p.confirm = true; p.$('#reload-extreme-btn').click();
    await wait(() => p.$('#extreme-toggle-btn-on').getAttribute('aria-pressed') === 'true');
    assert.equal(p.unload(), false);
    p.$('#tab-connections').click(); assert.equal(p.$('.save-bar').hidden, true);
    p.input('#poll-interval', '45s'); assert.equal(p.$('.save-bar').hidden, false);
    p.$('#tab-extreme').click(); assert.equal(p.$('.save-bar').hidden, true);
    p.$('#tab-connections').click(); assert.equal(p.$('.save-bar').hidden, false);
    p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click();
    p.$('#tab-connections').click(); p.$('#reload-button').click();
    await wait(() => p.$('#poll-interval').value === '30s'); p.$('#tab-extreme').click();
    assert.equal(p.$('#extreme-toggle-btn-on').getAttribute('aria-pressed'), 'true'); assert.equal(p.unload(), false);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW05 busy state disables every save surface and both directions of the mutex reject writes', async () => {
  const gate = deferred();
  const p = await page(call => call.url === '/api/settings' && call.method === 'POST' ? gate.promise : undefined);
  try {
    p.$('#tab-strategies').click(); p.$('[data-remove-template="tpl_one"]').click();
    p.input('#poll-interval', '45s'); p.$('#settings-form').dispatchEvent(new p.window.Event('submit', { cancelable: true }));
    await wait(() => p.calls.some(c => c.url === '/api/settings' && c.method === 'POST'));
    assert.equal(p.$('#save-templates-button').disabled, true, 'template button must reflect global busy state');
    assert.equal(p.$('#save-extreme-btn').disabled, true);
    p.$('#save-extreme-btn').dispatchEvent(new p.window.Event('click')); assert.equal(p.extremePosts().length, 0);
    gate.resolve({ status: 400, body: { error: 'fixture rejected' } }); await wait(() => !p.$('#settings-fields').disabled);
    assert.equal(p.$('#save-templates-button').disabled, false); assert.deepEqual(p.errors, []);
  } finally { gate.resolve({ status: 400, body: {} }); await new Promise(r => setTimeout(r, 10)); p.close(); }
});

test('MW05 extreme save participates in every global write, reload, logout and unload guard', async () => {
  const gate = deferred();
  const p = await page(call => call.url === '/api/extreme-settings' ? gate.promise : undefined);
  try {
    p.input('#poll-interval', '45s'); p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
    await wait(() => p.extremePosts().length === 1);
    assert.equal(p.$('#save-button').disabled, true); assert.equal(p.$('#reload-button').disabled, true); assert.equal(p.$('#logout-button').disabled, true);
    assert.equal(p.$('#settings-fields').disabled, false, 'extreme inputs remain editable during IO');
    assert.equal(p.unload(), true);
    const count = p.calls.length;
    p.$('#settings-form').dispatchEvent(new p.window.Event('submit', { cancelable: true }));
    p.$('#logout-button').dispatchEvent(new p.window.Event('click'));
    p.$('#reload-button').dispatchEvent(new p.window.Event('click'));
    p.$('#save-templates-button').dispatchEvent(new p.window.Event('click'));
    p.$('#binance-add-button').dispatchEvent(new p.window.Event('click'));
    await new Promise(r => setTimeout(r, 20));
    assert.equal(p.calls.length, count, 'programmatic events cannot bypass busy guards');
    gate.resolve({ status: 400, body: { error: 'fixture rejected' } });
    await wait(() => !p.$('#save-extreme-btn').disabled);
  } finally { gate.resolve({ status: 400, body: {} }); p.close(); }
});

test('MW05 extreme save requires readback, preserves unrelated drafts and in-flight edits', async () => {
  const gate = deferred(); let readbackHeld = false;
  const p = await page((call, f) => {
    if (call.url === '/api/settings' && call.method === 'GET' && f.extremePosts().length) { readbackHeld = true; return gate.promise; }
  });
  try {
    p.input('#poll-interval', '45s');
    p.input('#webhook-url', 'unsaved-secret-draft');
    p.$('#tab-extreme').click(); p.$('#extreme-toggle-btn-off').click(); p.$('#save-extreme-btn').click();
    await wait(() => readbackHeld, 'readback held');
    assert.doesNotMatch(p.$('#extreme-message').textContent, /已保存|保存成功/);
    const posted = JSON.parse(p.extremePosts()[0].body);
    assert.deepEqual(posted, { revision: 'r1', market: 'binance', section: 'notifications', notify_wechat: false });
    assert.equal(p.extremePosts()[0].headers['X-CSRF-Token'], 'fake-csrf');
    p.input('#extreme-thresh-5m', '99');
    gate.resolve({ status: 200, body: p.stored });
    await wait(() => /读回核对/.test(p.$('#extreme-message').textContent), 'verified save');
    assert.equal(p.$('#extreme-thresh-5m').value, '99');
    await p.refresh();
    assert.equal(p.$('#extreme-thresh-5m').value, '99');
    assert.equal(p.$('#poll-interval').value, '45s'); assert.equal(p.$('#webhook-url').value, 'unsaved-secret-draft');
    assert.equal(p.$('#save-extreme-btn').disabled, true); assert.equal(p.$('#save-extreme-thresholds').disabled, false); assert.equal(p.unload(), true);
    assert.match(p.$('#revision-label').textContent, /r2/); assert.deepEqual(p.errors, []);
  } finally { gate.resolve({ status: 200, body: p.stored }); p.close(); }
});

test('MW01 saved nondefault thresholds hydrate initially and reload, independent of status failure', async () => {
  const initial = settings(); initial.extreme.notify_wechat = false;
  const p = await page(call => call.url === '/api/status' ? { status: 503, body: {} } : undefined, initial);
  try {
    p.$('#tab-extreme').click();
    assert.deepEqual(thresholds.map(w => p.$('#extreme-thresh-' + w).value), ['20', '25', '50', '80']);
    assert.equal(p.$('#extreme-toggle-btn-off').getAttribute('aria-pressed'), 'true');
    p.stored.extreme.threshold_5m = 22;
    p.$('#tab-connections').click(); p.$('#reload-button').click();
    await wait(() => /已载入/.test(p.$('#save-message').textContent)); p.$('#tab-extreme').click();
    assert.equal(p.$('#extreme-thresh-5m').value, '22');
    assert.equal(p.extremePosts().length, 0); assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});
