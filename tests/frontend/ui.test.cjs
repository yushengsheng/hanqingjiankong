'use strict';
// Actual bundled DOM + JS; API responses below are synthetic fixtures, not live data.
// Run with jsdom available via NODE_PATH; no production dependencies are needed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const realStrategy = () => ({ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m' });
const settings = () => ({ revision: 'rev-1', poll_interval: '30s', dry_run: true, webhook_configured: false, alpaca_configured: false, markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [], strategies: [] } } });
const populated = () => { const data = settings(); data.markets.binance = { symbols: ['BTCUSDT'], strategies: [realStrategy()] }; return data; };
const status = () => ({ running: true, dry_run: true, last_tick: null, last_results: [] });
async function waitFor(check, message = 'condition') {
  for (let i = 0; i < 100; i++) { if (check()) return; await new Promise(resolve => setTimeout(resolve, 5)); }
  assert.fail('Timed out: ' + message);
}
async function page(handler) {
  const virtualConsole = new VirtualConsole();
  const consoleErrors = [];
  virtualConsole.on('jsdomError', error => consoleErrors.push(error.message));
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'), { url: 'https://monitor.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole });
  const style = dom.window.document.createElement('style');
  style.textContent = fs.readFileSync(path.join(assets, 'app.css'), 'utf8');
  dom.window.document.head.append(style);
  const calls = [];
  dom.window.fetch = async (url, options = {}) => {
    const call = { url, ...options }; calls.push(call);
    const response = await handler(call);
    return { ok: response.status >= 200 && response.status < 300, status: response.status, json: async () => response.body };
  };
  dom.window.confirm = () => true;
  dom.window.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
  await new Promise(resolve => setTimeout(resolve, 0));
  return { dom, window: dom.window, document: dom.window.document, calls, consoleErrors, close: () => dom.window.close() };
}
async function authenticatedPage(handler = () => undefined, initial = settings()) {
  let latest = initial;
  let watchSerial = 0;
  return page(async call => {
    const custom = await handler(call);
    if (custom) {
      if (call.url === '/api/settings' && call.method === 'GET' && custom.status === 200) latest = custom.body;
      return custom;
    }
    if (call.url === '/api/watchlist' && call.method === 'POST') {
      const body = JSON.parse(call.body);
      latest = { ...latest, revision: `watch-${++watchSerial}`, markets: { ...latest.markets, [body.market]: { ...latest.markets[body.market], symbols: body.symbols } } };
      return { status: 200, body: { revision: latest.revision } };
    }
    if (call.url === '/api/alert-templates' && call.method === 'POST') {
      const body = JSON.parse(call.body);
      latest = { ...latest, revision: `tpl-${++watchSerial}`, templates: body.templates };
      return { status: 200, body: { revision: latest.revision } };
    }
    if (call.url === '/api/webhook/status') return { status: 200, body: { configured: latest.webhook_configured, dry_run: latest.dry_run, revision: latest.revision, last_test: null, cooldown_seconds: 0 } };
    if (call.url === '/api/session') return { status: 200, body: { csrf: 'memory-token' } };
    if (call.url === '/api/binance-stocks-catalog' && call.method === 'GET') return { status: 200, body: { revision: 'fixture-catalog', configured: false } };
    if (call.url === '/api/settings' && (!call.method || call.method === 'GET')) return { status: 200, body: latest };
    if (call.url === '/api/status') return { status: 200, body: status() };
    if (call.url.startsWith('/api/spot-extreme-symbols?') && call.method === 'GET') return { status: 200, body: { total: 0, items: [] } };
    throw new Error('Unexpected URL ' + call.url);
  });
}
async function loaded(p) { await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded settings'); }
function submit(p, id = 'settings-form') { p.document.getElementById(id).dispatchEvent(new p.window.Event('submit', { bubbles: true, cancelable: true })); }
function setInput(p, selector, value) {
  const input = p.document.querySelector(selector); assert.ok(input, selector);
  if (typeof value === 'boolean') input.checked = value; else input.value = value;
  input.dispatchEvent(new p.window.Event('input', { bubbles: true }));
  input.dispatchEvent(new p.window.Event('change', { bubbles: true }));
  return input;
}
const cards = (p, market = 'binance') => p.document.querySelectorAll(`#${market}-strategies .strategy-card`);
const field = (p, name, market = 'binance', index = 0) => cards(p, market)[index].querySelector(`[data-field="${name}"]`);
function setField(p, name, value, market = 'binance', index = 0) { return setInput(p, `#${market}-strategies .strategy-card:nth-child(${index + 1}) [data-field="${name}"]`, value); }
function validStrategy(p, market = 'binance') { p.document.querySelector(`#add-${market}-strategy`).click(); setInput(p, `#${market}-symbols`, market === 'binance' ? 'BTCUSDT' : 'AAPL'); }
const posts = p => p.calls.filter(call => call.url === '/api/settings' && call.method === 'POST');
const webhookPosts = p => p.calls.filter(call => call.url === '/api/webhook/test' && call.method === 'POST');
const webhookSettings = () => ({ ...settings(), webhook_configured: true });
const watchPosts = p => p.calls.filter(call => call.url === '/api/watchlist' && call.method === 'POST');

test('Compact runtime summary only changes after verified settings readback', async () => {
  const initial = { ...settings(), poll_interval: '47s' };
  let releaseReadback;
  let stored = initial;
  const p = await authenticatedPage(call => {
    if (call.url !== '/api/settings') return;
    if (call.method === 'POST') {
      stored = { ...stored, ...JSON.parse(call.body), revision: 'verified-runtime' };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (stored !== initial) return new Promise(resolve => { releaseReadback = () => resolve({ status: 200, body: stored }); });
  }, initial);
  try {
    await loaded(p);
    p.document.querySelector('#tab-connections').click();
    const summary = p.document.querySelector('#runtime-saved-summary');
    assert.equal(summary.textContent, '已保存：安全演练 · 轮询 47 秒');
    p.document.querySelector('#runtime-toggle').click();
    setInput(p, '#poll-interval-amount', '53');
    assert.equal(summary.textContent, '已保存：安全演练 · 轮询 47 秒');
    assert.equal(posts(p).length, 0);
    submit(p);
    await waitFor(() => releaseReadback);
    assert.equal(summary.textContent, '已保存：安全演练 · 轮询 47 秒');
    releaseReadback();
    await waitFor(() => summary.textContent === '已保存：安全演练 · 轮询 53 秒');
    assert.equal(posts(p).length, 1);
  } finally { p.close(); }
});

test('Binance catalog key is saved and cleared independently, with private readback', async () => {
  const endpoint = '/api/binance-stocks-catalog';
  const key = 'A7'.repeat(32), mask = 'A7A7⋯A7A7';
  let saved = { revision: 'empty', configured: false };
  let releaseReadback;
  const p = await authenticatedPage(call => {
    if (call.url !== endpoint) return;
    if (call.method === 'GET') {
      if (saved.revision === 'saved') return new Promise(resolve => { releaseReadback = () => resolve({ status: 200, body: saved }); });
      return { status: 200, body: saved };
    }
    const payload = JSON.parse(call.body);
    assert.equal(call.headers['X-CSRF-Token'], 'memory-token');
    if (payload.clear) {
      assert.deepEqual(payload, { revision: 'saved', clear: true });
      saved = { revision: 'cleared', configured: false };
    } else {
      assert.deepEqual(payload, { revision: 'empty', api_key: key });
      saved = { revision: 'saved', configured: true, symbol_count: 2, checked_at: '2026-11-22T04:00:00Z', api_key_preview: mask };
    }
    return { status: 200, body: { ...saved, ...(saved.configured ? { api_key_preview: 'POST⋯ONLY' } : {}) } };
  });
  try {
    await loaded(p);
    p.document.querySelector('#tab-connections').click();
    const input = p.document.querySelector('#binance-catalog-key');
    p.document.querySelector('#binance-catalog-toggle').click();
    const preview = p.document.querySelector('#binance-catalog-key-preview');
    assert.equal(input.type, 'password');
    await waitFor(() => !input.disabled);
    setInput(p, '#poll-interval', '25s');
    setInput(p, '#binance-catalog-key', 'invalid');
    p.document.querySelector('#binance-catalog-save').click();
    assert.equal(p.calls.filter(c => c.url === endpoint && c.method === 'POST').length, 0);
    setInput(p, '#binance-catalog-key', key);
    p.document.querySelector('#binance-catalog-save').click();
    await waitFor(() => releaseReadback, 'catalog GET after save');
    assert.equal(input.value, '');
    assert.equal(preview.textContent, '');
    assert.doesNotMatch(p.document.querySelector('#binance-catalog-message').textContent, /成功/);
    assert.equal(p.document.querySelector('#binance-catalog-save').disabled, true);
    releaseReadback();
    await waitFor(() => /成功/.test(p.document.querySelector('#binance-catalog-message').textContent));
    assert.equal(preview.textContent, mask);
    assert.match(p.document.querySelector('#binance-catalog-badge').textContent, /2 个标的/);
    assert.equal(p.document.querySelector('#poll-interval').value, '25s');
    assert.equal(posts(p).length, 0);
    p.document.querySelector('#binance-catalog-clear').click();
    await waitFor(() => p.document.querySelector('#binance-catalog-badge').textContent === '未配置');
    assert.equal(preview.textContent, '');
    assert.equal(p.document.querySelector('#binance-catalog-clear').hidden, true);
    assert.ok(!p.document.body.textContent.includes(key));
  } finally { p.close(); }
});

for (const [method, code, copy] of [['GET', 500, /无法读取.*目录.*服务端/], ['GET', 403, /无权读取/],
  ['POST', 400, /请求.*无效/], ['POST', 403, /无权/], ['POST', 424, /未能验证/], ['POST', 429, /稍后重试/]]) test(`catalog credential errors hide upstream text: ${method} ${code}`, async () => {
  const endpoint = '/api/binance-stocks-catalog';
  const syntheticKey = 'Q7'.repeat(32);
  const p = await authenticatedPage(call => {
    if (call.url !== endpoint) return;
    if (call.method !== method) return { status: 200, body: { revision: 'unchanged', configured: false } };
    if (call.method === 'POST') assert.deepEqual(JSON.parse(call.body), { revision: 'unchanged', api_key: syntheticKey });
    return { status: code, body: { error: `upstream-${syntheticKey}` } };
  });
  try {
    await loaded(p);
    const $ = selector => p.document.querySelector(selector);
    $('#tab-connections').click();
    $('#binance-catalog-toggle').click();
    if (method === 'POST') {
      await waitFor(() => !$('#binance-catalog-key').disabled);
      setInput(p, '#binance-catalog-key', syntheticKey);
      $('#binance-catalog-save').click();
    }
    await waitFor(() => !$('#binance-catalog-refresh').disabled);
    assert.ok(!p.document.body.textContent.includes(syntheticKey), `${method} ${code} exposed the full synthetic Key`);
    assert.match($('#binance-catalog-message').textContent, copy);
    if (method === 'POST') {
      assert.ok($('#binance-catalog-key').value === syntheticKey, 'known failure discarded the Key draft');
      assert.equal($('#binance-catalog-save').disabled, false);
    }
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('unknown Binance catalog save outcome requires a fresh read before retry', async () => {
  const endpoint = '/api/binance-stocks-catalog';
  const p = await authenticatedPage(call => {
    if (call.url !== endpoint) return;
    if (call.method === 'GET') return { status: 200, body: { revision: 'catalog', configured: false } };
    return { status: 502, body: {} };
  });
  try {
    await loaded(p);
    p.document.querySelector('#tab-connections').click();
    const input = p.document.querySelector('#binance-catalog-key');
    await waitFor(() => !input.disabled);
    p.document.querySelector('#binance-catalog-toggle').click();
    setInput(p, '#binance-catalog-key', 'X'.repeat(64));
    p.document.querySelector('#binance-catalog-save').click();
    await waitFor(() => /结果未确认/.test(p.document.querySelector('#binance-catalog-message').textContent));
    assert.equal(input.value, '');
    assert.equal(input.disabled, true);
    p.document.querySelector('#binance-catalog-refresh').click();
    await waitFor(() => !input.disabled);
  } finally { p.close(); }
});

test('discard removes a Binance catalog key draft even while status is loading', async () => {
  let reads = 0, release;
  const result = { status: 200, body: { revision: 'initial', configured: false } };
  const p = await authenticatedPage(call => {
    if (call.url !== '/api/binance-stocks-catalog') return;
    if (++reads === 1) return result;
    return new Promise(resolve => { release = () => resolve(result); });
  });
  try {
    await loaded(p);
    p.document.querySelector('#tab-connections').click();
    const input = p.document.querySelector('#binance-catalog-key');
    await waitFor(() => !input.disabled);
    p.document.querySelector('#binance-catalog-toggle').click();
    setInput(p, '#binance-catalog-key', 'B'.repeat(64));
    p.document.querySelector('#binance-catalog-refresh').click();
    await waitFor(() => Boolean(release));
    p.document.querySelector('#reload-button').click();
    await loaded(p);
    assert.equal(input.value.length, 0);
    release();
    await waitFor(() => !input.disabled);
    assert.equal(p.document.querySelector('#binance-catalog-save').disabled, true);
  } finally { p.close(); }
});

test('Binance catalog validation prevents concurrent logout until its result is known', async () => {
  let release;
  const p = await authenticatedPage(call => {
    if (call.url !== '/api/binance-stocks-catalog') return;
    if (call.method === 'GET') return { status: 200, body: { revision: 'initial', configured: false } };
    return new Promise(resolve => { release = () => resolve({ status: 401, body: {} }); });
  });
  try {
    await loaded(p);
    p.document.querySelector('#tab-connections').click();
    await waitFor(() => !p.document.querySelector('#binance-catalog-key').disabled);
    p.document.querySelector('#binance-catalog-toggle').click();
    setInput(p, '#binance-catalog-key', 'B'.repeat(64));
    p.document.querySelector('#binance-catalog-save').click();
    await waitFor(() => Boolean(release));
    const logout = p.document.querySelector('#logout-button');
    assert.equal(logout.disabled, true);
    logout.dispatchEvent(new p.window.Event('click'));
    assert.equal(p.calls.filter(call => call.url === '/api/logout').length, 0);
    release();
    await waitFor(() => !p.document.querySelector('#login-view').hidden);
    assert.equal(p.document.querySelector('#binance-catalog-key'), null);
  } finally { p.close(); }
});

test('v4 instant observer verifies narrow write without saving strategy or secret drafts', async () => {
  let stored = settings();
  let resolveRead;
  let wrote = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/watchlist') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'rev-watch', markets: { ...stored.markets, [body.market]: { ...stored.markets[body.market], symbols: body.symbols } } };
      wrote = true;
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET' && wrote) return new Promise(resolve => { resolveRead = () => resolve({ status: 200, body: stored }); });
  }, stored);
  try {
    await loaded(p);
    p.document.querySelector('#add-binance-strategy').click();
    setField(p, 'threshold_percent', 'invalid');
    const card = cards(p)[0];
    setInput(p, '#webhook-url', 'not-a-valid-secret-draft');
    setInput(p, '#alpaca-key', 'unpaired-draft');
    setInput(p, '#dry-run', false);
    setInput(p, '#alpaca-symbols', 'MSFT');
    setInput(p, '#binance-add-symbol', 'btc/usdt');
    p.document.querySelector('#binance-add-button').click();
    await waitFor(() => resolveRead, 'watch readback');
    assert.equal(p.document.querySelectorAll('#watch-table tbody tr').length, 0, 'not claimed before readback');
    submit(p);
    p.document.querySelector('#binance-add-button').dispatchEvent(new p.window.Event('click'));
    assert.equal(watchPosts(p).length, 1);
    assert.equal(posts(p).length, 0);
    assert.deepEqual(JSON.parse(watchPosts(p)[0].body), { revision: 'rev-1', market: 'binance', symbols: ['BTCUSDT'] });
    assert.equal(watchPosts(p)[0].headers['X-CSRF-Token'], 'memory-token');
    assert.equal(watchPosts(p)[0].credentials, 'same-origin');
    assert.equal(watchPosts(p)[0].cache, 'no-store');
    resolveRead();
    await waitFor(() => p.document.querySelector('#watch-table tbody tr'));
    assert.equal(cards(p)[0], card);
    assert.equal(field(p, 'threshold_percent').value, 'invalid');
    assert.equal(p.document.querySelector('#webhook-url').value, 'not-a-valid-secret-draft');
    assert.equal(p.document.querySelector('#alpaca-key').value, 'unpaired-draft');
    assert.equal(p.document.querySelector('#dry-run').checked, false);
    assert.equal(p.document.querySelector('#alpaca-symbols').value, 'MSFT');
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-watch/);
    assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    assert.match(p.document.querySelector('.row-status').textContent, /仅观察.*未配置警报/);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v4 public observer prices are distinct from evaluations', async () => {
  const initial = settings(); initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ market: 'alpaca', symbol: 'QQQ', status: 'delayed', price: 543.21, quote_time: '2026-01-02T15:30:00Z', feed: 'yahoo-public' }] } } : undefined, initial);
  try {
    await loaded(p);
    p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.match(p.document.querySelector('#alpaca-add-symbol').placeholder, /QQQ|AAPL/);
    assert.match(p.document.querySelector('#alpaca-add-button').textContent, /添加观察/);
    await waitFor(() => /543.21/.test(p.document.querySelector('#watch-table').textContent));
    assert.match(p.document.querySelector('.row-status').textContent, /公开参考.*可能延迟.*休市.*仅观察.*未配置警报/);
    assert.match(p.document.querySelector('td[data-column="price"]').textContent, /2026/);
    assert.equal(p.document.querySelectorAll('td[data-column="change"]').length, 0);
    assert.equal(p.document.querySelectorAll('.result-card').length, 0);
    assert.equal(p.document.querySelector('.save-bar').hidden, true);
    assert.equal(p.document.querySelector('#alpaca-strategy-count').closest('span').hidden, true);
  } finally { p.close(); }
});

const modernSettings = () => ({ ...settings(), alerts: [], webhooks: [{ id: 'default', name: '原有通知', configured: true, headers_configured: true }] });
const futuresSettings = () => ({ ...modernSettings(), equity_source: 'binance_futures' });
const stocksSettings = () => ({ ...modernSettings(), equity_source: 'binance_stocks' });
const templateSettings = () => {
  const data = stocksSettings();
  data.markets = {
    binance: { symbols: ['BTCUSDT'], strategies: [] },
    alpaca: { symbols: ['QQQ', 'AAPL', 'TSLA'], strategies: [] }
  };
  data.webhooks = [
    { id: 'default', name: '原有通知', configured: true, headers_configured: true },
    { id: 'phone-2', name: '备用通知', configured: true, headers_configured: true }
  ];
  data.templates = [
    {
      id: 'tpl_std',
      name: '标准波动 5%',
      strategies: [
        { ...realStrategy(), id: 's1', window: '1h', direction: 'both', threshold_percent: 5, webhook_id: 'default' },
        { ...realStrategy(), id: 's2', window: '1d', direction: 'down', threshold_percent: 8, webhook_id: 'phone-2' }
      ]
    }
  ];
  data.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: [{ ...realStrategy(), webhook_id: 'phone-2' }, { ...realStrategy(), id: 's2', window: '1d', direction: 'down', threshold_percent: 8, cooldown: '0s', reset_ratio: 0.6, anchor_tolerance: '3m', max_price_age: '90s', webhook_id: 'default' }] }];
  return data;
};
const copySettings = templateSettings;
const copyButton = (p, symbol = 'QQQ') => p.document.querySelector(`[data-copy-alert-symbol="${symbol}"]`);
const pasteButton = (p, symbol = 'AAPL') => p.document.querySelector(`[data-paste-alert-symbol="${symbol}"]`);
const alertPosts = p => p.calls.filter(call => call.url === '/api/symbol-alerts' && call.method === 'POST');
const showStocks = p => p.document.querySelector('[data-market-switch="alpaca"]').click();

test('v070 native quote details collapse complete original metadata behind the primary price', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  const quote = { market: 'alpaca', symbol: 'QQQ', status: 'market_closed', price: 543.21, bid: 543.2, ask: 543.22, phase: 'C', trading_status: 'closed', quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [quote] } } : undefined, initial);
  try {
    await loaded(p); showStocks(p); await waitFor(() => p.document.querySelector('.stock-bbo'));
    const cell = p.document.querySelector('tbody td[data-column="price"]');
    const details = cell.querySelector('details.quote-details');
    assert.ok(details, 'native disclosure, not a tooltip or duplicated mobile price');
    assert.equal(details.open, false); assert.equal(details.querySelector('summary').textContent, '报价详情');
    assert.equal(cell.querySelector('.quote-price').textContent, '543.21 USD');
    assert.match(cell.textContent, /^543.21 USD/);
    assert.match(details.querySelector('.stock-bbo').textContent, /买价：543.2 USD.*卖价：543.22 USD/);
    assert.match(details.querySelector('.stock-session').textContent, /市场阶段：休市.*交易状态：closed/);
    assert.ok(details.textContent.includes('2026-01-02 23:30:00 北京时间'));
    assert.match(details.textContent, /binance-stock-midpoint.*保留报价.*当前不可评估/);
    assert.equal(cell.querySelectorAll('.quote-price').length, 1); assert.equal(details.closest('button'), null);
    const stamp = cell.querySelector('.quote-stamp');
    assert.ok(stamp && !details.contains(stamp), 'actual timestamp remains visible while metadata is collapsed');
    assert.equal(stamp.dateTime, quote.quote_time);
    assert.equal(stamp.title, '2026-01-02 23:30:00 北京时间');
    assert.match(stamp.textContent, /\d{1,2}:\d{2}:\d{2}/);
  } finally { p.close(); }
});

test('v070 quote disclosure and keyboard focus survive 200 status polls without retaining removed or cross-market state', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ']; initial.markets.binance.symbols = ['QQQ'];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: ['alpaca','binance'].map(market => ({ market, symbol: 'QQQ', status: 'watching', price: 123.45, quote_time: '2026-01-02T15:30:00Z', feed: market === 'alpaca' ? 'binance-stock-midpoint' : 'binance' })) } } : undefined, initial);
  try {
    await loaded(p); showStocks(p); await waitFor(() => p.document.querySelector('.quote-details'));
    const details = () => p.document.querySelector('tbody .quote-details');
    details().open = true; details().querySelector('summary').focus();
    for (let index = 0; index < 200; index++) {
      await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      p.document.querySelector('#refresh-status').click();
      await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      assert.equal(details().open, true, `poll ${index}: native open state`);
      assert.equal(p.document.activeElement, details().querySelector('summary'), `poll ${index}: keyboard focus`);
      assert.equal(p.document.querySelectorAll('tbody .quote-details').length, 1);
    }
    details().open = false; p.document.querySelector('#refresh-status').click(); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.equal(details().open, false, 'user closing remains closed');
    details().open = true;
    p.document.querySelector('[data-market-switch="binance"]').click(); assert.equal(details().open, false, 'identical ticker on another market is independent');
    showStocks(p); assert.equal(details().open, false, 'state exists only in current rows');
    details().open = true; p.document.querySelector('#reload-button').click(); await waitFor(() => !p.document.querySelector('#settings-fields').disabled);
    assert.equal(details().open, false, 'explicit reload clears disclosure state');
    details().open = true; p.document.querySelector('[data-remove-symbol="QQQ"]').click(); await waitFor(() => !p.document.querySelector('tbody [data-symbol="QQQ"]'));
    setInput(p, '#alpaca-add-symbol', 'QQQ'); p.document.querySelector('#alpaca-add-button').click(); await waitFor(() => p.document.querySelector('tbody [data-symbol="QQQ"]') && !p.document.querySelector('#settings-fields').disabled);
    p.document.querySelector('#refresh-status').click(); await waitFor(() => details());
    assert.equal(details().open, false, 'removed row state cannot return');
  } finally { p.close(); }
});

test('v070 single semantic table exposes responsive labels and each action once without altering numeric cell text', async () => {
  const initial = copySettings(); initial.alerts[0].strategies[1].window = '4h';
  const quote = { market: 'alpaca', symbol: 'QQQ', price: 110, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ ...quote, status: 'watching' }], last_results: ['1h','4h'].map(window => ({ ...quote, window, status: 'observed', anchor_price: 100, change_percent: 10 })) } } : undefined, initial);
  try {
    await loaded(p); showStocks(p); await waitFor(() => /110/.test(p.document.querySelector('#watch-table tbody').textContent));
    assert.equal(p.document.querySelectorAll('#watch-table').length, 1);
    assert.deepEqual([...p.document.querySelectorAll('#watch-table thead th')].map(cell => cell.dataset.column), ['symbol','price','change','change','status','actions']);
    const row = p.document.querySelector('tbody [data-symbol="QQQ"]');
    assert.equal(row.querySelector('th').scope, 'row'); assert.equal(row.querySelector('th').dataset.column, 'symbol');
    assert.equal(row.querySelector('td[data-column="price"]').dataset.label, '参考价（USD）');
    assert.deepEqual([...row.querySelectorAll('td[data-column="change"]')].map(cell => [cell.dataset.label, cell.textContent]), [['1 小时涨跌幅','+10%'],['4 小时涨跌幅','+10%']]);
    for (const cell of row.querySelectorAll('td')) assert.ok(cell.dataset.label, 'mobile labels on every data cell');
    for (const symbol of initial.markets.alpaca.symbols) {
      assert.equal(p.document.querySelectorAll(`[data-alert-symbol="${symbol}"]`).length, 1);
      assert.equal(p.document.querySelectorAll(`[data-remove-symbol="${symbol}"]`).length, 1);
      assert.equal(p.document.querySelectorAll(`[data-copy-alert-symbol="${symbol}"], [data-paste-alert-symbol="${symbol}"]`).length, 0);
      assert.equal(p.document.querySelectorAll(`[data-clear-alert-symbol="${symbol}"]`).length, 0, 'row has no redundant clear button');
    }
    assert.equal(p.document.querySelectorAll('#watch-table thead [data-sort]').length, 5, 'existing sorting is not lost on mobile');
  } finally { p.close(); }
});

test('v070 status compresses duplicate history while keeping every warning visible ahead of healthy observations', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: ['1h','4h','1d'].map((window, index) => ({ ...realStrategy(), id: `s${index}`, window, webhook_id: 'default' })) }];
  let mode = 'warming_up'; let offline = false;
  const quote = { market: 'alpaca', symbol: 'QQQ', price: 110, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: offline ? 503 : 200, body: { ...status(), watch_quotes: [{ ...quote, status: mode === 'warming_up' ? 'watching' : mode }], last_results: ['1h','4h','1d'].flatMap(window => mode === 'warming_up' ? [{ ...quote, window, status: mode }] : [{ ...quote, window, status: 'observed', price: 110, anchor_price: 100, change_percent: 10 }, { ...quote, window, status: 'triggered', price: 111, anchor_price: 99, change_percent: 12 }, { ...quote, window, status: 'stale' }]) } } : undefined, initial);
  try {
    await loaded(p); showStocks(p); await waitFor(() => p.document.querySelector('.result-card'));
    const rowStatus = () => p.document.querySelector('.row-status');
    assert.ok(rowStatus().querySelector('.status-primary'), 'visible hierarchy, not original unbounded status text');
    const visible = () => [...rowStatus().querySelectorAll('.status-primary, .status-secondary')].map(node => node.textContent).filter(Boolean).join(' / ');
    assert.equal(visible(), '积累历史：1小时、4小时、1天');
    assert.match(rowStatus().querySelector('.sr-only').textContent, /积累股票历史（需 1 小时）.*积累股票历史（需 4 小时）.*积累股票历史（需 1 天）/);
    for (const [kind, label] of [['disconnected','行情连接已断开'],['market_halted','市场停牌或暂停'],['market_closed','市场休市'],['stale','行情过期或无效'],['unavailable','行情暂不可用'],['unexpected','观察状态未知']]) {
      mode = kind; p.document.querySelector('#refresh-status').click(); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      assert.match(rowStatus().querySelector('.status-primary').textContent, new RegExp(label));
      assert.match(visible(), /达到阈值 ≠ 已送达/); assert.match(visible(), /行情过期或无效/); assert.match(visible(), /参考不一致/);
      assert.doesNotMatch(visible(), /正在观察|已观察/); assert.ok(rowStatus().classList.contains('degraded'));
      assert.equal(visible().split('参考不一致').length, 2, 'deduplicated warnings');
    }
    offline = true; p.document.querySelector('#refresh-status').click(); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.match(rowStatus().querySelector('.status-primary').textContent, /^离线 · 上次/);
    assert.match(visible(), /达到阈值.*参考不一致/);
  } finally { p.close(); }
});

test('v070 compact shell describes per-symbol alerts and labels the existing accessible sort toolbar', async () => {
  const p = await authenticatedPage(() => undefined, modernSettings());
  try {
    await loaded(p);
    assert.match(p.document.querySelector('#login-view .muted').textContent, /逐标的警报/);
    assert.doesNotMatch(p.document.querySelector('#login-view .muted').textContent, /统一策略/);
    assert.equal(p.document.querySelector('#watch-table thead').getAttribute('aria-label'), '行情排序');
    assert.match(p.document.querySelector('#watch-table caption').textContent, /窗口涨跌仅来自实际警报评估/);
    assert.ok(p.document.querySelector('#market-source-hint')); assert.ok(p.document.querySelector('#stock-history-note'));
    assert.equal(p.document.querySelector('#stock-history-note').tagName, 'DETAILS');
    assert.match(p.document.querySelector('#stock-history-note > summary').textContent, /各窗口.*真实历史/);
    assert.equal(p.document.querySelector('#stock-history-note').open, false);
    assert.equal(p.document.querySelector('#watch-table thead').dataset.mobileLabel, '排序');
    assert.equal(p.document.querySelectorAll('[style], [onclick]').length, 0);
  } finally { p.close(); }
});

test('v070 quote-free rows keep unavailable values and evaluated flat prices never become triggered', async () => {
  const initial = modernSettings(); initial.markets.binance.symbols = ['BTCUSDT','ETHUSDT'];
  initial.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [{ market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 100, anchor_price: 100, change_percent: 0 }] } } : undefined, initial);
  try {
    await loaded(p); await waitFor(() => p.document.querySelector('.result-card'));
    const btc = p.document.querySelector('tbody [data-symbol="BTCUSDT"]'); const eth = p.document.querySelector('tbody [data-symbol="ETHUSDT"]');
    assert.equal(btc.querySelector('.quote-price').textContent, '100'); assert.equal(btc.querySelector('[data-column="change"]').textContent, '0%');
    assert.equal(btc.querySelector('.status-primary').textContent, '已观察'); assert.doesNotMatch(btc.textContent, /达到阈值/);
    assert.equal(eth.querySelector('.quote-price').textContent, '—'); assert.equal(eth.querySelector('[data-column="change"]').textContent, '—');
    assert.match(eth.querySelector('.status-primary').textContent, /仅观察.*未配置警报/);
    assert.equal(p.document.querySelectorAll('tbody .quote-details').length, 0, 'no placeholder metadata disclosures');
    assert.equal(webhookPosts(p).length, 0); assert.equal(alertPosts(p).length, 0);
  } finally { p.close(); }
});

test('v070 original source timestamps stay in disclosure while modal focus and logout isolation remain intact', async () => {
  const initial = copySettings(); const actual = '2026-01-02T15:30:00Z'; let loggedOut = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/logout') { loggedOut = true; return { status: 200, body: {} }; }
    if (call.url === '/api/session' && loggedOut) return { status: 401, body: {} };
    if (call.url === '/api/status') return { status: 200, body: { ...status(), last_tick: '2030-12-31T23:59:59Z', watch_quotes: [{ market: 'alpaca', symbol: 'QQQ', price: 543.21, status: 'watching', quote_time: actual, observed_at: '2031-01-01T00:00:00Z', feed: 'binance-stock-midpoint' }] } };
  }, initial);
  try {
    await loaded(p); showStocks(p); await waitFor(() => p.document.querySelector('.quote-details'));
    const details = p.document.querySelector('.quote-details'); details.open = true;
    const expected = '2026-01-02 23:30:00 北京时间';
    assert.ok(details.querySelector('.quote-time').textContent.includes(expected)); assert.doesNotMatch(details.textContent, /2030|2031/);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click(); const close = p.document.querySelector('#close-alert-dialog'); close.focus();
    p.document.querySelector('#refresh-status').click(); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.equal(p.document.activeElement, close, 'disclosure restoration does not steal modal focus'); assert.equal(p.document.querySelector('.quote-details').open, true);
    close.click(); p.document.querySelector('#logout-button').click(); await waitFor(() => p.document.querySelector('#app-view').hidden);
    assert.equal(p.document.querySelectorAll('.quote-details, .quote-price, .row-status').length, 0);

  } finally { p.close(); }
});

test('templates: alert template management UI renders saved templates with conditions', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="strategies"]').click();
    assert.equal(p.document.querySelector('#templates-section').hidden, false);
    assert.equal(p.document.querySelector('#templates-empty').hidden, true);
    const cards = p.document.querySelectorAll('#template-list .template-card');
    assert.equal(cards.length, 1);
    assert.equal(cards[0].querySelector('.template-card-title').textContent, '标准波动 5%');
    assert.match(cards[0].textContent, /1 小时.*涨跌.*≥ 5%/);
    assert.match(cards[0].textContent, /1 天.*下跌.*≥ 8%/);
    assert.ok(cards[0].querySelector('[data-edit-template="tpl_std"]'));
    assert.ok(cards[0].querySelector('[data-remove-template="tpl_std"]'));
  } finally { p.close(); }
});

test('templates: creating new template via modal validates name and conditions', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="strategies"]').click();
    p.document.querySelector('#add-template-button').click();
    assert.equal(p.document.querySelector('#template-dialog').hidden, false);

    p.document.querySelector('#confirm-template-btn').click();
    assert.match(p.document.querySelector('#template-message').textContent, /模板名称/);

    setInput(p, '#template-name-input', '新短线模板 3%');
    setInput(p, '#template-conditions [data-field="threshold_percent"]', '3');
    p.document.querySelector('#confirm-template-btn').click();
    assert.equal(p.document.querySelector('#template-dialog').hidden, true);

    const cards = p.document.querySelectorAll('#template-list .template-card');
    assert.equal(cards.length, 2);
    assert.equal(cards[1].querySelector('.template-card-title').textContent, '新短线模板 3%');
    assert.equal(p.document.querySelector('#save-templates-button').disabled, false);
  } finally { p.close(); }
});

test('templates: saving templates sends /api/alert-templates and merges readback', async () => {
  let stored = templateSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/alert-templates') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'rev-tpl', templates: body.templates };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="strategies"]').click();
    p.document.querySelector('#add-template-button').click();
    setInput(p, '#template-name-input', '新模板');
    p.document.querySelector('#confirm-template-btn').click();
    p.document.querySelector('#save-templates-button').click();
    await waitFor(() => /保存成功|已保存/.test(p.document.querySelector('#templates-message').textContent));
    assert.equal(p.calls.filter(c => c.url === '/api/alert-templates').length, 1);
    assert.equal(p.document.querySelector('#save-templates-button').disabled, true);
  } finally { p.close(); }
});

test('templates: deleting template prompts confirmation and updates list', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="strategies"]').click();
    let confirmed = false;
    p.window.confirm = () => { confirmed = true; return true; };
    p.document.querySelector('[data-remove-template="tpl_std"]').click();
    assert.ok(confirmed);
    assert.equal(p.document.querySelectorAll('#template-list .template-card').length, 0);
    assert.equal(p.document.querySelector('#templates-empty').hidden, false);
    assert.equal(p.document.querySelector('#save-templates-button').disabled, false);
  } finally { p.close(); }
});

test('templates: symbol alert dialog offers template dropdown to populate conditions', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p); showStocks(p);
    p.document.querySelector('[data-alert-symbol="AAPL"]').click();
    assert.equal(p.document.querySelector('#alert-dialog').hidden, false);
    const select = p.document.querySelector('#apply-template-select');
    assert.ok(select);
    assert.equal(select.options.length, 2);
    assert.match(select.options[1].textContent, /标准波动 5%/);
    select.value = 'tpl_std';
    p.document.querySelector('#apply-template-btn').click();
    const cards = p.document.querySelectorAll('#alert-conditions .strategy-card');
    assert.equal(cards.length, 2);
    assert.equal(cards[0].querySelector('[data-field="threshold_percent"]').value, '5');
    assert.equal(cards[1].querySelector('[data-field="threshold_percent"]').value, '8');
    assert.match(p.document.querySelector('#alert-message').textContent, /已套用模板「标准波动 5%」/);
  } finally { p.close(); }
});

test('templates: symbol alert can be customized after applying template', async () => {
  let stored = templateSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'rev-alert', alerts: [...stored.alerts.filter(a => a.market !== body.market || a.symbol !== body.symbol), ...(body.strategies.length ? [{ market: body.market, symbol: body.symbol, strategies: body.strategies }] : [])] };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); showStocks(p);
    p.document.querySelector('[data-alert-symbol="AAPL"]').click();
    p.document.querySelector('#apply-template-select').value = 'tpl_std';
    p.document.querySelector('#apply-template-btn').click();
    setInput(p, '#alert-conditions [data-field="threshold_percent"]', '4.5');
    p.document.querySelector('#save-symbol-alerts').click();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    const call = p.calls.find(c => c.url === '/api/symbol-alerts');
    const body = JSON.parse(call.body);
    assert.equal(body.symbol, 'AAPL');
    assert.equal(body.strategies[0].threshold_percent, 4.5);
  } finally { p.close(); }
});

test('templates: newly created template in draft is immediately selectable and applicable in symbol alerts without prior backend save', async () => {
  const init = stocksSettings();
  init.markets = {
    binance: { symbols: ['BTCUSDT'], strategies: [] },
    alpaca: { symbols: ['QQQ', 'AAPL'], strategies: [] }
  };
  const p = await authenticatedPage(() => undefined, init);
  try {
    await loaded(p);
    // 1. Go to template tab and create template
    p.document.querySelector('[data-tab="strategies"]').click();
    p.document.querySelector('#add-template-button').click();
    setInput(p, '#template-name-input', '急跌防范5%');
    p.document.querySelector('#confirm-template-btn').click();
    assert.equal(p.document.querySelector('#template-dialog').hidden, true);

    // 2. Go to monitor tab and open crypto symbol alert dialog
    p.document.querySelector('[data-tab="monitor"]').click();
    p.document.querySelector('[data-alert-symbol="BTCUSDT"]').click();
    assert.equal(p.document.querySelector('#alert-dialog').hidden, false);

    // 3. Dropdown has the new template immediately
    const select = p.document.querySelector('#apply-template-select');
    assert.ok(select);
    assert.equal(select.options.length, 2);
    assert.match(select.options[1].textContent, /急跌防范5%/);

    // 4. Change event triggers template application
    select.value = select.options[1].value;
    select.dispatchEvent(new p.window.Event('change', { bubbles: true }));
    let cards = p.document.querySelectorAll('#alert-conditions .condition-card');
    assert.equal(cards.length, 1);
    assert.match(p.document.querySelector('#alert-message').textContent, /已套用模板「急跌防范5%」/);

    // 5. Close and test US stock alert dialog
    p.document.querySelector('#close-alert-dialog').click();
    showStocks(p);
    p.document.querySelector('[data-alert-symbol="AAPL"]').click();
    const stockSelect = p.document.querySelector('#apply-template-select');
    assert.equal(stockSelect.options.length, 2);
    stockSelect.value = stockSelect.options[1].value;
    p.document.querySelector('#apply-template-btn').click();
    cards = p.document.querySelectorAll('#alert-conditions .condition-card');
    assert.equal(cards.length, 1);
  } finally { p.close(); }
});

test('alerts: condition card preset click syncs summary pill, empty state and 10 condition limit enforced', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p); showStocks(p);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    let card = p.document.querySelector('#alert-conditions .condition-card');
    assert.ok(card);

    // 1. Preset button click updates pill immediately
    const preset15m = card.querySelector('[data-window-preset="15m"]');
    assert.ok(preset15m);
    preset15m.click();
    assert.equal(card.querySelector('[data-role="pill-window"]').textContent, '回看 15分钟');

    // 2. Applying template keeps the template value displayed in select
    const select = p.document.querySelector('#apply-template-select');
    select.value = 'tpl_std';
    p.document.querySelector('#apply-template-btn').click();
    assert.equal(select.value, 'tpl_std');

    // 3. Removing conditions displays empty state
    while (p.document.querySelector('#alert-conditions .condition-card')) {
      p.document.querySelector('#alert-conditions .condition-card [data-action="remove-strategy"]').click();
    }
    assert.equal(p.document.querySelector('#alert-conditions-empty').hidden, false);

    // 4. Adding 10 conditions disables add button with limit notice
    for (let i = 0; i < 10; i++) {
      p.document.querySelector('#add-alert-condition').click();
    }
    const addBtn = p.document.querySelector('#add-alert-condition');
    assert.equal(addBtn.disabled, true);
    assert.match(addBtn.textContent, /已达 10 条上限/);
  } finally { p.close(); }
});

test('history: alert history renders triggered events below observation and supports filtering', async () => {
  const customStatus = {
    running: true,
    dry_run: false,
    last_tick: '2026-11-09T06:07:07Z',
    last_results: [],
    watch_quotes: [],
    recent_events: [
      {
        event_id: 'evt_eth_1',
        market: 'binance',
        symbol: 'ETHUSDT',
        direction: 'down',
        window: '1h0m0s',
        threshold_percent: 5,
        change_percent: -5.59,
        price: 2102.02,
        anchor_price: 2226.53,
        quote_time: '2026-11-09T06:07:07Z',
        created_at: '2026-11-09T06:07:07Z',
        webhook_id: 'default'
      },
      {
        event_id: 'evt_ivv_1',
        market: 'alpaca',
        symbol: 'IVV',
        direction: 'up',
        window: '4h0m0s',
        threshold_percent: 5,
        change_percent: 5.03,
        price: 739.91,
        anchor_price: 704.485,
        quote_time: '2026-11-06T10:44:25Z',
        created_at: '2026-11-06T10:44:25Z',
        webhook_id: 'phone-2'
      }
    ]
  };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') return { status: 200, body: customStatus };
  }, templateSettings());
  try {
    await loaded(p);
    // Alert history section is present in monitor panel below watch table
    assert.ok(p.document.querySelector('#alert-history-section'));
    const details = p.document.querySelector('#alert-history-details');
    assert.ok(details, 'alert-history-details must exist');
    assert.equal(details.open, false, 'alert history must be collapsed by default');
    assert.equal(p.document.querySelector('#alert-history-toggle-hint').textContent, '点击展开');

    // Clicking summary expands the details
    p.document.querySelector('#alert-history-details summary').click();
    await new Promise(resolve => setTimeout(resolve, 20));
    assert.equal(details.open, true, 'clicking summary must expand alert history');
    assert.equal(p.document.querySelector('#alert-history-toggle-hint').textContent, '点击收起');

    assert.equal(p.document.querySelector('#alert-history-empty').hidden, true);

    const cards = p.document.querySelectorAll('#alert-history-list .history-card');
    assert.equal(cards.length, 2);

    // Card 1: ETHUSDT (down)
    const cardEth = cards[0];
    assert.match(cardEth.querySelector('.history-symbol').textContent, /ETHUSDT/);
    assert.match(cardEth.querySelector('.pill-move').textContent, /下跌 5.59%/);
    assert.match(cardEth.querySelector('.history-reason').textContent, /滚动窗口 1小时/);
    assert.match(cardEth.querySelector('.history-reason').textContent, /达到 ≥ 5%/);
    assert.match(cardEth.querySelector('.history-prices').textContent, /2,102.02 USDT/);
    assert.match(cardEth.querySelector('.history-prices').textContent, /2,226.53 USDT/);

    // Card 2: IVV (up)
    const cardIvv = cards[1];
    assert.match(cardIvv.querySelector('.history-symbol').textContent, /IVV/);
    assert.match(cardIvv.querySelector('.pill-move').textContent, /上涨 5.03%/);
    assert.match(cardIvv.querySelector('.history-reason').textContent, /滚动窗口 4小时/);

    // Filter: switch to "数字货币"
    p.document.querySelector('[data-history-filter="binance"]').click();
    assert.equal(p.document.querySelectorAll('#alert-history-list .history-card').length, 1);
    assert.match(p.document.querySelector('#alert-history-list .history-card .history-symbol').textContent, /ETHUSDT/);

    // Filter: switch to "美股"
    p.document.querySelector('[data-history-filter="alpaca"]').click();
    assert.equal(p.document.querySelectorAll('#alert-history-list .history-card').length, 1);
    assert.match(p.document.querySelector('#alert-history-list .history-card .history-symbol').textContent, /IVV/);

    // Filter: switch back to "全部"
    p.document.querySelector('[data-history-filter="all"]').click();
    assert.equal(p.document.querySelectorAll('#alert-history-list .history-card').length, 2);

    // Clicking summary again collapses the details back
    p.document.querySelector('#alert-history-details summary').click();
    await new Promise(resolve => setTimeout(resolve, 20));
    assert.equal(details.open, false, 'clicking summary again must collapse alert history');
    assert.equal(p.document.querySelector('#alert-history-toggle-hint').textContent, '点击展开');
  } finally { p.close(); }
});

test('extreme: crypto rankings separate spot and futures and retain market-scoped settings', async () => {
  const savedConfigs = [];
  let stored = { ...templateSettings(), extreme: { enabled: true, notify_wechat: true, threshold_5m: 20, threshold_1h: 25, threshold_4h: 50, threshold_24h: 80, webhook_id: 'default', cooldown: 14400000000000 } };
  const customStatus = {
    running: true,
    dry_run: false,
    last_tick: '2026-11-13T14:00:00Z',
    last_results: [],
    watch_quotes: [],
    recent_events: [],
    extreme_status: {
      enabled: true,
      last_updated: '2026-11-13T14:00:00Z',
      spot_count: 518,
      futures_count: 380,
      config: {
        enabled: true,
        threshold_5m: 10,
        threshold_1h: 20,
        threshold_4h: 30,
        threshold_24h: 50,
        webhook_id: 'default'
      },
      futures_gainers: {
        '24h': [
          { symbol: 'DOGEUSDT', market: 'binance_futures', price: 0.20, change: 85.5, has_24h: true, change_24h: 85.5, volume_24h: 90000000 }
        ]
      },
      futures_losers: {},
      spot_gainers: {
        '5m': [
          { symbol: 'BTCUSDT', market: 'binance', price: 69500, change: 12.3, has_5m: true, change_5m: 12.3, volume_24h: 150000000 }
        ]
      },
      spot_losers: {
        '24h': [
          { symbol: 'SOLUSDT', market: 'binance', price: 78.5, change: -45.2, has_24h: true, change_24h: -45.2, volume_24h: 50000000 }
        ],
        '5m': [
          { symbol: 'ETHUSDT', market: 'binance', price: 1950, change: -10.5, has_5m: true, change_5m: -10.5, volume_24h: 80000000 }
        ]
      }
    }
  };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') return { status: 200, body: customStatus };
    if (call.url === '/api/extreme-settings' && call.method === 'POST') {
      const saved = JSON.parse(call.body);
      savedConfigs.push(saved);
      const { revision, market, section, ...extreme } = saved;
      stored = { ...stored, revision: `rev-extreme-${savedConfigs.length}`, extreme: { ...stored.extreme, ...extreme } };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);

    // Switch to "极端监控" tab
    const tabBtn = p.document.querySelector('#tab-extreme');
    assert.ok(tabBtn, 'tab-extreme must exist');
    tabBtn.click();

    assert.equal(p.document.querySelector('#extreme-panel').hidden, false);
    assert.equal(p.document.querySelector('.page-heading h1').textContent, '极端监控');
    assert.equal(p.document.querySelector('#market-switch').hidden, true);

    // Verify market counts badge
    assert.match(p.document.querySelector('#extreme-market-counts').textContent, /518 现货 \+ 380 合约/);

    // Each crypto market uses its dedicated board; do not synthesize one from legacy rows.
    assert.equal(p.document.querySelectorAll('#extreme-gainers-list .rank-item').length, 0);
    const loserItems = p.document.querySelectorAll('#extreme-losers-list .rank-item');
    assert.equal(loserItems.length, 1);
    assert.match(loserItems[0].querySelector('.rank-symbol').textContent, /SOLUSDT/);
    assert.match(loserItems[0].querySelector('.rank-tag').textContent, /现货/);
    assert.match(loserItems[0].querySelector('.rank-pill').textContent, /-45\.20%/);
    p.document.querySelector('[data-extreme-crypto="binance_futures"]').click();
    const gainerItems = p.document.querySelectorAll('#extreme-gainers-list .rank-item');
    assert.equal(gainerItems.length, 1);
    assert.match(gainerItems[0].querySelector('.rank-symbol').textContent, /DOGEUSDT/);
    assert.match(gainerItems[0].querySelector('.rank-tag').textContent, /合约/);
    assert.match(gainerItems[0].querySelector('.rank-pill').textContent, /\+85\.50%/);
    p.document.querySelector('[data-extreme-crypto="binance"]').click();

    // Switch window to 5m
    p.document.querySelector('[data-extreme-window="5m"]').click();
    const gainer5m = p.document.querySelectorAll('#extreme-gainers-list .rank-item');
    assert.equal(gainer5m.length, 1);
    assert.match(gainer5m[0].querySelector('.rank-symbol').textContent, /BTCUSDT/);
    assert.match(gainer5m[0].querySelector('.rank-pill').textContent, /\+12\.30%/);

    // Modify configuration and toggle to OFF
    p.document.querySelector('#extreme-threshold-toggle').click();
    for (const [window, value] of [['5m', '15'], ['1h', '25'], ['4h', '35'], ['24h', '55']]) {
      const input = p.document.querySelector('#extreme-thresh-' + window);
      input.value = value;
      input.dispatchEvent(new p.window.Event('input', { bubbles: true }));
    }
    p.document.querySelector('#extreme-notifications-toggle').click();
    p.document.querySelector('#extreme-toggle-btn-off').click();
    assert.equal(p.document.querySelector('#extreme-toggle-btn-off').classList.contains('active'), true);
    assert.match(p.document.querySelector('#extreme-status-badge').textContent, /已保存.*开启/);
    assert.match(p.document.querySelector('#extreme-status-desc').textContent, /未保存.*静音/);

    p.document.querySelector('#save-extreme-btn').click();

    await new Promise(resolve => setTimeout(resolve, 50));
    assert.deepEqual(savedConfigs[0], { revision: 'rev-1', market: 'binance', section: 'notifications', notify_wechat: false });
    assert.equal(stored.extreme.threshold_5m, 20);
    assert.equal(p.document.querySelector('#extreme-message').hidden, false);
    assert.match(p.document.querySelector('#extreme-message').textContent, /已保存/);
    p.document.querySelector('#save-extreme-thresholds').click();
    await new Promise(resolve => setTimeout(resolve, 50));
    assert.deepEqual(savedConfigs[1], { revision: 'rev-extreme-1', market: 'binance', section: 'thresholds', threshold_5m: 15, threshold_1h: 25, threshold_4h: 35, threshold_24h: 55 });
    assert.match(p.document.querySelector('#extreme-threshold-message').textContent, /已保存/);
  } finally { p.close(); }
});

test('alerts: clear symbol alert removes alert while keeping symbol in watchlist', async () => {
  let stored = templateSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'cleared-qqq', alerts: stored.alerts.filter(a => a.symbol !== body.symbol) };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); showStocks(p);
    // Table row no longer carries redundant clear-alert button:
    assert.equal(p.document.querySelector('[data-clear-alert-symbol="QQQ"]'), null);
    // User clears alert via dialog delete button:
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    let confirmed = false;
    p.window.confirm = () => { confirmed = true; return true; };
    const clearBtn = p.document.querySelector('#clear-symbol-alerts');
    assert.ok(clearBtn);
    clearBtn.click();
    await waitFor(() => confirmed);
    await waitFor(() => p.document.querySelector('#alert-dialog').hidden === true);
    await waitFor(() => p.document.querySelector('[data-alert-symbol="QQQ"]').textContent.includes('未配置'));
    assert.ok(p.document.querySelector('tbody [data-symbol="QQQ"]'));
  } finally { p.close(); }
});

test('alerts: clear symbol alert inside modal removes alert and closes dialog', async () => {
  let stored = templateSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'modal-cleared', alerts: stored.alerts.filter(a => a.symbol !== body.symbol) };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); showStocks(p);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    assert.equal(p.document.querySelector('#alert-dialog').hidden, false);
    const clearBtn = p.document.querySelector('#clear-symbol-alerts');
    assert.equal(clearBtn.hidden, false);
    p.window.confirm = () => true;
    clearBtn.click();
    await waitFor(() => p.document.querySelector('#alert-dialog').hidden === true);
    await waitFor(() => p.document.querySelector('[data-alert-symbol="QQQ"]').textContent.includes('未配置'));
    assert.ok(p.document.querySelector('tbody [data-symbol="QQQ"]'));
  } finally { p.close(); }
});

test('alerts: conditions render as compact cards with real-time summary pills and toggleable settings', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p); showStocks(p);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    const cards = p.document.querySelectorAll('#alert-conditions .condition-card');
    assert.equal(cards.length, 2);
    assert.match(cards[0].querySelector('[data-role="pill-window"]').textContent, /回看 1小时/);
    assert.match(cards[0].querySelector('[data-role="pill-move"]').textContent, /双向 ≥ 5%/);
    assert.match(cards[0].querySelector('[data-role="pill-target"]').textContent, /目标: 备用通知/);
    assert.equal(cards[0].querySelector('[data-role="strategy-editor"]').hidden, true);

    const toggleBtn = cards[0].querySelector('[data-action="toggle-edit"]');
    assert.equal(toggleBtn.textContent, '设置');
    toggleBtn.click();
    assert.equal(cards[0].querySelector('[data-role="strategy-editor"]').hidden, false);
    assert.equal(toggleBtn.textContent, '收起');

    setInput(p, '#alert-conditions .condition-card:first-child [data-field="threshold_percent"]', '9.2');
    assert.match(cards[0].querySelector('[data-role="pill-move"]').textContent, /双向 ≥ 9.2%/);

    const collapseBtn = cards[0].querySelector('[data-action="collapse-edit"]');
    collapseBtn.click();
    assert.equal(cards[0].querySelector('[data-role="strategy-editor"]').hidden, true);
    assert.equal(toggleBtn.textContent, '设置');

    const footer = p.document.querySelector('#alert-dialog .modal-footer');
    assert.ok(footer);
    assert.ok(footer.querySelector('#save-symbol-alerts'));
    assert.ok(footer.querySelector('#clear-symbol-alerts'));

    cards[0].querySelector('[data-action="remove-strategy"]').click();
    const remaining = p.document.querySelectorAll('#alert-conditions .condition-card');
    assert.equal(remaining.length, 1);
    assert.equal(remaining[0].querySelector('[data-role="strategy-title"]').textContent, '条件 1');
  } finally { p.close(); }
});

test('watch: remove watch symbol drops symbol and its alert from observation', async () => {
  let stored = templateSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/watchlist') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'removed-watch', markets: { ...stored.markets, [body.market]: { ...stored.markets[body.market], symbols: body.symbols } }, alerts: stored.alerts.filter(a => body.symbols.includes(a.symbol)) };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); showStocks(p);
    p.document.querySelector('#watch-table [data-remove-symbol="QQQ"]').click();
    await waitFor(() => !p.document.querySelector('tbody [data-symbol="QQQ"]'));
    assert.equal(stored.markets.alpaca.symbols.includes('QQQ'), false);
  } finally { p.close(); }
});

test('endpoints: connection cards display readable Apple-style summary with expandable edit', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="connections"]').click();
    const cards = p.document.querySelectorAll('.endpoint-card');
    assert.equal(cards.length, 2);
    assert.ok(cards[0].querySelector('.endpoint-card-summary'));
    assert.equal(cards[0].querySelector('.endpoint-name-text').textContent, '原有通知');
    assert.match(cards[0].querySelector('.endpoint-card-meta').textContent, /HTTPS Webhook/);
    assert.match(cards[0].querySelector('.endpoint-card-meta').textContent, /安全地址已保存/);
    assert.equal(cards[0].querySelector('.endpoint-card-editor').hidden, true);
    cards[0].querySelector('[data-edit-endpoint]').click();
    assert.equal(cards[0].querySelector('.endpoint-card-editor').hidden, false);
    assert.equal(cards[0].querySelector('[data-endpoint-field="name"]').value, '原有通知');
    await waitFor(() => !p.document.querySelector('#binance-catalog-refresh').disabled);
  } finally { p.close(); }
});

test('endpoints: adding connection card opens editor and saving updates summary', async () => {
  let stored = templateSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') {
      const body = JSON.parse(call.body);
      const old = new Map(stored.webhooks.map(w => [w.id, w]));
      stored = {
        ...stored,
        revision: 'endpoints-saved',
        webhooks: body.webhooks.map(w => ({
          id: w.id,
          name: w.name,
          configured: Boolean(w.url || old.get(w.id)?.configured),
          headers_configured: Boolean(w.headers ? Object.keys(w.headers).length : old.get(w.id)?.headers_configured)
        }))
      };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="connections"]').click();
    p.document.querySelector('#add-endpoint').click();
    const cards = p.document.querySelectorAll('.endpoint-card');
    assert.equal(cards.length, 3);
    const newCard = cards[2];
    assert.equal(newCard.querySelector('.endpoint-card-editor').hidden, false);
    setInput(p, '.endpoint-card:nth-child(3) [data-endpoint-field="name"]', '飞书群通知');
    setInput(p, '.endpoint-card:nth-child(3) [data-endpoint-field="url"]', 'https://open.feishu.cn/hook/test');
    p.document.querySelector('#save-endpoints').click();
    await waitFor(() => /已保存|保存成功/.test(p.document.querySelector('#endpoints-message').textContent));
    assert.equal(newCard.querySelector('.endpoint-card-editor').hidden, true);
    assert.equal(newCard.querySelector('.endpoint-name-text').textContent, '飞书群通知');
  } finally { p.close(); }
});

test('v060 stock source identifies real public stocks and hides all broker credentials', async () => {
  const p = await authenticatedPage(() => undefined, stocksSettings());
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.equal(p.document.querySelector('[data-market-switch="alpaca"]').textContent, '币安美股（股票）');
    assert.match(p.document.querySelector('#equity-source-badge').textContent, /币安.*股票.*USD/);
    assert.match(p.document.querySelector('#market-source-hint').textContent, /股票公开流.*买卖报价中间价.*非永续.*非 bStocks/);
    assert.match(p.document.querySelector('#stock-history-note').textContent, /从现在.*积累.*1h.*1d.*7d.*不.*回补/);
    p.document.querySelector('[data-tab="connections"]').click();
    assert.equal(p.document.querySelector('#alpaca-credentials').hidden, true);
    assert.equal(p.document.querySelector('#alpaca-key').disabled, true);
    assert.equal(p.document.querySelector('#alpaca-secret').disabled, true);
    assert.equal(p.document.querySelector('#equity-connection-hint').hidden, false);
    assert.match(p.document.querySelector('#equity-connection-hint').textContent, /股票公开.*无需.*API.*密钥/);
    await waitFor(() => !p.document.querySelector('#binance-catalog-refresh').disabled);
    assert.equal(p.document.querySelectorAll('[name="equity_source"]').length, 0);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});

test('v060 stock midpoint shows USD BBO session and actual quote time without invented trade labels', async () => {
  for (const [phase, label] of [['ON','隔夜'],['PRE','盘前'],['O','盘中'],['POST','盘后'],['C','休市'],['','未知']]) {
    const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
    const quote = { market: 'alpaca', symbol: 'QQQ', status: 'watching', price: 543.21, bid: 543.2, ask: 543.22, phase, trading_status: 'normal', quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
    const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [quote], last_results: [{ ...quote, status: 'warming_up', window: '1h' }] } } : undefined, initial);
    try {
      await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
      await waitFor(() => /543.21/.test(p.document.querySelector('#watch-table').textContent));
      const cell = p.document.querySelector('td[data-column="price"]');
      assert.match(p.document.querySelector('#watch-table thead').textContent, /参考价（USD）/);
      assert.match(cell.textContent, /543.21 USD/); assert.match(cell.textContent, /买价.*543.2.*卖价.*543.22/);
      assert.match(cell.textContent, new RegExp('市场阶段：' + label));
      assert.match(cell.textContent, /交易状态：normal/);
      assert.match(cell.textContent, /binance-stock-midpoint/);
      assert.ok(cell.textContent.includes('2026-01-02 23:30:00 北京时间'));
      const result = p.document.querySelector('.result-card');
      assert.match(result.textContent, /买卖报价中间价.*543.21 USD/);
      assert.match(result.textContent, /买价.*543.2 USD.*卖价.*543.22 USD/);
      assert.doesNotMatch(result.textContent, /成交时间|USDT/);
      assert.match(result.textContent, new RegExp('市场阶段' + label));
    } finally { p.close(); }
  }
});

test('v060 stocks warming windows show required history and never fake change percentages', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: ['1h','1d','7d'].map((window, index) => ({ ...realStrategy(), id: 's' + index, window, webhook_id: 'default' })) }];
  const quote = { market: 'alpaca', symbol: 'QQQ', price: 543.21, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ ...quote, status: 'watching' }], last_results: ['1h','1d','7d'].map(window => ({ ...quote, window, status: 'warming_up', change_percent: 0, detail: 'historical reference unavailable' })) } } : undefined, initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    await waitFor(() => p.document.querySelectorAll('.result-card').length === 3);
    assert.match(p.document.querySelector('.row-status').textContent, /积累股票历史（需 1 小时）.*积累股票历史（需 1 天）.*积累股票历史（需 7 天）/);
    for (const cell of p.document.querySelectorAll('td[data-column="change"]')) { assert.equal(cell.textContent, '—'); assert.match(cell.title, /积累股票历史/); }
    for (const card of p.document.querySelectorAll('.result-card')) {
      assert.match(card.querySelector('.badge').textContent, /积累股票历史（需/);
      const change = [...card.querySelectorAll('.result-values > div')].find(pair => pair.querySelector('dt').textContent === '窗口涨跌幅');
      assert.equal(change.querySelector('dd').textContent, '—'); assert.doesNotMatch(card.textContent, /等待历史参考价|0%/);
    }
  } finally { p.close(); }
});

test('v060 stocks closed halted disconnected and stale remain explicit with retained quote and warning badges', async () => {
  for (const [kind, label] of [['market_closed','市场休市'],['market_halted','市场停牌或暂停'],['disconnected','行情连接已断开'],['stale','行情过期或无效']]) {
    const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
    initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
    const quote = { market: 'alpaca', symbol: 'QQQ', status: kind, price: 543.21, bid: 543.2, ask: 543.22, phase: kind === 'market_closed' ? 'C' : 'O', quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
    const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [quote], last_results: [{ ...quote, window: '1h' }] } } : undefined, initial);
    try {
      await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
      await waitFor(() => p.document.querySelector('.result-card'));
      assert.match(p.document.querySelector('.row-status').textContent, new RegExp(label));
      assert.ok(p.document.querySelector('.row-status').classList.contains('degraded'));
      assert.match(p.document.querySelector('.result-card .badge').textContent, new RegExp(label));
      assert.match(p.document.querySelector('.result-card .badge').className, /warning/);
      assert.match(p.document.querySelector('td[data-column="price"]').textContent, /543.21 USD.*报价时间/);
      assert.match(p.document.querySelector('td[data-column="price"]').textContent, /保留报价.*不可评估/);
      assert.equal(p.document.querySelector('td[data-column="change"]').textContent, '—');
      assert.doesNotMatch(p.document.querySelector('.row-status').textContent, /已观察|正在观察|等待历史/);
    } finally { p.close(); }
  }
});

test('v060 stock no-key modal saves after readback and runtime ignores hidden broker drafts', async () => {
  let stored = stocksSettings(); stored.markets.alpaca.symbols = ['QQQ','AAPL'];
  let resolveRead; let alertPending = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'stock-alert', alerts: [{ market: body.market, symbol: body.symbol, strategies: body.strategies }] }; alertPending = true; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'stock-runtime' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') {
      if (alertPending) return new Promise(resolve => { resolveRead = () => { alertPending = false; resolve({ status: 200, body: stored }); }; });
      return { status: 200, body: stored };
    }
  }, stored);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    setInput(p, '#alpaca-key', 'HIDDEN-UNPAIRED'); assert.equal(p.document.querySelector('.save-bar').hidden, true, 'hidden credentials are not drafts');
    setInput(p, '[data-endpoint-field="url"]', 'https://fixture.test/unsaved?SECRET');
    p.document.querySelector('[data-alert-symbol="QQQ"]').click(); p.document.querySelector('#add-alert-condition').click();
    setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click();
    await waitFor(() => resolveRead); assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /unconfigured/);
    resolveRead(); await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    assert.doesNotMatch(p.document.querySelector('#alert-message').textContent, /Alpaca|需要.*凭据/);
    assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /\bconfigured\b/);
    assert.match(p.document.querySelector('[data-alert-symbol="AAPL"]').className, /unconfigured/);
    p.document.querySelector('#close-alert-dialog').click(); setInput(p, '#poll-interval', '45s'); submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent));
    const body = JSON.parse(posts(p)[0].body);
    for (const key of ['alpaca_key','alpaca_secret','equity_source','webhooks','alerts']) assert.equal(Object.hasOwn(body, key), false);
    assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value, 'https://fixture.test/unsaved?SECRET');
    assert.equal(webhookPosts(p).length, 0); assert.equal(p.window.location.href, 'https://monitor.test/');
  } finally { p.close(); }
});

test('v060 stock inputs preserve class punctuation and saved suffix identities but accept explicit slash aliases', async () => {
  let stored = stocksSettings(); stored.markets.alpaca.symbols = ['QQQUSDT','USDT','BRK.B','BRK-B'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'stock-identities' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.equal(p.document.querySelector('.save-bar').hidden, true);
    setInput(p, '#poll-interval', '45s'); submit(p); await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent));
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets.alpaca.symbols, ['QQQUSDT','USDT','BRK.B','BRK-B']);
    setInput(p, '#alpaca-batch-input', 'ｑｑｑ ／ ｕｓｄｔ; aapl; BRK.B; brk-b; ZUSDT'); p.document.querySelector('#alpaca-batch-add').click();
    assert.equal(p.document.querySelector('#alpaca-symbols').value, 'QQQUSDT\nUSDT\nBRK.B\nBRK-B\nQQQ\nAAPL\nZUSDT');
    assert.match(p.document.querySelector('#alpaca-symbols-hint').textContent, /QQQ\/USDT.*不.*剥/);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v060 stock result-only prices retain actual quote time and missing session or BBO stay unknown', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const quote = { market: 'alpaca', symbol: 'QQQ', status: 'warming_up', window: '1h', price: 543.21, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [quote] } } : undefined, initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    await waitFor(() => p.document.querySelector('.result-card'));
    const cell = p.document.querySelector('td[data-column="price"]');
    assert.ok(cell.textContent.includes('2026-01-02 23:30:00 北京时间'));
    assert.match(cell.textContent, /买价：—.*卖价：—.*市场阶段：未知.*交易状态：未知/);
    assert.doesNotMatch(cell.textContent, /盘中|正常|0 USD/);
    assert.equal(p.document.querySelector('td[data-column="change"]').textContent, '—');
  } finally { p.close(); }
});

test('v060 all four save paths fail closed on source changes and retain unrelated drafts', async () => {
  for (const action of ['watch','runtime','alerts','endpoints']) {
    let stored = stocksSettings(); stored.markets.alpaca.symbols = ['QQQ'];
    const p = await authenticatedPage(call => {
      if (call.method === 'POST' && ['/api/watchlist','/api/settings','/api/symbol-alerts','/api/webhooks'].includes(call.url)) {
        const body = JSON.parse(call.body); stored = { ...stored, revision: 'stock-wrong-source', equity_source: 'binance_futures' };
        if (action === 'watch') stored.markets = { ...stored.markets, alpaca: { ...stored.markets.alpaca, symbols: body.symbols } };
        if (action === 'runtime') stored = { ...stored, ...body, revision: 'stock-wrong-source', equity_source: 'binance_futures' };
        if (action === 'alerts') stored.alerts = [{ market: body.market, symbol: body.symbol, strategies: body.strategies }];
        if (action === 'endpoints') stored.webhooks = body.webhooks.map(target => ({ ...target, configured: true, headers_configured: true }));
        return { status: 200, body: { revision: stored.revision } };
      }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
      setInput(p, '[data-endpoint-field="url"]', 'https://fixture.test/stock-draft');
      let selector;
      if (action === 'watch') { setInput(p, '#alpaca-add-symbol', 'AAPL'); p.document.querySelector('#alpaca-add-button').click(); selector = '#alpaca-symbol-message'; }
      if (action === 'runtime') { setInput(p, '#poll-interval', '45s'); submit(p); selector = '#save-message'; }
      if (action === 'alerts') { p.document.querySelector('[data-alert-symbol="QQQ"]').click(); p.document.querySelector('#add-alert-condition').click(); setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click(); selector = '#alert-message'; }
      if (action === 'endpoints') { setInput(p, '[data-endpoint-field="name"]', '股票通知'); p.document.querySelector('#save-endpoints').click(); selector = '#endpoints-message'; }
      await waitFor(() => /未能核对|冲突/.test(p.document.querySelector(selector).textContent));
      assert.equal(p.document.querySelector('[data-market-switch="alpaca"]').textContent, '币安美股（股票）');
      assert.equal(p.document.querySelector('#alpaca-credentials').hidden, true);
      assert.equal(p.document.querySelector('#save-button').disabled, true);
      if (action !== 'endpoints') assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value, 'https://fixture.test/stock-draft');
      if (action === 'alerts') assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /unconfigured/);
      if (action === 'watch') assert.equal(p.document.querySelector('#alpaca-add-symbol').value, 'AAPL');
      assert.equal(p.calls.filter(call => call.method === 'POST').length, 1); assert.equal(webhookPosts(p).length, 0);
    } finally { p.close(); }
  }
});

test('v060 stock invalid references and BBO never render zero while a validated flat window remains zero', async () => {
  for (const valid of [false, true]) {
    const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
    initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
    const quote = { market: 'alpaca', symbol: 'QQQ', status: valid ? 'observed' : 'warming_up', window: '1h', price: 543.21, anchor_price: valid ? 543.21 : 0, bid: 0, ask: -1, feed: 'binance-stock-midpoint' };
    const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [quote] } } : undefined, initial);
    try {
      await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click(); await waitFor(() => p.document.querySelector('.result-card'));
      const values = Object.fromEntries([...p.document.querySelectorAll('.result-values > div')].map(pair => [pair.querySelector('dt').textContent, pair.querySelector('dd').textContent]));
      assert.equal(values['参考价格'], valid ? '543.21 USD' : '—');
      assert.equal(values['买价'], '—'); assert.equal(values['卖价'], '—');
      assert.equal(values['窗口涨跌幅'], valid ? '0%' : '—');
      assert.equal(p.document.querySelector('td[data-column="change"]').textContent, valid ? '0%' : '—');
    } finally { p.close(); }
  }
});

test('v051 futures source labels actual USDT equity perpetuals and hides the entire Alpaca credential block', async () => {
  const initial = futuresSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ market: 'alpaca', symbol: 'QQQ', status: 'watching', price: 543.21, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-equity-perp-last' }] } } : undefined, initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.equal(p.document.querySelector('[data-market-switch="alpaca"]').textContent, '币安美股永续');
    assert.match(p.document.querySelector('#equity-source-badge').textContent, /币安.*USDT.*永续/);
    assert.match(p.document.querySelector('#market-source-hint').textContent, /实际成交.*非.*现货/);
    await waitFor(() => /543.21/.test(p.document.querySelector('#watch-table').textContent));
    assert.match(p.document.querySelector('td[data-column="price"]').textContent, /543.21 USDT/);
    assert.match(p.document.querySelector('#watch-table thead').textContent, /USDT/);
    assert.doesNotMatch(p.document.querySelector('.row-status').textContent, /Alpaca|凭据|可能延迟/);
    p.document.querySelector('[data-tab="connections"]').click();
    const block = p.document.querySelector('#alpaca-credentials'); assert.ok(block); assert.equal(block.hidden, true);
    assert.ok(p.document.querySelector('#alpaca-key').disabled); assert.ok(p.document.querySelector('#alpaca-secret').disabled);
    assert.equal(p.document.querySelector('#equity-connection-hint').hidden, false);
    assert.match(p.document.querySelector('#equity-connection-hint').textContent, /币安公开接口.*无需.*密钥/);
    await waitFor(() => !p.document.querySelector('#binance-catalog-refresh').disabled);
    assert.equal(p.document.querySelectorAll('[name="equity_source"], select#equity-source').length, 0);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});

test('v051 futures aliases use plain stock keys in quick batch and full-list inputs without changing crypto or legacy class symbols', async () => {
  let stored = futuresSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'aliases-saved' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/watchlist') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'alias-watch', markets: { ...stored.markets, [body.market]: { ...stored.markets[body.market], symbols: body.symbols } } }; return { status: 200, body: { revision: stored.revision } }; }
  }, stored);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.match(p.document.querySelector('#alpaca-add-symbol').placeholder, /QQQUSDT/);
    setInput(p, '#alpaca-add-symbol', 'ｑｑｑ／ｕｓｄｔ'); p.document.querySelector('#alpaca-add-button').click();
    await waitFor(() => /已保存并核对/.test(p.document.querySelector('#alpaca-symbol-message').textContent));
    assert.deepEqual(JSON.parse(watchPosts(p)[0].body).symbols, ['QQQ']);
    for (const alias of ['qqq','QQQUSDT','qqq/usdt','QQQ USDT','QQQ-USDT','ＱＱＱ　ＵＳＤＴ']) { setInput(p, '#alpaca-add-symbol', alias); p.document.querySelector('#alpaca-add-button').click(); }
    assert.equal(watchPosts(p).length, 1, 'duplicate aliases never write again');
    setInput(p, '#alpaca-batch-input', 'qqq/usdt;ＡＡＰＬ－ＵＳＤＴ\nTSLA USDT, NVDAUSDT'); p.document.querySelector('#alpaca-batch-add').click();
    assert.equal(p.document.querySelector('#alpaca-symbols').value, 'QQQ\nAAPL\nTSLA\nNVDA');
    setInput(p, '#alpaca-symbols', 'qqq qqqUSDT, QQQ / USDT; AAPL USDT\nTSLA-USDT');
    setInput(p, '#binance-symbols', 'QQQUSDT, btc/usdt'); submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent));
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets.alpaca.symbols, ['QQQ','AAPL','TSLA']);
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets.binance.symbols, ['QQQUSDT','BTCUSDT']);
    assert.equal(Object.hasOwn(JSON.parse(posts(p)[0].body), 'equity_source'), false);
  } finally { p.close(); }
});

test('v051 futures no-key alerts retain verified red-green per-symbol flow and ignore hidden credential drafts', async () => {
  let stored = futuresSettings(); stored.markets.alpaca.symbols = ['QQQ','AAPL'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'futures-alert', alerts: [{ market: body.market, symbol: body.symbol, strategies: body.strategies }] }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'futures-runtime' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /unconfigured/);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click(); p.document.querySelector('#add-alert-condition').click();
    setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    assert.doesNotMatch(p.document.querySelector('#alert-message').textContent, /Alpaca|凭据|公开参考/);
    assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /\bconfigured\b/);
    assert.match(p.document.querySelector('[data-alert-symbol="AAPL"]').className, /unconfigured/);
    p.document.querySelector('#close-alert-dialog').click(); assert.equal(p.document.activeElement.dataset.alertSymbol, 'QQQ');
    setInput(p, '#alpaca-key', 'HIDDEN-UNPAIRED'); setInput(p, '#poll-interval', '45s'); submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent));
    const body = JSON.parse(posts(p)[0].body);
    assert.equal(Object.hasOwn(body, 'alpaca_key'), false); assert.equal(Object.hasOwn(body, 'alpaca_secret'), false); assert.equal(Object.hasOwn(body, 'equity_source'), false);
    assert.equal(p.calls.filter(call => call.url === '/api/symbol-alerts').length, 1); assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v051 every save rejects a changed equity source even with matching revision and values', async () => {
  for (const action of ['watch','runtime','alerts','endpoints']) {
    let stored = futuresSettings(); stored.markets.alpaca.symbols = ['QQQ']; let wrote = false;
    const p = await authenticatedPage(call => {
      if (call.method === 'POST' && ['/api/watchlist','/api/settings','/api/symbol-alerts','/api/webhooks'].includes(call.url)) {
        const body = JSON.parse(call.body); wrote = true; stored = { ...stored, revision: 'wrong-source', equity_source: 'alpaca' };
        if (action === 'watch') stored.markets = { ...stored.markets, alpaca: { ...stored.markets.alpaca, symbols: body.symbols } };
        if (action === 'runtime') stored = { ...stored, ...body, revision: 'wrong-source', equity_source: 'alpaca' };
        if (action === 'alerts') stored.alerts = [{ market: body.market, symbol: body.symbol, strategies: body.strategies }];
        if (action === 'endpoints') stored.webhooks = body.webhooks.map(target => ({ ...target, configured: true, headers_configured: true }));
        return { status: 200, body: { revision: stored.revision } };
      }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
      let selector;
      if (action === 'watch') { setInput(p, '#alpaca-add-symbol', 'AAPL'); p.document.querySelector('#alpaca-add-button').click(); selector = '#alpaca-symbol-message'; }
      if (action === 'runtime') { setInput(p, '#poll-interval', '45s'); submit(p); selector = '#save-message'; }
      if (action === 'alerts') { p.document.querySelector('[data-alert-symbol="QQQ"]').click(); p.document.querySelector('#add-alert-condition').click(); setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click(); selector = '#alert-message'; }
      if (action === 'endpoints') { setInput(p, '[data-endpoint-field="name"]', '改名'); p.document.querySelector('#save-endpoints').click(); selector = '#endpoints-message'; }
      await waitFor(() => wrote && /未能核对|冲突/.test(p.document.querySelector(selector).textContent), action + ' source mismatch');
      assert.match(p.document.querySelector('#equity-source-badge').textContent, /币安/);
      assert.equal(p.document.querySelector('#alpaca-credentials').hidden, true);
      assert.equal(p.document.querySelector('#save-button').disabled, true);
      if (action === 'watch') assert.equal(p.document.querySelectorAll('#watch-table tbody tr').length, 1);
      if (action === 'alerts') assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /unconfigured/);
      assert.equal(webhookPosts(p).length, 0);
    } finally { p.close(); }
  }
});

test('v051 saved suffixed identities are not silently migrated by loading or runtime saves', async () => {
  let stored = futuresSettings(); stored.markets.alpaca.symbols = ['QQQUSDT'];
  stored.alerts = [{ market: 'alpaca', symbol: 'QQQUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'identity-kept' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.equal(p.document.querySelector('.save-bar').hidden, true, 'loading is not a migration');
    assert.ok(p.document.querySelector('[data-alert-symbol="QQQUSDT"]'));
    setInput(p, '#poll-interval', '45s'); submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent));
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets.alpaca.symbols, ['QQQUSDT']);
    assert.ok(p.document.querySelector('[data-alert-symbol="QQQUSDT"]'));
  } finally { p.close(); }
});

test('v5 per-symbol alert dialog never navigates and verified save changes only its button', async () => {
  let stored = modernSettings(); stored.markets.binance.symbols = ['BTCUSDT', 'ETHUSDT'];
  let resolveRead; let wrote = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') {
      const body = JSON.parse(call.body); stored = { ...stored, revision: 'rev-alert', alerts: [{ market: body.market, symbol: body.symbol, strategies: body.strategies }] }; wrote = true;
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET' && wrote) return new Promise(resolve => { resolveRead = () => resolve({ status: 200, body: stored }); });
  }, stored);
  try {
    await loaded(p);
    const button = () => p.document.querySelector('[data-alert-symbol="BTCUSDT"]');
    assert.ok(button(), 'per-symbol alert action');
    assert.match(button().className, /unconfigured/);
    assert.equal(p.document.querySelector('[data-tab="strategies"]').hidden, false);
    assert.equal(p.document.querySelector('[data-tab="strategies"]').textContent, '警报模板');
    button().click();
    const dialog = p.document.querySelector('#alert-dialog');
    assert.equal(dialog.hidden, false); assert.equal(dialog.getAttribute('aria-modal'), 'true');
    assert.match(dialog.textContent, /BTCUSDT/);
    assert.equal(p.window.location.href, 'https://monitor.test/');
    p.document.querySelector('#add-alert-condition').click();
    const target = dialog.querySelector('[data-field="webhook_id"]');
    assert.match(target.textContent, /原有通知/);
    setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default');
    setInput(p, '#alert-dialog [data-field="threshold_percent"]', '８％');
    p.document.querySelector('#save-symbol-alerts').click();
    await waitFor(() => resolveRead);
    assert.match(button().className, /unconfigured/);
    assert.equal(p.calls.filter(call => call.url === '/api/symbol-alerts').length, 1);
    const call = p.calls.find(call => call.url === '/api/symbol-alerts');
    const body = JSON.parse(call.body);
    assert.equal(body.symbol, 'BTCUSDT'); assert.equal(body.market, 'binance');
    assert.equal(body.strategies[0].webhook_id, 'default'); assert.equal(body.strategies[0].threshold_percent, 8);
    assert.equal(call.headers['X-CSRF-Token'], 'memory-token');
    resolveRead();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    assert.match(button().className, /configured/); assert.doesNotMatch(button().className, /unconfigured/);
    assert.match(p.document.querySelector('[data-alert-symbol="ETHUSDT"]').className, /unconfigured/);
    p.document.querySelector('#close-alert-dialog').click();
    assert.equal(dialog.hidden, true); assert.equal(p.document.activeElement.dataset.alertSymbol, 'BTCUSDT');
    assert.equal(posts(p).length, 0); assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v5 named targets save write-only secrets independently and test exact saved target once', async () => {
  let stored = modernSettings();
  let result = null;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') {
      const body = JSON.parse(call.body);
      stored = { ...stored, revision: 'rev-targets', webhooks: body.webhooks.map(target => ({ id: target.id, name: target.name, configured: true, headers_configured: Boolean(target.headers || target.id === 'default') })) };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url.startsWith('/api/webhook/status?')) return { status: 200, body: { webhook_id: 'target-2', configured: true, dry_run: true, revision: stored.revision, cooldown_seconds: 0, last_test: result } };
    if (call.url === '/api/webhook/test') { const body = JSON.parse(call.body); result = { ...body, event_id: 'target-event', status: 'accepted', http_status: 202 }; return { status: 200, body: result }; }
  }, stored);
  try {
    await loaded(p);
    assert.equal(p.document.querySelectorAll('.endpoint-card').length, 1);
    assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value, '');
    setInput(p, '#poll-interval', '45s');
    Object.defineProperty(p.window.crypto, 'randomUUID', { value: () => 'target-2' });
    p.document.querySelector('[data-tab="connections"]').click();
    p.document.querySelector('#add-endpoint').click();
    const card = p.document.querySelector('[data-endpoint-id="target-2"]');
    setInput(p, '[data-endpoint-id="target-2"] [data-endpoint-field="name"]', '手机 备用');
    setInput(p, '[data-endpoint-id="target-2"] [data-endpoint-field="url"]', 'https://fixture.test/private?token=SECRET');
    setInput(p, '[data-endpoint-id="target-2"] [data-endpoint-field="headers"]', '{"X-Token":"SECRET"}');
    p.document.querySelector('#save-endpoints').click();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#endpoints-message').textContent));
    const call = p.calls.find(call => call.url === '/api/webhooks');
    assert.deepEqual(JSON.parse(call.body), { revision: 'rev-1', webhooks: [{ id: 'default', name: '原有通知' }, { id: 'target-2', name: '手机 备用', url: 'https://fixture.test/private?token=SECRET', headers: { 'X-Token': 'SECRET' } }] });
    assert.equal(p.document.querySelector('#poll-interval').value, '45s');
    assert.equal(card.querySelector('[data-endpoint-field="url"]').value, '');
    assert.equal(card.querySelector('[data-endpoint-field="headers"]').value, '');
    assert.doesNotMatch(card.textContent, /SECRET|fixture.test/);
    assert.equal(webhookPosts(p).length, 0);
    setInput(p, '#poll-interval', '30s');
    let confirms = 0; p.window.confirm = () => { confirms++; return true; };
    card.querySelector('[data-test-endpoint]').click();
    await waitFor(() => /通知服务已接受HTTP请求/.test(card.textContent));
    assert.equal(confirms, 1);
    assert.equal(webhookPosts(p).length, 1);
    assert.equal(JSON.parse(webhookPosts(p)[0].body).webhook_id, 'target-2');
    assert.ok(p.calls.some(call => call.url === '/api/webhook/status?webhook_id=target-2'));
    assert.match(card.textContent, /电话是否拨通请自行确认/);
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('v5 independent drafts survive observation, runtime save and guarded discard', async () => {
  let stored = modernSettings(); stored.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'runtime-saved' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/watchlist') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'watch-saved', markets: { ...stored.markets, [body.market]: { ...stored.markets[body.market], symbols: body.symbols } } }; return { status: 200, body: { revision: stored.revision } }; }
  }, stored);
  try {
    await loaded(p);
    setInput(p, '[data-endpoint-field="url"]', 'https://fixture.test/draft?SECRET');
    p.document.querySelector('[data-alert-symbol="BTCUSDT"]').click();
    p.document.querySelector('#add-alert-condition').click();
    setInput(p, '#alert-dialog [data-field="threshold_percent"]', '9.5');
    p.document.querySelector('#close-alert-dialog').click();
    let confirms = 0; p.window.confirm = () => { confirms++; return false; };
    p.document.querySelector('#reload-button').click();
    assert.equal(confirms, 1, 'independent drafts require discard confirmation');
    setInput(p, '#binance-add-symbol', 'ETHUSDT'); p.document.querySelector('#binance-add-button').click();
    await waitFor(() => /watch-saved/.test(p.document.querySelector('#revision-label').textContent));
    assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value, 'https://fixture.test/draft?SECRET');
    setInput(p, '#poll-interval', '45s'); submit(p);
    await waitFor(() => /runtime-saved/.test(p.document.querySelector('#revision-label').textContent));
    assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value, 'https://fixture.test/draft?SECRET');
    p.document.querySelector('[data-alert-symbol="BTCUSDT"]').click();
    assert.equal(p.document.querySelector('#alert-dialog [data-field="threshold_percent"]').value, '9.5');
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets.binance.strategies, []);
  } finally { p.close(); }
});

test('v5 watch removal verifies other alerts and drops only removed symbol configuration', async () => {
  let stored = modernSettings(); stored.markets.binance.symbols = ['BTCUSDT','ETHUSDT'];
  stored.alerts = stored.markets.binance.symbols.map(symbol => ({ market: 'binance', symbol, strategies: [{ ...realStrategy(), webhook_id: 'default' }] }));
  const p = await authenticatedPage(call => {
    if (call.url === '/api/watchlist') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'removed', markets: { ...stored.markets, binance: { symbols: body.symbols, strategies: [] } }, alerts: stored.alerts.filter(alert => body.symbols.includes(alert.symbol)) }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    let confirms = 0; p.window.confirm = () => { confirms++; return true; };
    p.document.querySelector('#watch-table [data-remove-symbol="BTCUSDT"]').click();
    await waitFor(() => p.document.querySelectorAll('#watch-table tbody tr').length === 1);
    assert.equal(confirms, 0);
    assert.equal(p.document.querySelector('[data-alert-symbol="ETHUSDT"]').textContent, '警报 · 已配置');
    assert.equal(posts(p).length, 0); assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v5 endpoint references block removal and malformed new targets never write', async () => {
  const initial = modernSettings(); initial.markets.binance.symbols = ['BTCUSDT']; initial.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(() => undefined, initial);
  try {
    await loaded(p);
    p.document.querySelector('[data-remove-endpoint]').click();
    assert.match(p.document.querySelector('#endpoints-message').textContent, /仍被警报引用/);
    assert.equal(p.document.querySelectorAll('.endpoint-card').length, 1);
    p.document.querySelector('#add-endpoint').click();
    const card = p.document.querySelectorAll('.endpoint-card')[1];
    const name = card.querySelector('[data-endpoint-field="name"]'); name.value = '新目标'; name.dispatchEvent(new p.window.Event('input',{ bubbles: true }));
    p.document.querySelector('#save-endpoints').click();
    assert.match(p.document.querySelector('#endpoints-message').textContent, /必须填写 HTTPS/);
    assert.equal(p.calls.filter(call => call.url === '/api/webhooks').length, 0);
  } finally { p.close(); }
});

test('v5 alert conflicts unknown outcomes and readback mismatch preserve draft without retry', async () => {
  for (const outcome of ['conflict','network','mismatch','401']) {
    const initial = modernSettings(); initial.markets.binance.symbols = ['BTCUSDT'];
    let wrote = false;
    const p = await authenticatedPage(call => {
      if (call.url === '/api/symbol-alerts') { wrote = true; if (outcome === 'network') throw new Error('SECRET'); return { status: outcome === 'conflict' ? 409 : outcome === '401' ? 401 : 200, body: { revision: 'new-revision', error: 'SECRET' } }; }
      if (wrote && call.url === '/api/settings') return { status: 200, body: { ...initial, revision: 'new-revision' } };
    }, initial);
    try {
      await loaded(p); p.document.querySelector('[data-alert-symbol]').click(); p.document.querySelector('#add-alert-condition').click();
      setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default');
      p.document.querySelector('#save-symbol-alerts').click();
      if (outcome === '401') { await waitFor(() => !p.document.querySelector('#login-view').hidden); assert.equal(p.document.querySelector('#configuration-slot').children.length, 0); }
      else {
        await waitFor(() => /未能核对|冲突/.test(p.document.querySelector('#alert-message').textContent));
        p.document.querySelector('#save-symbol-alerts').dispatchEvent(new p.window.Event('click'));
        assert.equal(p.document.querySelectorAll('#alert-conditions .strategy-card').length, 1);
        assert.match(p.document.querySelector('[data-alert-symbol]').className, /unconfigured/);
        assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
      }
      assert.equal(p.calls.filter(call => call.url === '/api/symbol-alerts').length, 1);
      assert.doesNotMatch(p.document.body.textContent, /SECRET/);
    } finally { p.close(); }
  }
});

test('v5 target tests reject unsafe outcomes without duplicate POST or secret rendering', async () => {
  for (const outcome of ['unknown','mismatch','rejected','conflict','401']) {
    const initial = modernSettings(); let result = null; let didPost = false;
    const p = await authenticatedPage(call => {
      if (call.url.startsWith('/api/webhook/status?')) return { status: 200, body: { webhook_id: 'default', configured: true, dry_run: true, revision: 'rev-1', cooldown_seconds: 0, last_test: result } };
      if (call.url === '/api/webhook/test') {
        didPost = true; const body = JSON.parse(call.body);
        result = { ...body, event_id: 'exact-event', status: outcome === 'rejected' ? 'rejected' : 'unknown', http_status: 403, message: 'SECRET https://never-render.test' };
        if (outcome === 'mismatch') result.webhook_id = 'other-target';
        if (outcome === 'unknown') throw new Error('disconnect SECRET');
        return { status: outcome === 'conflict' ? 409 : outcome === '401' ? 401 : 200, body: result };
      }
    }, initial);
    try {
      await loaded(p);
      p.document.querySelector('[data-test-endpoint]').click();
      await waitFor(() => didPost);
      if (outcome === '401') { await waitFor(() => !p.document.querySelector('#login-view').hidden); assert.equal(p.document.querySelector('#configuration-slot').children.length,0); }
      else {
        const pattern = outcome === 'rejected' ? /拒绝.*HTTP 403/ : outcome === 'conflict' ? /重新载入/ : /勿重复测试/;
        await waitFor(() => pattern.test(p.document.querySelector('[data-endpoint-result]').textContent));
        if (outcome !== 'rejected') p.document.querySelector('[data-test-endpoint]').dispatchEvent(new p.window.Event('click'));
        assert.equal(webhookPosts(p).length, 1);
      }
      assert.doesNotMatch(p.document.body.textContent,/SECRET|never-render/);
    } finally { p.close(); }
  }
});

test('v5 exact target confirmation cancellation cooldown dirty and simultaneous clicks never send twice', async () => {
  const initial = modernSettings(); let cooldown = 20; let resolvePost; let result = null;
  const p = await authenticatedPage(call => {
    if (call.url.startsWith('/api/webhook/status?')) return { status: 200, body: { webhook_id: 'default', configured: true, dry_run: true, revision: initial.revision, cooldown_seconds: cooldown, last_test: result } };
    if (call.url === '/api/webhook/test') return new Promise(resolve => { resolvePost = () => { result = { ...JSON.parse(call.body), event_id: 'sent', status: 'accepted', http_status: 200 }; resolve({ status: 200, body: result }); }; });
  }, initial);
  try {
    await loaded(p); const button = p.document.querySelector('[data-test-endpoint]');
    let confirms = 0; p.window.confirm = () => { confirms++; return false; };
    button.click(); await waitFor(() => /冷却|测试记录/.test(p.document.querySelector('[data-endpoint-result]').textContent));
    assert.equal(webhookPosts(p).length,0); assert.equal(confirms,0);
    cooldown = 0; p.document.querySelector('[data-refresh-endpoint]').click(); await waitFor(() => !button.disabled);
    button.click(); await waitFor(() => confirms === 1); assert.equal(webhookPosts(p).length,0);
    setInput(p,'[data-endpoint-field="url"]','https://fixture.test/draft');
    button.dispatchEvent(new p.window.Event('click')); assert.equal(confirms,1);
    setInput(p,'[data-endpoint-field="url"]','');
    p.window.confirm = () => true;
    button.click(); button.dispatchEvent(new p.window.Event('click'));
    await waitFor(() => resolvePost); assert.equal(webhookPosts(p).length,1);
    p.document.querySelector('#save-endpoints').dispatchEvent(new p.window.Event('click'));
    assert.equal(p.calls.filter(call => call.url === '/api/webhooks').length,0);
    resolvePost(); await waitFor(() => /电话是否拨通/.test(p.document.querySelector('[data-endpoint-result]').textContent));
  } finally { p.close(); }
});

test('v5 per-symbol windows use only real evaluations while independent quote stays authoritative', async () => {
  const initial = modernSettings(); initial.markets.binance.symbols = ['BTCUSDT','ETHUSDT']; initial.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ market: 'binance', symbol: 'BTCUSDT', status: 'watching', price: 110, quote_time: '2026-01-02T00:00:00Z' }], last_results: [{ market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 105, anchor_price: 100, change_percent: 5 }] } } : undefined, initial);
  try {
    await loaded(p);
    const btc = p.document.querySelector('[data-symbol="BTCUSDT"]'), eth = p.document.querySelector('[data-symbol="ETHUSDT"]');
    assert.match(btc.querySelector('td[data-column="price"]').textContent,/^110/);
    assert.equal(btc.querySelector('td[data-column="change"]').textContent,'+5%');
    assert.equal(eth.querySelector('td[data-column="change"]').textContent,'—');
    assert.match(eth.querySelector('.row-status').textContent,/仅观察.*未配置警报/);
    assert.doesNotMatch(eth.querySelector('.row-status').textContent,/部分窗口/);
  } finally { p.close(); }
});

test('v5 observer errors and preservation mismatches never claim success or blind retry', async () => {
  for (const code of [400,409,500,401,'mismatch']) {
    let stored = modernSettings(); let wrote = false;
    const p = await authenticatedPage(call => {
      if (call.url === '/api/watchlist') { wrote = true; return { status: code === 'mismatch' ? 200 : code, body: { revision: 'new', error: 'SECRET' } }; }
      if (wrote && call.url === '/api/settings') return { status: 200, body: { ...stored, revision: 'new', markets: { ...stored.markets, binance: { symbols: ['BTCUSDT'], strategies: [] } }, webhooks: [] } };
    },stored);
    try {
      await loaded(p); setInput(p,'#binance-add-symbol','BTCUSDT'); p.document.querySelector('#binance-add-button').click();
      if (code === 401) await waitFor(() => !p.document.querySelector('#login-view').hidden);
      else {
        await waitFor(() => /未保存|未能核对|已变化/.test(p.document.querySelector('#binance-symbol-message').textContent));
        assert.equal(p.document.querySelectorAll('#watch-table tbody tr').length,0);
        assert.equal(p.document.querySelector('#binance-add-symbol').value,'BTCUSDT');
        if (code !== 400) { p.document.querySelector('#binance-add-button').dispatchEvent(new p.window.Event('click')); assert.equal(watchPosts(p).length,1); }
      }
      assert.doesNotMatch(p.document.body.textContent,/SECRET/);
    } finally { p.close(); }
  }
});

test('v5 endpoint writes require verified readback and never lose unrelated drafts on rejection', async () => {
  for (const outcome of ['400','409','500','network','mismatch','401']) {
    let stored = modernSettings(); let wrote = false;
    const p = await authenticatedPage(call => {
      if (call.url === '/api/webhooks') { wrote = true; if (outcome === 'network') throw new Error('SECRET'); return { status: outcome === 'mismatch' ? 200 : Number(outcome), body: { revision: 'new', error: 'SECRET' } }; }
      if (wrote && call.url === '/api/settings') return { status: 200, body: { ...stored, revision: 'new' } };
    },stored);
    try {
      await loaded(p); setInput(p,'#poll-interval','45s'); setInput(p,'[data-endpoint-field="name"]','新名称');
      setInput(p,'[data-endpoint-field="url"]','https://fixture.test/new-secret');
      p.document.querySelector('#save-endpoints').click();
      if (outcome === '401') await waitFor(() => !p.document.querySelector('#login-view').hidden);
      else {
        await waitFor(() => /未保存|未能核对|冲突/.test(p.document.querySelector('#endpoints-message').textContent));
        assert.equal(p.document.querySelector('#poll-interval').value,'45s');
        assert.equal(p.document.querySelector('[data-endpoint-field="name"]').value,'新名称');
        assert.doesNotMatch(p.document.querySelector('#endpoints-message').textContent,/保存成功/);
        if (outcome !== '400') p.document.querySelector('#save-endpoints').dispatchEvent(new p.window.Event('click'));
      }
      assert.equal(p.calls.filter(call => call.url === '/api/webhooks').length,1);
      assert.doesNotMatch(p.document.body.textContent,/SECRET/);
    } finally { p.close(); }
  }
});

test('v5 dialog Escape restores focus and no configured target blocks new alert save', async () => {
  const initial = modernSettings(); initial.webhooks = []; initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(() => undefined,initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    assert.equal(p.document.querySelector('#alert-target-guidance').hidden,false);
    p.document.querySelector('#add-alert-condition').click(); p.document.querySelector('#save-symbol-alerts').click();
    assert.match(p.document.querySelector('#alert-message').textContent,/通知目标/);
    assert.equal(p.calls.filter(call => call.url === '/api/symbol-alerts').length,0);
    p.document.querySelector('#alert-dialog').dispatchEvent(new p.window.KeyboardEvent('keydown',{ key: 'Escape', bubbles: true }));
    assert.equal(p.document.querySelector('#alert-dialog').hidden,true);
    assert.equal(p.document.activeElement.dataset.alertSymbol,'QQQ');
    assert.equal(p.window.location.href,'https://monitor.test/');
  } finally { p.close(); }
});

test('v5 stale preflight cannot test a target after saved revision changes', async () => {
  let stored = modernSettings(); let resolvePreflight; let pending = false;
  const p = await authenticatedPage(call => {
    if (call.url.startsWith('/api/webhook/status?') && !pending) { pending = true; return new Promise(resolve => { resolvePreflight = () => resolve({ status: 200, body: { webhook_id: 'default', configured: true, dry_run: true, revision: 'rev-1', cooldown_seconds: 0, last_test: null } }); }); }
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'new-runtime' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/webhook/test') return { status: 400, body: {} };
  },stored);
  try {
    await loaded(p); let confirms = 0; p.window.confirm = () => { confirms++; return true; };
    p.document.querySelector('[data-test-endpoint]').click(); await waitFor(() => resolvePreflight);
    setInput(p,'#poll-interval','45s'); submit(p); await waitFor(() => /new-runtime/.test(p.document.querySelector('#revision-label').textContent));
    resolvePreflight(); await new Promise(resolve => setTimeout(resolve,20));
    assert.equal(confirms,0); assert.equal(webhookPosts(p).length,0);
  } finally { p.close(); }
});

test('v5 accepted endpoint write clears submitted secrets before uncertain readback', async () => {
  let wrote = false; let resolveRead;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') { wrote = true; return { status: 200, body: { revision: 'new-target' } }; }
    if (wrote && call.url === '/api/settings') return new Promise(resolve => { resolveRead = () => resolve({ status: 500, body: {} }); });
  },modernSettings());
  try {
    await loaded(p); setInput(p,'[data-endpoint-field="url"]','https://fixture.test/private'); setInput(p,'[data-endpoint-field="headers"]','{"X-Token":"private"}');
    p.document.querySelector('#save-endpoints').click(); await waitFor(() => resolveRead);
    assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value,'');
    assert.equal(p.document.querySelector('[data-endpoint-field="headers"]').value,'');
    resolveRead(); await waitFor(() => /未能核对/.test(p.document.querySelector('#endpoints-message').textContent));
    assert.equal(p.document.querySelector('#save-endpoints').disabled,true);
  } finally { p.close(); }
});

test('v5 partial modern settings cannot fall back to legacy and expose unified controls', async () => {
  for (const field of ['alerts','webhooks']) {
    let bad = false;
    const p = await authenticatedPage(call => call.url === '/api/settings' && bad ? { status: 200, body: { ...modernSettings(), [field]: null } } : undefined,modernSettings());
    try {
      await loaded(p); bad = true; p.document.querySelector('#reload-button').click();
      await waitFor(() => p.document.querySelector('#save-message').classList.contains('error'));
      assert.equal(p.document.querySelector('[data-tab="strategies"]').hidden,false);
      assert.equal(p.document.querySelectorAll('.endpoint-card').length,1);
    } finally { p.close(); }
  }
});

test('v5 modal uses exact duration and symbol-specific empty save removes only that alert', async () => {
  let stored = modernSettings(); stored.markets.binance.symbols = ['BTCUSDT','ETHUSDT'];
  stored.alerts = stored.markets.binance.symbols.map(symbol => ({ market: 'binance', symbol, strategies: [{ ...realStrategy(), window: '1h0.000000001s', webhook_id: 'default' }] }));
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'empty-alert', alerts: stored.alerts.filter(alert => alert.symbol !== body.symbol) }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
  },stored);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol="BTCUSDT"]').click();
    assert.equal(p.document.querySelector('#alert-dialog [data-field="window"]').value,'1h0.000000001s');
    p.document.querySelector('#alert-dialog [data-action="remove-strategy"]').click();
    p.document.querySelector('#save-symbol-alerts').click();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    assert.deepEqual(JSON.parse(p.calls.find(call => call.url === '/api/symbol-alerts').body).strategies,[]);
    assert.match(p.document.querySelector('[data-alert-symbol="BTCUSDT"]').className,/unconfigured/);
    assert.doesNotMatch(p.document.querySelector('[data-alert-symbol="ETHUSDT"]').className,/unconfigured/);
  } finally { p.close(); }
});

test('v5 reopen after named target save uses verified names while keeping modal drafts', async () => {
  let stored = modernSettings(); stored.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'renamed', webhooks: body.webhooks.map(target => ({ id: target.id, name: target.name, configured: true, headers_configured: true })) }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
  },stored);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol]').click(); p.document.querySelector('#add-alert-condition').click();
    setInput(p,'#alert-dialog [data-field="threshold_percent"]','7.25'); p.document.querySelector('#close-alert-dialog').click();
    setInput(p,'[data-endpoint-field="name"]','家庭通知'); p.document.querySelector('#save-endpoints').click();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#endpoints-message').textContent));
    p.document.querySelector('[data-alert-symbol]').click();
    assert.equal(p.document.querySelector('#alert-dialog [data-field="threshold_percent"]').value,'7.25');
    assert.match(p.document.querySelector('#alert-dialog [data-field="webhook_id"]').textContent,/家庭通知/);
    assert.doesNotMatch(p.document.querySelector('#alert-dialog [data-field="webhook_id"]').textContent,/原有通知/);
  } finally { p.close(); }
});

test('v5 stale or malformed endpoint status cannot enable test and cannot leak across login', async () => {
  for (const kind of ['wrong-target','malformed','401']) {
    const p = await authenticatedPage(call => call.url.startsWith('/api/webhook/status?') ? { status: kind === '401' ? 401 : 200, body: { webhook_id: kind === 'wrong-target' ? 'other' : 'default', configured: true, dry_run: true, revision: 'rev-1', cooldown_seconds: kind === 'malformed' ? -1 : 0, last_test: null } } : undefined,modernSettings());
    try {
      await loaded(p); let confirms = 0; p.window.confirm = () => { confirms++; return true; };
      p.document.querySelector('[data-test-endpoint]').click();
      if (kind === '401') await waitFor(() => !p.document.querySelector('#login-view').hidden);
      else await waitFor(() => /失败|重新载入/.test(p.document.querySelector('[data-endpoint-result]').textContent));
      assert.equal(confirms,0); assert.equal(webhookPosts(p).length,0);
      if (kind === '401') assert.equal(p.document.querySelector('#configuration-slot').children.length,0);
    } finally { p.close(); }
  }
});

test('v5 existing unconfigured default can be renamed and empty headers retain configured-state semantics', async () => {
  let stored = modernSettings(); stored.webhooks[0].configured = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'rename-default', webhooks: body.webhooks.map(target => ({ id: target.id, name: target.name, configured: false, headers_configured: true })) }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
  },stored);
  try {
    await loaded(p); setInput(p,'[data-endpoint-field="name"]','稍后配置'); setInput(p,'[data-endpoint-field="headers"]','{}');
    p.document.querySelector('#save-endpoints').click(); await waitFor(() => /保存成功/.test(p.document.querySelector('#endpoints-message').textContent));
    assert.deepEqual(JSON.parse(p.calls.find(call => call.url === '/api/webhooks').body).webhooks,[{ id: 'default', name: '稍后配置', headers: {} }]);
    assert.equal(p.document.querySelector('[data-test-endpoint]').disabled,true);
  } finally { p.close(); }
});

test('v5 unavailable public quote does not hide outage or invent a zero price', async () => {
  const initial = modernSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ market: 'alpaca', symbol: 'QQQ', feed: 'yahoo-public', status: 'unavailable' }] } } : undefined,initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.match(p.document.querySelector('.row-status').textContent,/暂不可用.*公开参考|公开参考.*暂不可用/);
    assert.match(p.document.querySelector('td[data-column="price"]').textContent,/^—/);
  } finally { p.close(); }
});

test('v5 runtime save canonical readback updates only runtime controls and becomes clean', async () => {
  let stored = modernSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), poll_interval: '1m0s', revision: 'runtime-normalized' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
  },stored);
  try {
    await loaded(p); setInput(p,'#poll-interval','60s'); submit(p);
    await waitFor(() => /runtime-normalized/.test(p.document.querySelector('#revision-label').textContent));
    assert.equal(p.document.querySelector('#save-button').disabled,true);
    assert.match(p.document.querySelector('#page-message').textContent,/保存成功/);
  } finally { p.close(); }
});

test('v5 live alert save requires explicit phone confirmation and wrong-target history never claims acceptance', async () => {
  const initial = modernSettings(); initial.dry_run = false; initial.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => call.url.startsWith('/api/webhook/status?') ? { status: 200, body: { webhook_id: 'default', configured: true, dry_run: false, revision: 'rev-1', cooldown_seconds: 0, last_test: { webhook_id: 'wrong-target', request_id: 'wrong', event_id: 'wrong', revision: 'rev-1', status: 'accepted', http_status: 200 } } } : undefined,initial);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol]').click(); p.document.querySelector('#add-alert-condition').click();
    setInput(p,'#alert-dialog [data-field="webhook_id"]','default');
    let confirmations = []; p.window.confirm = text => { confirmations.push(text); return false; };
    p.document.querySelector('#save-symbol-alerts').click();
    assert.equal(confirmations.length,1); assert.match(confirmations[0],/电话|通知/);
    assert.equal(p.calls.filter(call => call.url === '/api/symbol-alerts').length,0);
    p.document.querySelector('#close-alert-dialog').click();
    p.document.querySelector('[data-refresh-endpoint]').click();
    await waitFor(() => /未能核对|失败/.test(p.document.querySelector('[data-endpoint-result]').textContent));
    assert.doesNotMatch(p.document.querySelector('[data-endpoint-result]').textContent,/已接受/);
    assert.equal(webhookPosts(p).length,0);
  } finally { p.close(); }
});

test('v5 normalized saved modal is clean and does not disable named tests after closing', async () => {
  let stored = modernSettings(); stored.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'normalized', alerts: [{ market: body.market, symbol: body.symbol, strategies: body.strategies.map(strategy => ({ ...strategy, window: '1h0m0s', cooldown: '1h0m0s', anchor_tolerance: '2m0s', max_price_age: '2m0s' })) }] }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
    if (call.url.startsWith('/api/webhook/status?')) return { status: 200, body: { webhook_id: 'default', revision: stored.revision, configured: true, dry_run: true, cooldown_seconds: 0, last_test: null } };
  },stored);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol]').click(); p.document.querySelector('#add-alert-condition').click(); setInput(p,'#alert-dialog [data-field="webhook_id"]','default');
    p.document.querySelector('#save-symbol-alerts').click(); await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    p.document.querySelector('#close-alert-dialog').click();
    assert.equal(p.document.querySelector('[data-test-endpoint]').disabled,false);
  } finally { p.close(); }
});

test('webhook saved status and placeholder distinguish saved address from automatic mode', async () => {
  for (const dryRun of [true, false]) {
    const p = await authenticatedPage(() => undefined, { ...webhookSettings(), dry_run: dryRun });
    try {
      await loaded(p);
      assert.ok(p.document.querySelector('#webhook-saved-state'), 'visible saved state');
      assert.match(p.document.querySelector('#webhook-saved-state').textContent, /已保存/);
      assert.equal(p.document.querySelector('#webhook-url').value, '');
      assert.match(p.document.querySelector('#webhook-url').placeholder, /已保存.*留空不变.*替换/);
      assert.match(p.document.querySelector('#webhook-mode-state').textContent, dryRun ? /演练中.*自动通知关闭/ : /正式通知已启用/);
      await waitFor(() => p.calls.some(call => call.url === '/api/webhook/status'));
      assert.equal(webhookPosts(p).length, 0);
      assert.equal(p.document.querySelector('#test-webhook').disabled, false);
    } finally { p.close(); }
  }
});

test('webhook not configured disables saved-only test and has no saved placeholder', async () => {
  const p = await authenticatedPage();
  try {
    await loaded(p);
    assert.ok(p.document.querySelector('#test-webhook'), 'manual test control');
    assert.equal(p.document.querySelector('#test-webhook').disabled, true);
    assert.match(p.document.querySelector('#webhook-saved-state').textContent, /未配置/);
    assert.doesNotMatch(p.document.querySelector('#webhook-url').placeholder, /已保存/);
    p.document.querySelector('#test-webhook').click();
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('webhook dirty drafts block tests and cancelling explicit real-request confirmation never posts', async () => {
  const p = await authenticatedPage(() => undefined, webhookSettings());
  try {
    await loaded(p);
    let confirms = [];
    p.window.confirm = text => { confirms.push(text); return false; };
    for (const [selector, value, reset] of [['#poll-interval', '31s', '30s'], ['#webhook-url', 'https://fixture.test/draft', ''], ['#webhook-headers', '{}', ''], ['#alpaca-key', 'draft', ''], ['#dry-run', false, true], ['#clear-webhook', true, false]]) {
      setInput(p, selector, value);
      assert.equal(p.document.querySelector('#test-webhook').disabled, true, selector);
      p.document.querySelector('#test-webhook').dispatchEvent(new p.window.Event('click'));
      assert.equal(confirms.length, 0);
      assert.equal(webhookPosts(p).length, 0);
      setInput(p, selector, reset);
    }
    p.document.querySelector('#test-webhook').click();
    assert.equal(confirms.length, 1);
    assert.match(confirms[0], /已保存.*真实请求.*演练.*电话.*费用/);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('webhook confirmed once uses UUID CSRF and readback before HTTP acceptance warning', async () => {
  let resolvePost;
  let result = null;
  const initial = webhookSettings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/watchlist' && call.method === 'POST') {
      const body = JSON.parse(call.body);
      latest = { ...latest, revision: `watch-${++watchSerial}`, markets: { ...latest.markets, [body.market]: { ...latest.markets[body.market], symbols: body.symbols } } };
      return { status: 200, body: { revision: latest.revision } };
    }
    if (call.url === '/api/webhook/status') return { status: 200, body: { configured: true, dry_run: true, revision: initial.revision, last_test: result, cooldown_seconds: result ? 60 : 0 } };
    if (call.url === '/api/webhook/test') return new Promise(resolve => { resolvePost = () => {
      const body = JSON.parse(call.body);
      result = { ...body, event_id: 'test-event-1', status: 'accepted', started_at: '2026-01-01T00:00:00Z', finished_at: '2026-01-01T00:00:01Z', http_status: 202, message: '安全中文' };
      resolve({ status: 200, body: result });
    }; });
  }, initial);
  try {
    await loaded(p);
    let uuids = 0;
    Object.defineProperty(p.window.crypto, 'randomUUID', { value: () => { uuids++; return '65034120-184b-4ca1-ae91-e4524ab42112'; } });
    p.document.querySelector('#test-webhook').click();
    await waitFor(() => resolvePost);
    p.document.querySelector('#test-webhook').dispatchEvent(new p.window.Event('click'));
    assert.equal(webhookPosts(p).length, 1);
    assert.equal(uuids, 1);
    const call = webhookPosts(p)[0];
    assert.deepEqual(JSON.parse(call.body), { revision: 'rev-1', confirm: true, request_id: '65034120-184b-4ca1-ae91-e4524ab42112' });
    assert.equal(call.headers['X-CSRF-Token'], 'memory-token');
    assert.equal(call.credentials, 'same-origin'); assert.equal(call.cache, 'no-store');
    assert.equal(p.document.querySelector('#test-webhook').disabled, true);
    resolvePost();
    await waitFor(() => /HTTP.*202/.test(p.document.querySelector('#webhook-test-result').textContent));
    const text = p.document.querySelector('#webhook-test-result').textContent;
    assert.match(text, /通知服务已接受HTTP请求.*电话是否拨通请自行确认/);
    assert.match(text, /test-event-1/);
    assert.ok(p.calls.slice(p.calls.indexOf(call) + 1).some(call => call.url === '/api/webhook/status' && call.method === 'GET'));
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('webhook unknown network outcome queries status once without retry or false failure', async () => {
  let result = null;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/watchlist' && call.method === 'POST') {
      const body = JSON.parse(call.body);
      latest = { ...latest, revision: `watch-${++watchSerial}`, markets: { ...latest.markets, [body.market]: { ...latest.markets[body.market], symbols: body.symbols } } };
      return { status: 200, body: { revision: latest.revision } };
    }
    if (call.url === '/api/webhook/status') return { status: 200, body: { configured: true, dry_run: true, revision: 'rev-1', last_test: result, cooldown_seconds: 0 } };
    if (call.url === '/api/webhook/test') {
      result = { request_id: JSON.parse(call.body).request_id, event_id: 'unknown-event', revision: 'rev-1', status: 'unknown', started_at: '2026-01-01T00:00:00Z', message: 'https://never-render.test/private?token=SECRET' };
      throw new Error('synthetic disconnected response');
    }
  }, webhookSettings());
  try {
    await loaded(p);
    p.document.querySelector('#test-webhook').click();
    await waitFor(() => /可能已送达.*勿重复测试/.test(p.document.querySelector('#webhook-test-result').textContent));
    p.document.querySelector('#test-webhook').click();
    p.document.querySelector('#refresh-webhook-test').click();
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(webhookPosts(p).length, 1);
    assert.ok(p.calls.slice(p.calls.indexOf(webhookPosts(p)[0]) + 1).some(call => call.url === '/api/webhook/status'));
    assert.doesNotMatch(p.document.querySelector('#webhook-test-result').textContent, /HTTP|SECRET|never-render/);
  } finally { p.close(); }
});

test('webhook rejected results display only safe HTTP status without remote body or fabricated status', async () => {
  for (const httpStatus of [403, undefined]) {
    const result = { request_id: 'old-request', event_id: 'rejected-event', revision: 'rev-1', status: 'rejected', started_at: '2026-01-01T00:00:00Z', http_status: httpStatus, message: 'https://never-render.test/private?token=SECRET' };
    const p = await authenticatedPage(call => call.url === '/api/webhook/status' ? { status: 200, body: { configured: true, dry_run: true, revision: 'rev-1', last_test: result, cooldown_seconds: 60 } } : undefined, webhookSettings());
    try {
      await loaded(p);
      await waitFor(() => /拒绝/.test(p.document.querySelector('#webhook-test-result').textContent));
      const text = p.document.querySelector('#webhook-test-result').textContent;
      assert.doesNotMatch(text, /SECRET|never-render|已拨通/);
      if (httpStatus) assert.match(text, /HTTP 403/); else assert.doesNotMatch(text, /HTTP \d+/);
      assert.equal(p.document.querySelector('#test-webhook').disabled, true);
    } finally { p.close(); }
  }
});

test('webhook missing or mismatched readback cannot claim verified acceptance or repeat POST', async () => {
  for (const lastTest of [null, { request_id: 'someone-else', event_id: 'other-event', revision: 'rev-1', status: 'accepted' }]) {
    const p = await authenticatedPage(call => {
      if (call.url === '/api/watchlist' && call.method === 'POST') {
      const body = JSON.parse(call.body);
      latest = { ...latest, revision: `watch-${++watchSerial}`, markets: { ...latest.markets, [body.market]: { ...latest.markets[body.market], symbols: body.symbols } } };
      return { status: 200, body: { revision: latest.revision } };
    }
    if (call.url === '/api/webhook/status') return { status: 200, body: { configured: true, dry_run: true, revision: 'rev-1', last_test: lastTest, cooldown_seconds: 0 } };
      if (call.url === '/api/webhook/test') return { status: 200, body: { request_id: JSON.parse(call.body).request_id, event_id: 'this-event', revision: 'rev-1', status: 'accepted', http_status: 200 } };
    }, webhookSettings());
    try {
      await loaded(p);
      p.document.querySelector('#test-webhook').click();
      await waitFor(() => /未能核对.*勿重复测试/.test(p.document.querySelector('#webhook-test-result').textContent));
      assert.equal(p.document.querySelector('#test-webhook').disabled, true);
      assert.equal(webhookPosts(p).length, 1);
    } finally { p.close(); }
  }
});

test('webhook old-revision test is labelled and current status conflict requires settings reload', async () => {
  const old = { request_id: 'previous-request', event_id: 'old-event', revision: 'rev-old', status: 'accepted', http_status: 200 };
  let revision = 'rev-1';
  const p = await authenticatedPage(call => call.url === '/api/webhook/status' ? { status: 200, body: { configured: true, dry_run: true, revision, last_test: old, cooldown_seconds: 0 } } : undefined, webhookSettings());
  try {
    await loaded(p);
    await waitFor(() => /针对旧配置，不代表当前地址/.test(p.document.querySelector('#webhook-test-result').textContent));
    const editor = p.document.querySelector('#webhook-url');
    setInput(p, '#webhook-url', 'https://fixture.test/draft'); editor.focus();
    revision = 'rev-other';
    p.document.querySelector('#refresh-webhook-test').click();
    await waitFor(() => /配置.*重新载入/.test(p.document.querySelector('#webhook-test-result').textContent));
    assert.equal(p.document.querySelector('#test-webhook').disabled, true);
    assert.equal(p.document.querySelector('#webhook-url'), editor);
    assert.equal(editor.value, 'https://fixture.test/draft');
    assert.equal(p.document.activeElement, editor);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('webhook POST 401 clears private DOM and 409 forces reload without a retry', async () => {
  for (const code of [401, 409]) {
    const p = await authenticatedPage(call => call.url === '/api/webhook/test' ? { status: code, body: { error: 'https://never-render.test/private?token=SECRET' } } : undefined, webhookSettings());
    try {
      await loaded(p);
      p.document.querySelector('#test-webhook').click();
      if (code === 401) {
        await waitFor(() => !p.document.querySelector('#login-view').hidden);
        assert.equal(p.document.querySelector('#configuration-slot').children.length, 0);
      } else {
        await waitFor(() => /重新载入/.test(p.document.querySelector('#webhook-test-result').textContent));
        assert.equal(p.document.querySelector('#test-webhook').disabled, true);
        assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
      }
      assert.doesNotMatch(p.document.body.textContent, /never-render|SECRET/);
      assert.equal(webhookPosts(p).length, 1);
    } finally { p.close(); }
  }
});

test('webhook status failure is isolated and GET 401 clears private drafts', async () => {
  for (const code of [404, 500, 401]) {
    let failing = false;
    const p = await authenticatedPage(call => failing && call.url === '/api/webhook/status' ? { status: code, body: { error: 'https://never-render.test/private?token=SECRET' } } : undefined, webhookSettings());
    try {
      await loaded(p);
      setInput(p, '#webhook-url', 'https://fixture.test/private-draft');
      failing = true;
      p.document.querySelector('#refresh-webhook-test').click();
      if (code === 401) {
        await waitFor(() => !p.document.querySelector('#login-view').hidden);
        assert.equal(p.document.querySelector('#configuration-slot').children.length, 0);
      } else {
        await waitFor(() => /测试状态读取失败/.test(p.document.querySelector('#webhook-test-result').textContent));
        assert.equal(p.document.querySelector('#app-view').hidden, false);
        assert.equal(p.document.querySelector('#settings-fields').disabled, false);
        assert.equal(p.document.querySelector('#webhook-url').value, 'https://fixture.test/private-draft');
        assert.equal(p.document.querySelector('#save-button').disabled, false);
      }
      assert.doesNotMatch(p.document.body.textContent, /never-render|SECRET/);
      assert.equal(webhookPosts(p).length, 0);
    } finally { p.close(); }
  }
});

test('webhook saved state changes only after full settings save readback and refreshes new revision', async () => {
  let stored = settings();
  let resolveRead;
  let wrote = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      wrote = true; stored = { ...stored, ...JSON.parse(call.body), webhook_configured: true, revision: 'rev-saved' };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET' && wrote) return new Promise(resolve => { resolveRead = () => resolve({ status: 200, body: stored }); });
  }, stored);
  try {
    await loaded(p);
    setInput(p, '#webhook-url', 'https://fixture.test/new-secret');
    submit(p);
    await waitFor(() => resolveRead);
    assert.match(p.document.querySelector('#webhook-saved-state').textContent, /未配置/);
    resolveRead();
    await waitFor(() => /已保存/.test(p.document.querySelector('#webhook-saved-state').textContent));
    await waitFor(() => p.document.querySelector('#test-webhook').disabled === false);
    assert.equal(p.document.querySelector('#webhook-url').value, '');
    assert.match(p.document.querySelector('#webhook-url').placeholder, /已保存/);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('webhook conflict reload recovers test eligibility and pending status cannot leak across login', async () => {
  let conflicting = true;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhook/test' && conflicting) return { status: 409, body: {} };
  }, webhookSettings());
  try {
    await loaded(p);
    p.document.querySelector('#test-webhook').click();
    await waitFor(() => !p.document.querySelector('#conflict-reload').hidden);
    conflicting = false;
    p.document.querySelector('#conflict-reload').click();
    await waitFor(() => !p.document.querySelector('#test-webhook').disabled, 'reload clears webhook conflict notice');
    assert.match(p.document.querySelector('#webhook-test-result').textContent, /尚无测试记录.*重启.*不代表配置丢失/);
  } finally { p.close(); }
});

test('webhook initial GET failure leaves settings usable and dirty guidance and cooldown are visible', async () => {
  let fail = true;
  const p = await authenticatedPage(call => call.url === '/api/webhook/status' ? fail ? { status: 404, body: {} } : { status: 200, body: { configured: true, dry_run: true, revision: 'rev-1', last_test: null, cooldown_seconds: 60 } } : undefined, webhookSettings());
  try {
    await loaded(p);
    await waitFor(() => /测试状态读取失败/.test(p.document.querySelector('#webhook-test-result').textContent));
    assert.equal(p.document.querySelector('#login-view').hidden, true);
    assert.equal(p.document.querySelector('#settings-fields').disabled, false);
    fail = false;
    p.document.querySelector('#refresh-webhook-test').click();
    await waitFor(() => /冷却.*60.*刷新/.test(p.document.querySelector('#webhook-test-result').textContent));
    setInput(p, '#dry-run', false);
    assert.match(p.document.querySelector('#webhook-mode-state').textContent, /演练中.*自动通知关闭/);
    assert.match(p.document.querySelector('#webhook-test-result').textContent, /请先保存或放弃/);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('webhook POST unknown and stale status response preserve latest saved revision', async () => {
  let stored = webhookSettings();
  let result = null;
  let delayed = false;
  let resolveStatus;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhook/test') {
      result = { request_id: JSON.parse(call.body).request_id, event_id: 'unknown-200', revision: stored.revision, status: 'unknown' };
      return { status: 200, body: result };
    }
    if (call.url === '/api/webhook/status') {
      const body = { configured: true, dry_run: true, revision: stored.revision, last_test: result, cooldown_seconds: 0 };
      if (delayed) { delayed = false; return new Promise(resolve => { resolveStatus = () => resolve({ status: 200, body }); }); }
      return { status: 200, body };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-2' }; return { status: 200, body: { revision: stored.revision } }; }
  }, stored);
  try {
    await loaded(p);
    p.document.querySelector('#test-webhook').click();
    await waitFor(() => /可能已送达.*勿重复测试/.test(p.document.querySelector('#webhook-test-result').textContent));
    delayed = true;
    p.document.querySelector('#refresh-webhook-test').click();
    await waitFor(() => resolveStatus);
    setInput(p, '#poll-interval', '31s'); submit(p);
    await waitFor(() => /rev-2/.test(p.document.querySelector('#revision-label').textContent));
    resolveStatus();
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.match(p.document.querySelector('#webhook-test-result').textContent, /针对旧配置，不代表当前地址/);
    assert.doesNotMatch(p.document.querySelector('#webhook-test-result').textContent, /配置已变化/);
    assert.equal(webhookPosts(p).length, 1);
  } finally { p.close(); }
});

test('webhook expired session discards previous private test state before a fresh login', async () => {
  let expire = false;
  let freshLogin = false;
  let releaseStatus;
  const old = { request_id: 'old-private-request', event_id: 'old-private-event', revision: 'rev-1', status: 'accepted' };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhook/status') {
      if (expire) return { status: 401, body: {} };
      const body = { configured: true, dry_run: true, revision: 'rev-1', last_test: freshLogin ? null : old, cooldown_seconds: 0 };
      if (freshLogin) return new Promise(resolve => { releaseStatus = () => resolve({ status: 200, body }); });
      return { status: 200, body };
    }
    if (call.url === '/api/login') { expire = false; freshLogin = true; return { status: 200, body: { csrf: 'fresh-token' } }; }
  }, webhookSettings());
  try {
    await loaded(p);
    await waitFor(() => /old-private-event/.test(p.document.querySelector('#webhook-test-result').textContent));
    expire = true;
    p.document.querySelector('#refresh-webhook-test').click();
    await waitFor(() => !p.document.querySelector('#login-view').hidden);
    setInput(p, '#username', 'operator'); setInput(p, '#password', 'fixture-only'); submit(p, 'login-form');
    await waitFor(() => releaseStatus);
    assert.doesNotMatch(p.document.body.textContent, /old-private-event|old-private-request/);
    assert.equal(p.document.querySelector('#test-webhook').disabled, true);
    releaseStatus();
    await waitFor(() => !p.document.querySelector('#test-webhook').disabled);
  } finally { p.close(); }
});

test('webhook old status failure cannot overwrite a newly saved revision', async () => {
  let stored = webhookSettings();
  let delay = false;
  let rejectStatus;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhook/status') {
      if (delay) { delay = false; return new Promise((resolve, reject) => { rejectStatus = () => reject(new Error('fixture old failure')); }); }
      return { status: 200, body: { configured: true, dry_run: true, revision: stored.revision, last_test: null, cooldown_seconds: 0 } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-new' }; return { status: 200, body: { revision: stored.revision } }; }
  }, stored);
  try {
    await loaded(p);
    delay = true; p.document.querySelector('#refresh-webhook-test').click();
    await waitFor(() => rejectStatus);
    setInput(p, '#poll-interval', '31s'); submit(p);
    await waitFor(() => /rev-new/.test(p.document.querySelector('#revision-label').textContent));
    rejectStatus();
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.doesNotMatch(p.document.querySelector('#webhook-test-result').textContent, /读取失败/);
    await waitFor(() => !p.document.querySelector('#test-webhook').disabled, 'latest status fetched after old request settles');
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('webhook refresh in flight blocks a new manual request until current status is known', async () => {
  let hold = false;
  let release;
  const p = await authenticatedPage(call => {
    if (hold && call.url === '/api/webhook/status') return new Promise(resolve => { release = () => resolve({ status: 200, body: { configured: true, dry_run: true, revision: 'rev-1', last_test: null, cooldown_seconds: 0 } }); });
  }, webhookSettings());
  try {
    await loaded(p);
    hold = true; p.document.querySelector('#refresh-webhook-test').click();
    await waitFor(() => release);
    assert.equal(p.document.querySelector('#test-webhook').disabled, true);
    p.document.querySelector('#test-webhook').dispatchEvent(new p.window.Event('click'));
    assert.equal(webhookPosts(p).length, 0);
    release();
    await waitFor(() => !p.document.querySelector('#test-webhook').disabled);
  } finally { p.close(); }
});

test('compat quick add canonicalizes lowercase slash spaced and fullwidth single symbols', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    for (const [input, expected] of [['solusdt', 'SOLUSDT'], ['btc/usdt', 'BTCUSDT'], ['BTC USDT', 'BTCUSDT'], ['BTCUSDT', 'BTCUSDT'], ['ｂｔｃ／ｕｓｄｔ', 'BTCUSDT'], ['eth/usdt', 'ETHUSDT'], ['BNB USDT', 'BNBUSDT'], ['ｘｒｐ ／ ｕｓｄｔ', 'XRPUSDT']]) {
      setInput(p, '#binance-add-symbol', input);
      p.document.querySelector('#binance-add-button').click();
      await waitFor(() => p.document.querySelector('#binance-symbols').value.split('\n').includes(expected), input);
      await waitFor(() => !p.document.querySelector('#settings-fields').disabled);
    }
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('compat batch canonical merge is atomic and full list POST readback stays canonical', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-compat' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    setInput(p, '#binance-batch-input', 'btc / usdt，eth usdt;ETH-USDT\nsol_usdt bnbusdt');
    p.document.querySelector('#binance-batch-add').click();
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT\nSOLUSDT\nBNBUSDT');
    assert.match(p.document.querySelector('#binance-symbol-message').textContent, /重复|合并/);
    setInput(p, '#binance-batch-input', 'xrpusdt;BAD$');
    p.document.querySelector('#binance-batch-add').click();
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT\nSOLUSDT\nBNBUSDT');
    setInput(p, '#binance-symbols', 'ｂｔｃ ／ ｕｓｄｔ;BTC USDT,ethusdt ETHUSDT;sol-usdt');
    submit(p);
    await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'), 'canonical save');
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets.binance.symbols, ['BTCUSDT', 'ETHUSDT', 'SOLUSDT']);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT\nSOLUSDT');
    assert.match(p.document.querySelector('#dirty-label').textContent, /已同步/);
  } finally { p.close(); }
});

test('compat search uses market canonical symbols and stocks preserve dots and hyphens', async () => {
  const initial = populated(); initial.alpaca_configured = true;
  initial.markets.alpaca = { symbols: ['BRK.B', 'BRK-B'], strategies: [realStrategy()] };
  const p = await authenticatedPage(() => undefined, initial);
  try {
    await loaded(p);
    for (const query of ['btc/usdt', 'BTC USDT', 'ｂｔｃ／ｕｓｄｔ', '  ']) {
      setInput(p, '#watch-search', query);
      assert.equal(p.document.querySelectorAll('#watch-table tbody tr').length, 1, query);
    }
    p.document.querySelector('[data-market-switch="alpaca"]').click();
    setInput(p, '#watch-search', 'brk . b');
    assert.equal(p.document.querySelector('#watch-table tbody tr').dataset.symbol, 'BRK.B');
    setInput(p, '#alpaca-add-symbol', 'ｂｒｋ－ｂ'); p.document.querySelector('#alpaca-add-button').click();
    assert.equal(p.document.querySelector('#alpaca-symbols').value, 'BRK.B\nBRK-B');
    setInput(p, '#alpaca-add-symbol', 'aapl/msft'); p.document.querySelector('#alpaca-add-button').click();
    assert.match(p.document.querySelector('#alpaca-symbol-message').textContent, /非法|代码/);
    assert.equal(p.document.querySelector('#alpaca-symbols').value, 'BRK.B\nBRK-B');
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('compat all duration fields accept spaced fullwidth Chinese English and uppercase units', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-duration' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    setInput(p, '#poll-interval', ' ３０ Seconds ');
    for (const [name, value] of [['window', '１ H ３０ 分钟'], ['cooldown', '2 HOURS'], ['anchor_tolerance', '2 分 500 毫秒'], ['max_price_age', '1 minute 3 MICROSECONDS 4 纳秒']]) setField(p, name, value);
    submit(p);
    await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'), 'compatible durations saved');
    const sent = JSON.parse(posts(p)[0].body); const strategy = sent.markets.binance.strategies[0];
    assert.equal(sent.poll_interval, '30s'); assert.equal(strategy.window, '1h30m');
    assert.equal(strategy.cooldown, '2h'); assert.equal(strategy.anchor_tolerance, '2m500ms');
    assert.equal(strategy.max_price_age, '1m3us4ns');
    setField(p, 'window', '７ Days'); submit(p);
    await waitFor(() => posts(p).length === 2 && !p.document.querySelector('#settings-fields').disabled);
    assert.equal(JSON.parse(posts(p)[1].body).markets.binance.strategies[0].window, '7d');
    for (const invalid of ['1 day 2 hours', '1 moon', '1ms rubbish', '1 h !']) {
      setField(p, 'window', invalid); submit(p); assert.equal(posts(p).length, 2, invalid);
    }
  } finally { p.close(); }
});

test('compat signed custom durations POST canonical tokens and reject negatives', async () => {
  for (const [input, expected] of [['+1.5天', '1.5d'], ['＋１ H', '1h']]) {
    let stored = populated();
    stored.markets.binance.strategies[0].window = '2h';
    const p = await authenticatedPage(call => {
      if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-signed' }; return { status: 200, body: { revision: stored.revision } }; }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p);
      const unit = cards(p)[0].querySelector('[data-duration-unit="window"]');
      setInput(p, `#${unit.id}`, 'custom');
      setField(p, 'window', input);
      submit(p);
      assert.equal(posts(p).length, 1, input);
      assert.equal(JSON.parse(posts(p)[0].body).markets.binance.strategies[0].window, expected);
      await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'));
      for (const invalid of ['-1h', '－１ 天', '++1h', '+-1h']) {
        setField(p, 'window', invalid); submit(p); assert.equal(posts(p).length, 1, invalid);
      }
    } finally { p.close(); }
  }
});

test('compat numeric text accepts fullwidth threshold percent ratio and structured duration', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-number' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    const amount = cards(p)[0].querySelector('[data-duration-value="window"]');
    setInput(p, `#${amount.id}`, ' ２ ． ５ ');
    setField(p, 'threshold_percent', ' ５ ． ２ ５ ％ ');
    setField(p, 'reset_ratio', ' ０ ． ８ ');
    assert.equal(field(p, 'threshold_percent').value, ' ５ ． ２ ５ ％ ', 'browser must not erase before parsing');
    submit(p);
    await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'), 'compatible numbers saved');
    const strategy = JSON.parse(posts(p)[0].body).markets.binance.strategies[0];
    assert.equal(strategy.window, '2.5h'); assert.equal(strategy.threshold_percent, 5.25); assert.equal(strategy.reset_ratio, 0.8);
    for (const [name, value] of [['threshold_percent', ' '], ['threshold_percent', '5%%'], ['threshold_percent', '5%foo'], ['threshold_percent', '0x10'], ['threshold_percent', 'Infinity'], ['threshold_percent', '5px'], ['reset_ratio', '0.8%'], ['reset_ratio', '']]) {
      const before = field(p, name).value; setField(p, name, value); submit(p);
      assert.equal(posts(p).length, 1, `${name}=${value}`); setField(p, name, before);
    }
    const nextAmount = cards(p)[0].querySelector('[data-duration-value="window"]');
    for (const invalid of [' ', '2oops', '2%', 'Infinity']) {
      setInput(p, `#${nextAmount.id}`, invalid); submit(p); assert.equal(posts(p).length, 1, invalid);
    }
  } finally { p.close(); }
});

test('compat structured durations expand signed exponents without rounding and reject invalid amounts', async () => {
  for (const [input, expected] of [['1e1', '10h'], ['＋１', '1h'], ['1.25e-1', '0.125h'], ['10000000000000001e-15', '10.000000000000001h'], ['1.0000000000000001e1', '10.000000000000001h']]) {
    let stored = populated(); stored.markets.binance.strategies[0].window = '2h';
    const p = await authenticatedPage(call => {
      if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-expanded' }; return { status: 200, body: { revision: stored.revision } }; }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p);
      const amount = cards(p)[0].querySelector('[data-duration-value="window"]');
      setInput(p, `#${amount.id}`, input);
      assert.equal(field(p, 'window').value, expected, input);
      submit(p); assert.equal(posts(p).length, 1, input);
      assert.equal(JSON.parse(posts(p)[0].body).markets.binance.strategies[0].window, expected);
      await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'));
      for (const invalid of ['-1', '－１', '-1e1', '1e9999', '1e300', '1e-9999', '1'.repeat(513)]) {
        const next = cards(p)[0].querySelector('[data-duration-value="window"]');
        const unit = cards(p)[0].querySelector('[data-duration-unit="window"]');
        setInput(p, `#${unit.id}`, 'h'); setInput(p, `#${next.id}`, invalid);
        submit(p); assert.equal(posts(p).length, 1, invalid);
      }
    } finally { p.close(); }
  }
});

test('compat structured cooldown rejects duration overflow and preserves exact exponent nanoseconds', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-exact' }; stored.markets.binance.strategies[0].cooldown = '2777h46m40.000000001s'; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    const amount = cards(p)[0].querySelector('[data-duration-value="cooldown"]');
    const unit = cards(p)[0].querySelector('[data-duration-unit="cooldown"]');
    setInput(p, `#${amount.id}`, '1e300'); submit(p);
    assert.equal(posts(p).length, 0, 'finite Number can still overflow Go duration');
    setInput(p, `#${unit.id}`, 's'); setInput(p, `#${amount.id}`, '10000000000000001e-9');
    assert.equal(field(p, 'cooldown').value, '10000000.000000001s');
    submit(p); assert.equal(posts(p).length, 1);
    await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'));
    assert.equal(JSON.parse(posts(p)[0].body).markets.binance.strategies[0].cooldown, '10000000.000000001s');
  } finally { p.close(); }
});

test('compat symbol aliases from readback remain canonical without altering sensitive inputs', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      const body = JSON.parse(call.body);
      stored = { ...stored, ...body, revision: 'rev-sensitive', webhook_configured: true, alpaca_configured: true };
      stored.markets.binance.symbols = ['ｓｏｌ ／ ｕｓｄｔ', 'sol-usdt'];
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    setInput(p, '#binance-symbols', 'solusdt');
    setField(p, 'id', 'Case_ID');
    setInput(p, '#webhook-url', 'https://fixture.test/CasePath?Token=Ab_C');
    setInput(p, '#webhook-headers', '{"X-Case":" Ab C ｘ "}');
    setInput(p, '#alpaca-key', ' KeY Ab ｘ '); setInput(p, '#alpaca-secret', ' SeCr Et ｘ ');
    submit(p);
    await waitFor(() => posts(p).length && !p.document.querySelector('#settings-fields').disabled);
    const sent = JSON.parse(posts(p)[0].body);
    assert.equal(sent.webhook_url, 'https://fixture.test/CasePath?Token=Ab_C');
    assert.deepEqual(sent.webhook_headers, { 'X-Case': ' Ab C ｘ ' });
    assert.equal(sent.alpaca_key, ' KeY Ab ｘ '); assert.equal(sent.alpaca_secret, ' SeCr Et ｘ ');
    assert.equal(sent.markets.binance.strategies[0].id, 'Case_ID');
    assert.match(p.document.querySelector('#save-message').textContent, /配置已保存/);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'SOLUSDT');
    assert.match(p.document.querySelector('#dirty-label').textContent, /已同步/);
  } finally { p.close(); }
});

test('compat bulk keeps complete quotes separate and never guesses concatenated codes', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    setInput(p, '#binance-batch-input', 'btcusdt ethusdt;btc usdt eth usdt;BTCUSDT BTC;ＢＮＢ　／　ＵＳＤＴ;sol - usdt;BTCUSDTETHUSDT');
    p.document.querySelector('#binance-batch-add').click();
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT\nBTC\nBNBUSDT\nSOLUSDT\nBTCUSDTETHUSDT');
    for (const invalid of ['BAD$', '<script>', '币', 'A'.repeat(33), 'BTCUSDT;ETH@USDT']) {
      const before = p.document.querySelector('#binance-symbols').value;
      setInput(p, '#binance-batch-input', invalid); p.document.querySelector('#binance-batch-add').click();
      assert.equal(p.document.querySelector('#binance-symbols').value, before, invalid);
    }
  } finally { p.close(); }
});

test('compat duration errors explain unsupported day mixtures and input hints explain normalization', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    setField(p, 'window', '1 天 2 小时'); submit(p);
    assert.equal(posts(p).length, 0);
    assert.match(p.document.querySelector('#save-message').textContent, /天.*混合|混合.*天/);
    assert.doesNotMatch(p.document.body.textContent, /不转换大小写|不自动转换|不会自动修改|完整大写|保持大小写与代码原样/);
    assert.match(p.document.querySelector('#binance-symbols-hint').textContent, /合并|重复/);
  } finally { p.close(); }
});

test('v3 same-window aggregation prefers valid observations independent of result order for display and sorting', async () => {
  for (const reverse of [false, true]) {
    const initial = populated(); initial.markets.binance.symbols.push('ETHUSDT');
    initial.markets.binance.strategies.push({ ...realStrategy(), id: 's2', anchor_tolerance: '5m' });
    const btc = [
      { market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'stale', price: 125 },
      { market: 'binance', symbol: 'BTCUSDT', window: '1h0m0s', status: 'observed', price: 125, anchor_price: 100, change_percent: 25 }
    ];
    const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [
      ...(reverse ? btc.reverse() : btc),
      { market: 'binance', symbol: 'ETHUSDT', window: '1h', status: 'observed', price: 110, anchor_price: 100, change_percent: 10 }
    ] } } : undefined, initial);
    try {
      await loaded(p); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      const row = p.document.querySelector('[data-symbol="BTCUSDT"]');
      assert.equal(row.querySelector('td[data-column="change"]').textContent, '+25%', `reverse=${reverse}`);
      assert.match(row.querySelector('.row-status').textContent, /过期/, 'valid numeric observation must not hide a current strategy error');
      assert.ok(row.querySelector('.row-status').classList.contains('degraded'));
      const rows = () => [...p.document.querySelectorAll('#watch-table tbody tr')].map(row => row.dataset.symbol);
      p.document.querySelector('[data-sort="change:0"]').click();
      assert.deepEqual(rows(), ['ETHUSDT', 'BTCUSDT']);
      p.document.querySelector('[data-sort="change:0"]').click();
      assert.deepEqual(rows(), ['BTCUSDT', 'ETHUSDT']);
    } finally { p.close(); }
  }
});

test('v3 conflicting valid same-window references are explicit and never numerically sorted', async () => {
  for (const reverse of [false, true]) {
    const initial = populated(); initial.markets.binance.symbols.push('ETHUSDT');
    initial.markets.binance.strategies.push({ ...realStrategy(), id: 's2', anchor_tolerance: '5m' });
    const btc = [
      { market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 125, anchor_price: 100, change_percent: 25 },
      { market: 'binance', symbol: 'BTCUSDT', window: '60m', status: 'triggered', price: 125, anchor_price: 120, change_percent: 4.1666666667 }
    ];
    const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [
      ...(reverse ? btc.reverse() : btc),
      { market: 'binance', symbol: 'ETHUSDT', window: '1h', status: 'observed', price: 110, anchor_price: 100, change_percent: 10 }
    ] } } : undefined, initial);
    try {
      await loaded(p); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      const row = p.document.querySelector('[data-symbol="BTCUSDT"]');
      assert.match(row.querySelector('td[data-column="change"]').textContent, /多参考|参考不一致/, `reverse=${reverse}`);
      assert.match(row.querySelector('.row-status').textContent, /多参考|参考不一致/);
      assert.match(row.querySelector('.row-status').textContent, /达到阈值/);
      assert.ok(row.querySelector('.row-status').classList.contains('degraded'));
      for (let direction = 0; direction < 2; direction++) {
        p.document.querySelector('[data-sort="change:0"]').click();
        assert.deepEqual([...p.document.querySelectorAll('#watch-table tbody tr')].map(row => row.dataset.symbol), ['ETHUSDT', 'BTCUSDT']);
      }
    } finally { p.close(); }
  }
});

test('v3 verified POST GET window save discards old triggered state and ignores retired windows on refresh', async () => {
  let stored = populated(); let fresh = false;
  const old = { market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'triggered', price: 125, anchor_price: 100, change_percent: 25 };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-window' };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/status') return { status: 200, body: { ...status(), last_results: fresh ? [old, { ...old, window: '168h0m0s', status: 'warming_up', anchor_price: undefined, change_percent: undefined }] : [old] } };
  }, stored);
  try {
    await loaded(p); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.match(p.document.querySelector('.row-status').textContent, /达到阈值/);
    cards(p)[0].querySelector('[data-window-preset="7d"]').click();
    submit(p);
    await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'), 'verified save');
    assert.equal(posts(p).length, 1);
    assert.equal(JSON.parse(posts(p)[0].body).markets.binance.strategies[0].window, '7d');
    const postIndex = p.calls.indexOf(posts(p)[0]);
    assert.ok(p.calls.slice(postIndex + 1).some(call => call.url === '/api/settings' && call.method === 'GET'), 'POST was read back');
    assert.match(p.document.querySelector('[data-sort="change:0"]').textContent, /7 天/);
    assert.match(p.document.querySelector('.row-status').textContent, /待采集/);
    assert.doesNotMatch(p.document.querySelector('.row-status').textContent, /达到阈值/);
    assert.equal(p.document.querySelector('td[data-column="price"]').textContent, '—');
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.doesNotMatch(p.document.querySelector('.row-status').textContent, /达到阈值/);
    assert.match(p.document.querySelector('.row-status').textContent, /待采集/);
    fresh = true;
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.match(p.document.querySelector('.row-status').textContent, /等待历史参考价/);
    assert.doesNotMatch(p.document.querySelector('.row-status').textContent, /达到阈值/);
  } finally { p.close(); }
});

test('v3 verified same-window threshold or ID save invalidates cached status but later polling preserves dirty editor', async () => {
  for (const [name, value] of [['threshold_percent', '8'], ['id', 'replacement']]) {
    let stored = populated(); let fresh = false;
    const p = await authenticatedPage(call => {
      if (call.url === '/api/settings' && call.method === 'POST') {
        stored = { ...stored, ...JSON.parse(call.body), revision: `rev-${name}` };
        return { status: 200, body: { revision: stored.revision } };
      }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
      if (call.url === '/api/status') return { status: 200, body: { ...status(), last_results: [{ market: 'binance', symbol: 'BTCUSDT', window: '1h', status: fresh ? 'observed' : 'triggered', price: 125, anchor_price: 100, change_percent: 25 }] } };
    }, stored);
    try {
      await loaded(p); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      assert.match(p.document.querySelector('.row-status').textContent, /达到阈值/, 'initial status remains visible');
      setField(p, name, value); submit(p);
      await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'));
      assert.equal(posts(p).length, 1);
      assert.match(p.document.querySelector('.row-status').textContent, /待采集/, name);
      assert.doesNotMatch(p.document.querySelector('.row-status').textContent, /达到阈值/);
      const card = cards(p)[0];
      setField(p, 'threshold_percent', '9');
      fresh = true; p.document.querySelector('#refresh-status').click();
      await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      assert.match(p.document.querySelector('.row-status').textContent, /已观察/);
      assert.equal(cards(p)[0], card);
      assert.equal(field(p, 'threshold_percent').value, '9');
      assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    } finally { p.close(); }
  }
});

test('v3 delayed pre-save status is rejected after same-window revision change and polling resumes', async () => {
  let stored = populated(); let statusReads = 0; let resolveOld; let resolveReplacement;
  const old = { market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'triggered', price: 125, anchor_price: 100, change_percent: 25 };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-2' };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/status') {
      statusReads++;
      if (statusReads === 2) return new Promise(resolve => { resolveOld = resolve; });
      if (statusReads === 3) return new Promise(resolve => { resolveReplacement = resolve; });
      return { status: 200, body: { ...status(), last_results: [statusReads === 1 ? old : { ...old, status: 'observed', price: 102, change_percent: 2 }] } };
    }
  }, stored);
  try {
    await loaded(p); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-1/);
    assert.match(p.document.querySelector('.row-status').textContent, /达到阈值/);
    // Accelerate only the real application's next polling timer, not its callback.
    const setTimeout = p.window.setTimeout.bind(p.window);
    p.window.setTimeout = (callback, delay, ...args) => setTimeout(callback, delay === 5000 ? 100 : delay, ...args);
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => statusReads === 2, 'delayed pre-save request');
    assert.equal(p.document.querySelector('#refresh-status').disabled, true);
    setField(p, 'threshold_percent', '30'); submit(p);
    await waitFor(() => p.document.querySelector('#save-message').classList.contains('success'), 'verified rev-2 save');
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-2/);
    assert.equal(JSON.parse(posts(p)[0].body).markets.binance.strategies[0].window, '1h');
    assert.equal(JSON.parse(posts(p)[0].body).markets.binance.strategies[0].threshold_percent, 30);
    const postIndex = p.calls.indexOf(posts(p)[0]);
    assert.ok(p.calls.slice(postIndex + 1).some(call => call.url === '/api/settings' && call.method === 'GET'));
    assert.match(p.document.querySelector('.row-status').textContent, /待采集/);
    const card = cards(p)[0];
    setField(p, 'threshold_percent', '31');
    setInput(p, '#webhook-url', 'https://fixture.test/unsaved');
    card.querySelector('details').open = true;
    field(p, 'threshold_percent').focus();
    const focused = p.document.activeElement;
    resolveOld({ status: 200, body: { ...status(), last_results: [old] } });
    await waitFor(() => statusReads === 3, 'replacement request started and held');
    assert.match(p.document.querySelector('.row-status').textContent, /待采集/, 'old revision must not reinstate triggered state');
    assert.equal(p.document.querySelector('td[data-column="price"]').textContent, '—');
    assert.equal(cards(p)[0], card);
    assert.equal(field(p, 'threshold_percent').value, '31');
    assert.equal(p.document.activeElement, focused);
    assert.equal(card.querySelector('details').open, true);
    assert.equal(p.document.querySelector('#webhook-url').value, 'https://fixture.test/unsaved');
    assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    resolveReplacement({ status: 200, body: { ...status(), last_results: [{ ...old, status: 'observed', price: 102, change_percent: 2 }] } });
    await waitFor(() => /已观察/.test(p.document.querySelector('.row-status').textContent), 'automatic polling resumes');
    assert.equal(cards(p)[0], card);
    assert.equal(field(p, 'threshold_percent').value, '31');
    assert.equal(p.document.activeElement, focused);
    assert.equal(card.querySelector('details').open, true);
    assert.equal(p.document.querySelector('#webhook-url').value, 'https://fixture.test/unsaved');
    assert.equal(p.document.querySelector('#refresh-status').disabled, false);
    assert.equal(p.document.querySelector('#save-button').disabled, false);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});

test('v3 watch table formats percentages for scanning without erasing tiny signed moves', async () => {
 const initial=populated();initial.markets.binance.symbols.push('ETHUSDT');
 const p=await authenticatedPage(call=>call.url==='/api/status'?{status:200,body:{...status(),last_results:[
  {market:'binance',symbol:'BTCUSDT',window:'1h',status:'observed',price:100,anchor_price:99,change_percent:0.1201258623},
  {market:'binance',symbol:'ETHUSDT',window:'1h',status:'observed',price:100,anchor_price:100,change_percent:-0.004}
 ]}}:undefined,initial);
 try {await loaded(p);await waitFor(()=>!p.document.querySelector('#refresh-status').disabled,'status complete');
 assert.equal(p.document.querySelector('[data-symbol="BTCUSDT"] td[data-column="change"]').textContent,'+0.12%');
 assert.equal(p.document.querySelector('[data-symbol="ETHUSDT"] td[data-column="change"]').textContent,'-<0.01%');
 }finally{p.close();}
});

test('v3 Go-normalized whole durations use friendly controls without dirtying saved tokens', async () => {
  const initial=populated();initial.poll_interval='30s';
  initial.markets.binance.strategies[0].window='24h0m0s';
  initial.markets.binance.strategies[0].cooldown='1h0m0s';
  initial.markets.binance.strategies[0].anchor_tolerance='2m0s';
  const p=await authenticatedPage(()=>undefined,initial);
  try {await loaded(p);const card=cards(p)[0];
    assert.equal(card.querySelector('[data-duration-unit="window"]').value,'d');
    assert.equal(card.querySelector('[data-duration-value="window"]').value,'1');
    assert.equal(card.querySelector('[data-duration-unit="cooldown"]').value,'h');
    assert.equal(card.querySelector('[data-duration-unit="anchor_tolerance"]').value,'m');
    assert.equal(field(p,'window').value,'24h0m0s','loading must not rewrite source');
    assert.equal(field(p,'window').hidden,true);
    assert.match(p.document.querySelector('#dirty-label').textContent,/已同步/);
  }finally{p.close();}
});

test('v3 tabs and market switch preserve one global draft without confirmation', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    const tab = name => p.document.querySelector(`[data-tab="${name}"]`);
    assert.ok(tab('monitor'), 'monitor is a real default tab');
    assert.equal(tab('monitor').getAttribute('aria-selected'), 'true');
    assert.equal(p.document.querySelector('#monitor-panel').hidden, false);
    assert.equal(p.document.querySelector('#runtime-section').hidden, true);
    let confirmations = 0;
    p.window.confirm = () => { confirmations++; return false; };
    setInput(p, '#binance-symbols', 'BTCUSDT ETHUSDT');
    tab('strategies').click();
    const card = cards(p)[0];
    setField(p, 'threshold_percent', '6.5');
    p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.equal(p.document.querySelector('#binance-section').hidden, true);
    assert.equal(p.document.querySelector('#alpaca-section').hidden, false);
    tab('connections').click();
    assert.equal(p.document.querySelector('#runtime-section').hidden, true);
    p.document.querySelector('#runtime-toggle').click();
    assert.equal(p.document.querySelector('#runtime-section').hidden, false);
    setInput(p, '#webhook-url', 'https://fixture.test/draft');
    tab('monitor').click();
    p.document.querySelector('[data-market-switch="binance"]').click();
    assert.equal(cards(p)[0], card);
    assert.equal(field(p, 'threshold_percent').value, '6.5');
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT ETHUSDT');
    assert.equal(p.document.querySelector('#webhook-url').value, 'https://fixture.test/draft');
    assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    assert.equal(confirmations, 0);
    await waitFor(() => !p.document.querySelector('#binance-catalog-refresh').disabled);
  } finally { p.close(); }
});

test('v3 quick add Enter remove and atomic batch merge canonical duplicates', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    const add = p.document.querySelector('#binance-add-symbol');
    assert.ok(add, 'quick add input exists on monitor');
    assert.ok(add.closest('#monitor-panel'));
    assert.equal(p.document.querySelector('#binance-symbols').closest('details').open, false);
    setInput(p, '#binance-add-symbol', 'ETHUSDT');
    add.dispatchEvent(new p.window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    await waitFor(() => p.document.querySelector('#binance-symbols').value === 'BTCUSDT\nETHUSDT');
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled);
    setInput(p, '#binance-add-symbol', 'ETHUSDT');
    p.document.querySelector('#binance-add-button').click();
    assert.match(p.document.querySelector('#binance-symbol-message').textContent, /重复/);
    setInput(p, '#binance-add-symbol', 'ethusdt');
    p.document.querySelector('#binance-add-button').click();
    assert.equal(add.value, '', 'canonical duplicate is merged, not rejected');
    assert.match(p.document.querySelector('#binance-symbol-message').textContent, /重复|合并/);
    setInput(p, '#binance-batch-input', 'SOLUSDT，BNBUSDT BAD$');
    p.document.querySelector('#binance-batch-add').click();
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT', 'whole invalid batch rejected');
    setInput(p, '#binance-batch-input', 'SOLUSDT，BNBUSDT BTCUSDT');
    p.document.querySelector('#binance-batch-add').click();
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT\nSOLUSDT\nBNBUSDT');
    p.document.querySelector('[data-remove-symbol="ETHUSDT"]').click();
    assert.match(p.document.querySelector('#binance-symbol-message').textContent, /完整列表.*草稿/);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT\nETHUSDT\nSOLUSDT\nBNBUSDT');
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('v3 table maps saved symbols to real multi-window data without inventing draft prices', async () => {
  const initial = populated();
  initial.markets.binance.symbols.push('ETHUSDT');
  initial.markets.binance.strategies.push({ ...realStrategy(), id: 's2', window: '7d' });
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [
    { market: 'binance', symbol: 'BTCUSDT', window: '1h0m0s', status: 'observed', price: 100, anchor_price: 100 },
    { market: 'binance', symbol: 'BTCUSDT', window: '168h0m0s', status: 'stale', price: 100, anchor_price: 99 },
    { market: 'alpaca', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 999, anchor_price: 999 }
  ] } } : undefined, initial);
  try {
    await loaded(p);
    await waitFor(() => p.document.querySelector('#watch-table tbody tr'), 'table rows');
    const rows = p.document.querySelectorAll('#watch-table tbody tr');
    assert.equal(rows.length, 2);
    assert.equal(rows[0].dataset.symbol, 'BTCUSDT');
    assert.equal(rows[0].querySelector('td[data-column="price"]').textContent, '100');
    assert.equal(rows[0].querySelectorAll('td[data-column="change"]').length, 2);
    assert.equal(rows[0].querySelector('td[data-column="change"]').textContent, '0%');
    assert.match(rows[0].textContent, /过期/);
    assert.match(rows[1].textContent, /待采集/);
    assert.equal(rows[1].querySelector('td[data-column="price"]').textContent, '—');
    setInput(p, '#binance-symbols', 'BTCUSDT ETHUSDT SOLUSDT');
    assert.equal(p.document.querySelectorAll('#watch-table tbody tr').length, 2, 'unsaved additions do not look monitored');
    assert.match(p.document.querySelector('#watch-draft-note').textContent, /草稿|保存/);
    setInput(p, '#binance-symbols', 'ETHUSDT SOLUSDT');
    assert.match(p.document.querySelector('#watch-table tbody tr').textContent, /待移除/);
  } finally { p.close(); }
});

test('v3 table search and numeric sorting filter saved rows without editing draft', async () => {
  const initial = populated(); initial.markets.binance.symbols.push('ETHUSDT', 'SOLUSDT');
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [
    { market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 9, anchor_price: 10, change_percent: -10 },
    { market: 'binance', symbol: 'ETHUSDT', window: '1h', status: 'observed', price: 100, anchor_price: 50, change_percent: 100 }
  ] } } : undefined, initial);
  try {
    await loaded(p);
    assert.ok(p.document.querySelector('#watch-search'), 'search exists');
    const rows = () => [...p.document.querySelectorAll('#watch-table tbody tr')].map(row => row.dataset.symbol);
    p.document.querySelector('[data-sort="price"]').click();
    assert.deepEqual(rows(), ['BTCUSDT', 'ETHUSDT', 'SOLUSDT']);
    p.document.querySelector('[data-sort="price"]').click();
    assert.deepEqual(rows(), ['ETHUSDT', 'BTCUSDT', 'SOLUSDT'], 'missing numbers always last');
    p.document.querySelector('[data-sort="change:0"]').click();
    assert.deepEqual(rows(), ['BTCUSDT', 'ETHUSDT', 'SOLUSDT']);
    setInput(p, '#watch-search', 'eth');
    assert.deepEqual(rows(), ['ETHUSDT']);
    assert.match(p.document.querySelector('#dirty-label').textContent, /已同步/);
    setInput(p, '#watch-search', 'NO-MATCH');
    assert.match(p.document.querySelector('#watch-empty').textContent, /没有匹配/);
    assert.equal(p.document.querySelector('#watch-empty').hidden, false);
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('v3 strategy has hidden technical ID and simple duration controls preserve custom precision', async () => {
  const initial = populated();
  initial.markets.binance.strategies[0].window = '1h30m0.000000001s';
  const p = await authenticatedPage(() => undefined, initial);
  try {
    await loaded(p);
    const card = cards(p)[0];
    assert.ok(field(p, 'id').closest('details'), 'ID is technical detail, not primary input');
    assert.equal(field(p, 'id').closest('details').open, false);
    const unit = card.querySelector('[data-duration-unit="window"]');
    assert.ok(unit, 'structured duration control exists');
    assert.equal(unit.value, 'custom');
    assert.equal(field(p, 'window').value, '1h30m0.000000001s');
    assert.match(p.document.querySelector('#dirty-label').textContent, /已同步/);
    setInput(p, `#${unit.id}`, 'h');
    const amount = card.querySelector('[data-duration-value="window"]');
    setInput(p, `#${amount.id}`, '2.5');
    assert.equal(field(p, 'window').value, '2.5h');
    card.querySelector('[data-window-preset="1h"]').click();
    assert.equal(field(p, 'window').value, '1h');
    assert.equal(amount.value, '1');
    assert.equal(unit.value, 'h');
    assert.match(card.querySelector('[data-role="strategy-summary"]').textContent, /过去.*1.*小时.*5%.*最短.*1.*小时/);
    p.document.querySelector('#add-alpaca-strategy').click();
    assert.notEqual(p.document.activeElement, field(p, 'id', 'alpaca'), 'new rule does not focus advanced ID');
    assert.equal(field(p, 'window', 'alpaca').value, '1h');
    assert.equal(field(p, 'window').value, '1h');
  } finally { p.close(); }
});

test('v3 offline table degrades visibly while refresh preserves active editor tab and filter', async () => {
  let offline = false;
  const p = await authenticatedPage(call => {
    if (call.url !== '/api/status') return;
    if (offline) throw new Error('fixture offline');
    return { status: 200, body: { ...status(), last_results: [{ market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 10, anchor_price: 10 }] } };
  }, populated());
  try {
    await loaded(p);
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled, 'status complete');
    setInput(p, '#watch-search', 'BTC');
    p.document.querySelector('[data-tab="strategies"]').click();
    const card = cards(p)[0]; card.querySelector('details').open = true;
    field(p, 'threshold_percent').focus();
    const focused = p.document.activeElement;
    offline = true;
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#status-message').hidden, 'offline warning');
    assert.match(p.document.querySelector('#watch-table tbody tr .row-status').textContent, /离线|上次/);
    assert.equal(p.document.activeElement, focused);
    assert.equal(cards(p)[0], card);
    assert.equal(card.querySelector('details').open, true);
    assert.equal(p.document.querySelector('[data-tab="strategies"]').getAttribute('aria-selected'), 'true');
    assert.equal(p.document.querySelector('#watch-search').value, 'BTC');
  } finally { p.close(); }
});

test('v3 discard is global and cancelled discard preserves all market drafts', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    setInput(p, '#binance-symbols', 'BTCUSDT ETHUSDT');
    p.document.querySelector('[data-tab="strategies"]').click();
    setField(p, 'threshold_percent', '8.5');
    assert.match(p.document.querySelector('#reload-button').textContent, /放弃/);
    p.window.confirm = () => false; p.document.querySelector('#reload-button').click();
    assert.equal(field(p, 'threshold_percent').value, '8.5');
    p.window.confirm = () => true; p.document.querySelector('#reload-button').click();
    await waitFor(() => field(p, 'threshold_percent').value === '5', 'discard readback');
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT');
    assert.equal(p.document.querySelector('[data-tab="strategies"]').getAttribute('aria-selected'), 'true');
    assert.equal(p.document.querySelector('#save-button').disabled, true);
  } finally { p.close(); }
});

test('v3 validation reveals the relevant market tab and raw custom duration error', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    setField(p, 'window', '59s');
    submit(p);
    assert.equal(p.document.querySelector('[data-tab="strategies"]').getAttribute('aria-selected'), 'true');
    assert.equal(p.document.querySelector('#binance-section').hidden, false);
    assert.equal(field(p, 'window').hidden, false);
    assert.equal(p.document.activeElement, field(p, 'window'));
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('v3 compact workbench has scoped table scrolling and touch-sized controls', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    assert.equal(p.window.getComputedStyle(p.document.querySelector('.table-scroll')).overflowX, 'auto');
    assert.ok(Number.parseFloat(p.window.getComputedStyle(p.document.querySelector('.section-nav button')).minHeight) >= 44, 'navigation maintains at least a 44px touch target');
    assert.equal(p.window.getComputedStyle(p.document.querySelector('.sort-button')).minHeight, '44px');
    setInput(p, '#binance-symbols', 'BTCUSDT ETHUSDT');
    assert.equal(p.window.getComputedStyle(p.document.querySelector('.symbol-remove')).minHeight, '44px');
    assert.equal(p.window.getComputedStyle(p.document.querySelector('.duration-editor')).display, 'grid');
    assert.equal(p.document.querySelectorAll('[style], [onclick]').length, 0);
  } finally { p.close(); }
});

test('v3 custom duration typing never hides the active raw editor mid-entry', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    p.document.querySelector('[data-tab="strategies"]').click();
    const raw = field(p, 'window');
    const unit = cards(p)[0].querySelector('[data-duration-unit="window"]');
    setInput(p, `#${unit.id}`, 'custom'); raw.focus();
    setInput(p, `#${raw.id}`, '1h');
    assert.equal(raw.hidden, false, 'typing a valid prefix must not replace the editor');
    setInput(p, `#${raw.id}`, '1h30m0.000000001s');
    assert.equal(p.document.activeElement, raw);
    assert.equal(raw.value, '1h30m0.000000001s');
  } finally { p.close(); }
});

test('v3 polling has number and unit controls without rewriting an existing compound interval', async () => {
  const initial = populated(); initial.poll_interval = '1m0.1s0.2s';
  const p = await authenticatedPage(() => undefined, initial);
  try {
    await loaded(p);
    const unit = p.document.querySelector('[data-duration-unit="poll_interval"]');
    assert.ok(unit, 'poll interval uses accessible duration editor');
    assert.equal(unit.value, 'custom');
    assert.equal(p.document.querySelector('#poll-interval').value, '1m0.1s0.2s');
    assert.match(p.document.querySelector('#dirty-label').textContent, /已同步/);
    setInput(p, `#${unit.id}`, 's');
    const amount = p.document.querySelector('[data-duration-value="poll_interval"]');
    setInput(p, `#${amount.id}`, '45');
    assert.equal(p.document.querySelector('#poll-interval').value, '45s');
  } finally { p.close(); }
});

test('v3 saved symbols stay in table while chips show only unsaved additions', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    assert.equal(p.document.querySelector('#binance-draft-symbols').children.length, 0, 'avoid a second duplicate watchlist above table');
    setInput(p, '#binance-symbols', 'BTCUSDT ETHUSDT');
    assert.match(p.document.querySelector('#binance-draft-symbols').textContent, /ETHUSDT.*待添加/);
    assert.doesNotMatch(p.document.querySelector('#binance-draft-symbols').textContent, /BTCUSDT/);
    p.document.querySelector('#binance-draft-symbols [data-remove-symbol="ETHUSDT"]').click();
    assert.equal(p.document.querySelector('#binance-draft-symbols').children.length, 0);
  } finally { p.close(); }
});

test('v3 table never infers zero from non-finite prices and flags missing configured windows', async () => {
  const initial = populated(); initial.markets.binance.strategies.push({ ...realStrategy(), id: 's2', window: '7d' });
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [
    { market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: Infinity, anchor_price: 10 }
  ] } } : undefined, initial);
  try {
    await loaded(p);
    const row = p.document.querySelector('#watch-table tbody tr');
    assert.equal(row.querySelector('td[data-column="change"]').textContent, '—');
    assert.match(row.querySelector('.row-status').textContent, /待采集/);
  } finally { p.close(); }
});

test('v3 status refresh preserves focus on the active sort control', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled, 'initial status');
    const sort = p.document.querySelector('[data-sort="price"]'); sort.focus();
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled, 'refreshed status');
    assert.equal(p.document.activeElement.dataset.sort, 'price');
  } finally { p.close(); }
});

test('empty pools allow live idle without a webhook and still confirm mode explicitly', async () => {
  let stored = settings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-idle' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    let confirmations = 0;
    p.window.confirm = () => { confirmations++; return true; };
    setInput(p, '#dry-run', false);
    submit(p);
    await waitFor(() => posts(p).length > 0, 'empty live idle can be saved without unused webhook');
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled, 'verified idle save');
    assert.equal(posts(p).length, 1);
    assert.equal(confirmations, 1);
    assert.equal(stored.dry_run, false);
    assert.deepEqual(stored.markets, settings().markets);
    assert.match(p.document.querySelector('#save-message').textContent, /配置已保存/);
  } finally { p.close(); }
});

test('accepted credential update with missing configured flag cannot claim verified success', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, revision: 'rev-secret' }; return { status: 200, body: { revision: 'rev-secret' } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    setInput(p, '#webhook-url', 'https://fixture.test/new-secret');
    submit(p);
    await waitFor(() => posts(p).length && !p.document.querySelector('#settings-fields').disabled, 'credential readback complete');
    assert.equal(p.document.querySelector('#webhook-url').value, '', 'accepted write still clears secret');
    assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
    assert.match(p.document.querySelector('#save-message').textContent, /凭据|核对/);
    assert.equal(p.document.querySelector('#save-button').disabled, true);
  } finally { p.close(); }
});

test('malformed grouped reload cannot replace an existing dirty form', async () => {
  let malformed = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && malformed) return { status: 200, body: { ...populated(), revision: 'rev-bad', markets: { binance: { symbols: ['ETHUSDT'], strategies: [{ id: 'incomplete' }] }, alpaca: { symbols: [], strategies: [] } } } };
  }, populated());
  try {
    await loaded(p);
    setInput(p, '#binance-symbols', 'BTCUSDT,SOLUSDT');
    setField(p, 'threshold_percent', '6.5');
    const card = cards(p)[0];
    malformed = true;
    p.document.querySelector('#reload-button').click();
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled, 'malformed reload complete');
    assert.equal(cards(p)[0], card);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT,SOLUSDT');
    assert.equal(field(p, 'threshold_percent').value, '6.5');
    assert.match(p.document.querySelector('#save-message').textContent, /格式/);
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-1/);
  } finally { p.close(); }
});

test('uncertain POST failure locks retry and retains unsaved market arrays and credentials', async () => {
  let failure = 'network';
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      if (failure === 'network') throw new Error('fixture connection dropped');
      return { status: 503, body: { error: '服务暂不可用' } };
    }
  }, populated());
  try {
    await loaded(p);
    setInput(p, '#binance-symbols', 'BTCUSDT SOLUSDT');
    setInput(p, '#webhook-url', 'https://fixture.test/unsaved-secret');
    submit(p);
    await waitFor(() => !p.document.querySelector('#conflict-reload').hidden, 'uncertain save locks');
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT SOLUSDT');
    assert.equal(p.document.querySelector('#webhook-url').value, 'https://fixture.test/unsaved-secret');
    assert.match(p.document.querySelector('#save-message').textContent, /不能确认.*是否已保存/);
    submit(p);
    assert.equal(posts(p).length, 1);
    p.document.querySelector('#conflict-reload').click();
    await waitFor(() => p.document.querySelector('#webhook-url').value === '', 'readback reload');
    failure = '503';
    setInput(p, '#poll-interval', '45s');
    submit(p);
    await waitFor(() => !p.document.querySelector('#conflict-reload').hidden, 'server failure locks');
    assert.equal(posts(p).length, 2);
    assert.equal(p.document.querySelector('#poll-interval').value, '45s');
  } finally { p.close(); }
});

test('readback comparison accepts server duration normalization without changing strategy values', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-normalized' };
      stored.poll_interval = '1m30s';
      const strategy = stored.markets.binance.strategies[0];
      strategy.window = '168h0m0s'; strategy.cooldown = '1h0m0s'; strategy.anchor_tolerance = '2m0s'; strategy.max_price_age = '2m0s';
      return { status: 200, body: { revision: 'rev-normalized' } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    setInput(p, '#poll-interval', '90s');
    setField(p, 'window', '7d');
    submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'normalized readback verified');
    assert.equal(field(p, 'window').value, '168h0m0s');
    assert.equal(field(p, 'threshold_percent').value, '5');
    assert.equal(p.document.querySelector('#save-button').disabled, true);
  } finally { p.close(); }
});

test('readback accepts compound fractional durations at Go nanosecond precision', async () => {
  for (const name of ['poll_interval', 'window', 'cooldown', 'anchor_tolerance', 'max_price_age']) {
    let stored = populated();
    const p = await authenticatedPage(call => {
      if (call.url === '/api/settings' && call.method === 'POST') {
        stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-fractional' };
        if (name === 'poll_interval') stored.poll_interval = '1m0.3s';
        else stored.markets.binance.strategies[0][name] = '1m0.3s';
        return { status: 200, body: { revision: stored.revision } };
      }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p);
      if (name === 'poll_interval') setInput(p, '#poll-interval', '1m0.1s0.2s');
      else setField(p, name, '1m0.1s0.2s');
      submit(p);
      await waitFor(() => posts(p).length && !p.document.querySelector('#settings-fields').disabled, `${name} readback complete`);
      const sent = JSON.parse(posts(p)[0].body);
      assert.equal(name === 'poll_interval' ? sent.poll_interval : sent.markets.binance.strategies[0][name], '1m0.1s0.2s', 'POST preserves the original duration');
      assert.match(p.document.querySelector('#save-message').textContent, /配置已保存/, `${name} is equivalent after Go normalization`);
      assert.equal(name === 'poll_interval' ? p.document.querySelector('#poll-interval').value : field(p, name).value, '1m0.3s');
      assert.equal(p.document.querySelector('#conflict-reload').hidden, true);
      assert.match(p.document.querySelector('#revision-label').textContent, /rev-fractional/);
      assert.deepEqual(p.consoleErrors, []);
    } finally { p.close(); }
  }
});

test('readback normalization preserves Go component truncation, unit aliases and large integers', async () => {
  // Canonical strings checked against time.ParseDuration and config's standalone-day conversion.
  const cases = [
    ['window', '1m0.6ns0.6ns', '1m0s'],
    ['window', '1m1.9ns', '1m0.000000001s'],
    ['window', '1m.001us', '1m0.000000001s'],
    ['window', '1m.001µs', '1m0.000000001s'],
    ['window', '1m.001μs', '1m0.000000001s'],
    ['poll_interval', '1m100ms200ms', '1m0.3s'],
    ['window', '.333333333333333333333333333333333h', '20m0s'],
    ['window', '1m0.00000000099999999999999999999s', '1m0.000000001s'],
    ['window', '1m0.99999999999999999999999999999ns', '1m0.000000001s'],
    ['window', '1.00000000000001d', '24h0m0s'],
    ['cooldown', '.00000000000001d', '0s'],
    ['cooldown', '0', '0s'],
    ['cooldown', '10000000000000001ns', '2777h46m40.000000001s'],
    ['cooldown', '2562047h47m16.854775807s', '2562047h47m16.854775807s']
  ];
  for (const [name, input, normalized] of cases) {
    let stored = populated();
    const p = await authenticatedPage(call => {
      if (call.url === '/api/settings' && call.method === 'POST') {
        stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-nanos' };
        if (name === 'poll_interval') stored.poll_interval = normalized;
        else stored.markets.binance.strategies[0][name] = normalized;
        return { status: 200, body: { revision: stored.revision } };
      }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p);
      if (name === 'poll_interval') setInput(p, '#poll-interval', input);
      else setField(p, name, input);
      submit(p);
      await waitFor(() => posts(p).length && !p.document.querySelector('#settings-fields').disabled, `${input} readback complete`);
      assert.match(p.document.querySelector('#save-message').textContent, /配置已保存/, `${input} normalizes to ${normalized}`);
      assert.equal(name === 'poll_interval' ? p.document.querySelector('#poll-interval').value : field(p, name).value, normalized);
      assert.equal(p.document.querySelector('#conflict-reload').hidden, true);
      assert.deepEqual(p.consoleErrors, []);
    } finally { p.close(); }
  }
});

test('readback rejects a one-nanosecond mismatch or invalid duration without discarding the draft', async () => {
  const cases = [
    ['poll_interval', '1m0.1s0.2s', '1m0.300000001s'],
    ['window', '1m0.1s0.2s', '1m0.300000001s'],
    ['cooldown', '10000000000000001ns', '2777h46m40s'],
    ['anchor_tolerance', '1m0.1s0.2s', '1m0.300000001s'],
    ['max_price_age', '1m0.1s0.2s', '1m0.300000001s'],
    ['window', '1m0.1s0.2s', '1d2h'],
    ['cooldown', '1h0m0s', '2562047h47m16.854775808s']
  ];
  for (const [name, input, readback] of cases) {
    let stored = populated();
    const p = await authenticatedPage(call => {
      if (call.url === '/api/settings' && call.method === 'POST') {
        stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-mismatch' };
        if (name === 'poll_interval') stored.poll_interval = readback;
        else stored.markets.binance.strategies[0][name] = readback;
        return { status: 200, body: { revision: stored.revision } };
      }
      if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    }, stored);
    try {
      await loaded(p);
      if (name === 'poll_interval') setInput(p, '#poll-interval', input);
      else setField(p, name, input);
      submit(p);
      await waitFor(() => posts(p).length && !p.document.querySelector('#settings-fields').disabled, `${name} mismatched readback complete`);
      assert.doesNotMatch(p.document.querySelector('#save-message').textContent, /配置已保存/);
      assert.match(p.document.querySelector('#save-message').textContent, /不一致/);
      assert.equal(name === 'poll_interval' ? p.document.querySelector('#poll-interval').value : field(p, name).value, input, 'unverified readback must not replace the draft');
      assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
      assert.equal(p.document.querySelector('#save-button').disabled, true);
      assert.deepEqual(p.consoleErrors, []);
    } finally { p.close(); }
  }
});

test('same-revision readback with different market arrays never claims save success or overwrites draft', async () => {
  let postComplete = false;
  const initial = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { postComplete = true; return { status: 200, body: { revision: 'rev-2', message: '配置已保存' } }; }
    if (call.url === '/api/settings' && call.method === 'GET' && postComplete) return { status: 200, body: { ...initial, revision: 'rev-2' } };
  }, initial);
  try {
    await loaded(p);
    setInput(p, '#binance-symbols', 'BTCUSDT,ETHUSDT');
    setField(p, 'threshold_percent', '9');
    submit(p);
    await waitFor(() => postComplete && !p.document.querySelector('#settings-fields').disabled, 'readback complete');
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT,ETHUSDT', 'draft survives mismatched readback');
    assert.equal(field(p, 'threshold_percent').value, '9');
    assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
    assert.equal(p.document.querySelector('#save-button').disabled, true);
    assert.match(p.document.querySelector('#save-message').textContent, /核对|不一致/);
  } finally { p.close(); }
});

test('status polling preserves both market editors, secrets, focus and advanced detail state', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled, 'initial status');
    setInput(p, '#binance-symbols', 'BTCUSDT ETHUSDT');
    p.document.querySelector('#add-alpaca-strategy').click();
    setField(p, 'threshold_percent', '1.23', 'alpaca');
    setInput(p, '#webhook-url', 'https://fixture.test/private-new');
    const stock = cards(p, 'alpaca')[0];
    stock.querySelector('details').open = true;
    field(p, 'threshold_percent', 'alpaca').focus();
    const focused = p.document.activeElement;
    const reads = p.calls.filter(call => call.url === '/api/settings').length;
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled, 'refreshed');
    assert.equal(cards(p, 'alpaca')[0], stock);
    assert.equal(p.document.activeElement, focused);
    assert.equal(stock.querySelector('details').open, true);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT ETHUSDT');
    assert.equal(field(p, 'threshold_percent', 'alpaca').value, '1.23');
    assert.equal(p.document.querySelector('#webhook-url').value, 'https://fixture.test/private-new');
    assert.equal(p.calls.filter(call => call.url === '/api/settings').length, reads);
  } finally { p.close(); }
});

test('valid day/compound windows, threshold and advanced fields validate even in empty templates', async () => {
  let stored = settings();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-template' }; return { status: 200, body: { revision: 'rev-template' } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  });
  try {
    await loaded(p);
    p.document.querySelector('#add-alpaca-strategy').click();
    const errors = [['window', '59s', /窗口/], ['window', '31d', /窗口/], ['window', '1d2h', /窗口/], ['threshold_percent', '0', /阈值/], ['threshold_percent', '-5', /阈值/], ['reset_ratio', '1', /布防/], ['cooldown', '-1s', /冷却/], ['anchor_tolerance', '0s', /偏差/], ['max_price_age', '0s', /有效期/]];
    for (const [name, value, expected] of errors) {
      const before = field(p, name, 'alpaca').value;
      setField(p, name, value, 'alpaca');
      submit(p);
      assert.equal(posts(p).length, 0, `${name}=${value} rejected`);
      assert.match(p.document.querySelector('#save-message').textContent, expected);
      setField(p, name, before, 'alpaca');
    }
    setField(p, 'window', '30d', 'alpaca');
    setField(p, 'threshold_percent', '0.25', 'alpaca');
    setField(p, 'cooldown', '0s', 'alpaca');
    submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'empty stock template saved without credentials');
    const body = JSON.parse(posts(p)[0].body);
    assert.deepEqual(body.markets.alpaca.symbols, []);
    assert.equal(body.markets.alpaca.strategies[0].window, '30d');
    assert.equal(body.markets.alpaca.strategies[0].threshold_percent, 0.25);
    assert.equal(body.markets.alpaca.strategies[0].cooldown, '0s');
  } finally { p.close(); }
});

test('stock strategy saves without credentials but unpaired first credentials remain invalid', async () => {
  const p = await authenticatedPage(call => call.url === '/api/settings' && call.method === 'POST' ? { status: 400, body: { error: 'fixture rejected' } } : undefined, settings());
  try {
    await loaded(p);
    validStrategy(p, 'alpaca');
    submit(p);
    await waitFor(() => posts(p).length === 1);
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled);
    assert.ok(!('alpaca_key' in JSON.parse(posts(p)[0].body)));
    setInput(p, '#alpaca-key', 'fixture-key');
    submit(p);
    assert.equal(posts(p).length, 1);
    assert.match(p.document.querySelector('#save-message').textContent, /同时填写/);
    setInput(p, '#alpaca-secret', 'fixture-secret');
    submit(p);
    await waitFor(() => posts(p).length === 2, 'credentials submitted');
    const body = JSON.parse(posts(p)[1].body);
    assert.equal(body.alpaca_key, 'fixture-key');
    assert.equal(body.alpaca_secret, 'fixture-secret');
    assert.deepEqual(body.markets.binance, settings().markets.binance);
    assert.deepEqual(body.markets.alpaca.symbols, ['AAPL']);
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled, 'fixture rejection handled');
  } finally { p.close(); }
});

test('migration note is safe text and legacy-only settings cannot silently empty markets', async () => {
  let legacy = true;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings') return { status: 200, body: legacy ? { revision: 'rev-old', poll_interval: '30s', dry_run: true, rules: [] } : { ...settings(), migration_note: '<b>旧规则已按市场合并</b>' } };
  });
  try {
    await waitFor(() => !p.document.querySelector('#retry-settings').hidden, 'legacy schema blocked');
    assert.equal(p.document.querySelector('#settings-fields').disabled, true);
    assert.equal(p.document.querySelector('#save-button').disabled, true);
    legacy = false;
    p.document.querySelector('#retry-settings').click();
    await loaded(p);
    assert.equal(p.document.querySelector('#migration-note').textContent, '<b>旧规则已按市场合并</b>');
    assert.equal(p.document.querySelector('#migration-note b'), null);
  } finally { p.close(); }
});

test('market strategy cards retain quiet bordered surfaces and watchlist count layout', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    const cardStyle = p.window.getComputedStyle(cards(p)[0]);
    // jsdom does not resolve CSS variables inside border shorthand.
    const cardRule = [...p.document.styleSheets[0].cssRules].find(rule => rule.selectorText === '.strategy-card');
    assert.match(cardRule.style.getPropertyValue('border'), /^1px solid /);
    assert.equal(cardStyle.borderRadius, 'var(--radius)');
    assert.equal(p.window.getComputedStyle(p.document.querySelector('.pool-counts')).display, 'flex');
    assert.equal(p.document.querySelector('meta[name="viewport"]').content, 'width=device-width, initial-scale=1');
    assert.equal(p.document.querySelector('#binance-symbols').getAttribute('autocapitalize'), 'none');
    assert.equal(p.document.querySelector('#alpaca-symbols').getAttribute('autocapitalize'), 'none');
  } finally { p.close(); }
});

test('market limits reject 101 symbols and more than 500 applied conditions, allow exactly 500', async () => {
  const initial = settings();
  initial.alpaca_configured = true;
  initial.markets.binance = { symbols: Array.from({ length: 25 }, (_, i) => `COIN${i}`), strategies: Array.from({ length: 10 }, (_, i) => ({ ...realStrategy(), id: `s${i}` })) };
  initial.markets.alpaca = { symbols: Array.from({ length: 25 }, (_, i) => `STOCK${i}`), strategies: Array.from({ length: 10 }, (_, i) => ({ ...realStrategy(), id: `s${i}` })) };
  let stored = initial;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-limits' }; return { status: 200, body: { revision: 'rev-limits' } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, initial);
  try {
    await loaded(p);
    assert.equal(p.document.querySelector('#add-binance-strategy').disabled, true, 'at most 10 strategy editors');
    setInput(p, '#binance-symbols', Array.from({ length: 101 }, (_, i) => `COIN${i}`).join(','));
    submit(p);
    assert.equal(posts(p).length, 0);
    assert.match(p.document.querySelector('#save-message').textContent, /100/);
    setInput(p, '#binance-symbols', [...initial.markets.binance.symbols, 'EXTRA'].join('\n'));
    submit(p);
    assert.equal(posts(p).length, 0);
    assert.match(p.document.querySelector('#save-message').textContent, /500/);
    setInput(p, '#binance-symbols', initial.markets.binance.symbols.join(','));
    setInput(p, '#poll-interval', '31s');
    submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'exactly 500 saves');
    assert.equal(posts(p).length, 1);
  } finally { p.close(); }
});

test('result headings show symbol and readable window with legacy ID fallback', async () => {
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') return { status: 200, body: { ...status(), last_results: [
      { rule_id: 'generated-hash-hidden', market: 'binance', symbol: 'BTCUSDT', window: '1h0m0s', status: 'observed', price: 100, anchor_price: 98 },
      { rule_id: 'stock-hash-hidden', market: 'alpaca', symbol: 'BRK.B', window: '168h0m0s', status: 'warming_up' },
      { rule_id: 'legacy-result', status: 'warming_up' }
    ] } };
  });
  try {
    await waitFor(() => p.document.querySelectorAll('.result-card').length === 3, 'result metadata');
    const headings = [...p.document.querySelectorAll('.result-card h3')].map(heading => heading.textContent);
    assert.match(headings[0], /BTCUSDT.*1\s*小时/);
    assert.match(headings[1], /BRK\.B.*7\s*天/);
    assert.equal(headings[2], 'legacy-result');
    assert.ok(!headings[0].includes('generated-hash-hidden'));
    assert.ok(!headings[1].includes('stock-hash-hidden'));
  } finally { p.close(); }
});

test('watchlist aliases merge but overlength is rejected; strategy IDs stay market-local', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await loaded(p);
    setInput(p, '#binance-symbols', 'BTCUSDT btcusdt');
    submit(p);
    assert.equal(posts(p).length, 0);
    assert.match(p.document.querySelector('#binance-symbol-message').textContent, /重复|合并/);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT btcusdt', 'typing is not interrupted');
    assert.equal(p.document.querySelector('#binance-symbol-count').textContent, '1');
    setInput(p, '#binance-symbols', 'BTCUSDT,BTCUSDT');
    assert.match(p.document.querySelector('#binance-symbol-message').textContent, /重复|合并/);
    setInput(p, '#binance-symbols', 'A'.repeat(33));
    submit(p);
    assert.match(p.document.querySelector('#save-message').textContent, /32/);
    setInput(p, '#binance-symbols', 'BTCUSDT');
    p.document.querySelector('#add-binance-strategy').click();
    setField(p, 'id', 's1', 'binance', 1);
    submit(p);
    assert.match(p.document.querySelector('#save-message').textContent, /ID 重复/);
    p.window.confirm = () => false;
    cards(p)[1].querySelector('[data-action="remove-strategy"]').click();
    assert.equal(cards(p).length, 2);
    p.window.confirm = () => true;
    cards(p)[1].querySelector('[data-action="remove-strategy"]').click();
    assert.equal(cards(p).length, 1);
    assert.equal(p.document.activeElement.id, 'add-binance-strategy');
    p.document.querySelector('#add-alpaca-strategy').click();
    assert.equal(field(p, 'id', 'alpaca').value, 's1', 'same strategy ID is permitted in another market');
    assert.notEqual(field(p, 'id').id, field(p, 'id', 'alpaca').id);
    for (const input of p.document.querySelectorAll('.strategy-card input, .strategy-card select')) {
      assert.equal(p.document.querySelector(`label[for="${input.id}"]`).control, input);
    }
  } finally { p.close(); }
});

test('cookie-based login clears password and logout sends in-memory CSRF', async () => {
  let authenticated = false;
  const p = await page(call => {
    if (call.url === '/api/session') return { status: 401, body: { error: '请先登录' } };
    if (call.url === '/api/login') { authenticated = true; return { status: 200, body: { csrf: 'csrf-test' } }; }
    if (call.url === '/api/settings') return { status: 200, body: settings() };
    if (call.url === '/api/status') return { status: 200, body: status() };
    if (call.url === '/api/logout') { authenticated = false; return { status: 200, body: {} }; }
    throw new Error('Unexpected URL ' + call.url);
  });
  try {
    assert.ok(p.document.querySelector('#login-form'), 'login form is rendered');
    await waitFor(() => !p.document.querySelector('#login-view').hidden, 'login shown after session 401');
    setInput(p, '#username', '  operator  '); setInput(p, '#password', '  not-a-real-Password ｘ  ');
    submit(p, 'login-form');
    await waitFor(() => !p.document.querySelector('#app-view').hidden, 'authenticated view');
    const login = p.calls.find(call => call.url === '/api/login');
    assert.deepEqual(JSON.parse(login.body), { username: 'operator', password: '  not-a-real-Password ｘ  ' });
    assert.equal(login.credentials, 'same-origin');
    assert.equal(p.document.querySelector('#password').value, '');
    assert.equal(p.window.localStorage.length, 0);
    p.document.querySelector('#logout-button').click();
    await waitFor(() => !authenticated, 'logout');
    const logout = p.calls.find(call => call.url === '/api/logout');
    assert.equal(logout.headers['X-CSRF-Token'], 'csrf-test');
    await waitFor(() => !p.document.querySelector('#login-view').hidden, 'login after logout');
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});


test('write-only credentials never read back and live transition requires explicit save confirmation', async () => {
  const initial = { ...settings(), markets: populated().markets, webhook_configured: true, alpaca_configured: true, webhook_url: 'https://never-render.test/private-secret', alpaca_key: 'never-render-key', alpaca_secret: 'never-render-secret' };
  let stored = initial;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      stored = { ...initial, ...JSON.parse(call.body), revision: 'rev-2' };
      return { status: 200, body: { revision: 'rev-2', message: '配置已保存' } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, initial);
  try {
    await waitFor(() => p.document.querySelector('#settings-form') && !p.document.querySelector('#settings-fields').disabled, 'loaded settings');
    for (const selector of ['#webhook-url', '#alpaca-key', '#alpaca-secret']) assert.equal(p.document.querySelector(selector).value, '');
    assert.ok(!p.document.body.textContent.includes('private-secret'));
    setInput(p, '#webhook-url', 'https://notification.test/new-secret');
    setInput(p, '#webhook-headers', '{bad-json');
    setInput(p, '#dry-run', false);
    submit(p, 'settings-form');
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(p.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length, 0, 'invalid headers block save');
    assert.match(p.document.querySelector('#save-message').textContent, /JSON/);
    setInput(p, '#webhook-headers', '{"Authorization":"fixture-token"}');
    let confirmation = '';
    p.window.confirm = text => { confirmation = text; return false; };
    submit(p, 'settings-form');
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.match(confirmation, /电话/);
    assert.equal(p.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length, 0, 'cancelled live confirmation blocks request');
    p.window.confirm = () => true;
    submit(p, 'settings-form');
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'save');
    const body = JSON.parse(p.calls.find(c => c.url === '/api/settings' && c.method === 'POST').body);
    assert.equal(body.webhook_url, 'https://notification.test/new-secret');
    assert.deepEqual(body.webhook_headers, { Authorization: 'fixture-token' });
    assert.equal(body.dry_run, false);
    assert.ok(!('alpaca_key' in body));
    assert.equal(p.document.querySelector('#webhook-url').value, '');
    assert.equal(p.document.querySelector('#webhook-headers').value, '');
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});


test('renders real snake_case results safely and refresh never replaces dirty form', async () => {
  const initial = { ...settings(), markets: populated().markets };
  const rawDetail = '<img src=x onerror=alert(1)>';
  let statusCalls = 0;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') {
      statusCalls += 1;
      return { status: 200, body: { running: true, dry_run: true, last_tick: '2026-10-18T02:30:00Z', last_results: [{ rule_id: 'btc-1h', status: 'observed', price: 62000, anchor_price: 62000, quote_time: '2026-10-18T02:29:59Z', anchor_time: '2026-10-18T01:29:00Z', feed: 'spot', detail: rawDetail }] } };
    }
  }, initial);
  try {
    await waitFor(() => p.document.querySelector('#result-list')?.children.length, 'real result rendered');
    const result = p.document.querySelector('#result-list');
    assert.match(result.textContent, /btc-1h/);
    assert.match(result.textContent, /62,000|62000/);
    assert.match(result.textContent, /0(?:\.0+)?%/, 'omitempty change with valid reference is actual zero');
    assert.ok(result.textContent.includes(rawDetail));
    assert.equal(result.querySelectorAll('img').length, 0);
    setInput(p, '#poll-interval', '42s');
    const settingsReads = p.calls.filter(c => c.url === '/api/settings').length;
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => statusCalls === 2, 'status refresh');
    await waitFor(() => !p.document.querySelector('#refresh-status').disabled, 'refresh complete');
    assert.equal(p.document.querySelector('#poll-interval').value, '42s');
    assert.equal(p.calls.filter(c => c.url === '/api/settings').length, settingsReads);
    assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});


test('conflict preserves edits, blocks blind retry and reload requires discard confirmation', async () => {
  let stored = { ...settings(), markets: populated().markets };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') return { status: 409, body: { error: '配置已被其他会话修改。' } };
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded');
    setInput(p, '#poll-interval', '42s');
    submit(p, 'settings-form');
    await waitFor(() => /其他会话/.test(p.document.querySelector('#save-message').textContent), 'conflict visible');
    assert.equal(p.document.querySelector('#poll-interval').value, '42s');
    assert.equal(p.document.querySelector('#save-button').disabled, true);
    p.window.confirm = () => false;
    p.document.querySelector('#conflict-reload').click();
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(p.document.querySelector('#poll-interval').value, '42s');
    stored = { ...stored, revision: 'rev-new', poll_interval: '60s' };
    p.window.confirm = () => true;
    p.document.querySelector('#conflict-reload').click();
    await waitFor(() => p.document.querySelector('#poll-interval').value === '60s', 'new version loaded');
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-new/);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});


test('successful write with failed readback blocks retry until reload and clears new secrets', async () => {
  let postComplete = false;
  const initial = { ...settings(), markets: populated().markets };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { postComplete = true; return { status: 200, body: { revision: 'rev-saved', message: '配置已保存' } }; }
    if (call.url === '/api/settings' && call.method === 'GET' && postComplete) throw new Error('fixture network outage');
  }, initial);
  try {
    await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded');
    setInput(p, '#webhook-url', 'https://fixture.test/new-secret');
    submit(p, 'settings-form');
    await waitFor(() => postComplete && /重新载入/.test(p.document.querySelector('#save-message').textContent), 'readback failure');
    assert.equal(p.document.querySelector('#webhook-url').value, '');
    assert.equal(p.document.querySelector('#save-button').disabled, true);
    assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
  } finally { p.close(); }
});


test('session expiry clears private DOM and a new login resumes status refresh', async () => {
  let statusCalls = 0;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') { statusCalls += 1; return statusCalls === 1 ? { status: 401, body: { error: '登录已过期' } } : { status: 200, body: status() }; }
    if (call.url === '/api/login') return { status: 200, body: { csrf: 'new-token' } };
  }, { ...settings(), markets: populated().markets });
  try {
    await waitFor(() => !p.document.querySelector('#login-view').hidden, 'expired login');
    assert.equal(p.document.querySelector('#configuration-slot').children.length, 0);
    setInput(p, '#username', 'operator'); setInput(p, '#password', 'fixture-password'); submit(p, 'login-form');
    await waitFor(() => statusCalls === 2, 'new session status request');
    await waitFor(() => p.document.querySelector('#running-badge')?.textContent === '监控运行中', 'new session status result');
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});


test('logout confirms cookie invalidation before discarding editor', async () => {
  let loggedOut = false;
  let sessionReads = 0;
  const p = await page(call => {
    if (call.url === '/api/session') { sessionReads += 1; return loggedOut ? { status: 401, body: { error: '请先登录' } } : { status: 200, body: { csrf: 'fixture-token' } }; }
    if (call.url === '/api/settings') return { status: 200, body: settings() };
    if (call.url === '/api/status') return { status: 200, body: status() };
    if (call.url === '/api/logout') { loggedOut = true; return { status: 200, body: {} }; }
  });
  try {
    await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded');
    p.document.querySelector('#logout-button').click();
    await waitFor(() => !p.document.querySelector('#login-view').hidden, 'logout view');
    assert.equal(sessionReads, 2, 'reads exact session after logout');
  } finally { p.close(); }
});


test('400 and 403 errors keep editable values and safely render Chinese server errors', async () => {
  let errorCode = 400;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') return { status: errorCode, body: { error: '<b>校验失败，请检查配置</b>' } };
  }, { ...settings(), markets: populated().markets });
  try {
    await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded');
    setInput(p, '#poll-interval', '42s');
    submit(p, 'settings-form');
    await waitFor(() => /校验失败/.test(p.document.querySelector('#save-message').textContent), '400 error');
    assert.equal(p.document.querySelector('#poll-interval').value, '42s');
    assert.equal(p.document.querySelector('#save-button').disabled, false);
    assert.equal(p.document.querySelector('#save-message b'), null);
    errorCode = 403;
    submit(p, 'settings-form');
    await waitFor(() => p.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length === 2, '403 request');
    await waitFor(() => !p.document.querySelector('#save-button').disabled, '403 complete');
    assert.equal(p.document.querySelector('#poll-interval').value, '42s');
    assert.equal(p.document.querySelector('#app-view').hidden, false);
  } finally { p.close(); }
});


test('clear webhook only sends explicit erase flag after confirmation, blank credentials preserve', async () => {
  let stored = { ...settings(), markets: populated().markets, webhook_configured: true };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...JSON.parse(call.body), revision: 'rev-2', webhook_configured: false, alpaca_configured: false }; return { status: 200, body: { revision: 'rev-2', message: '配置已保存' } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded');
    setInput(p, '#webhook-url', 'https://fixture.test/ignored-replacement');
    setInput(p, '#clear-webhook', true);
    assert.equal(p.document.querySelector('#webhook-url').disabled, true);
    p.window.confirm = () => false;
    submit(p, 'settings-form');
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(p.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length, 0);
    p.window.confirm = () => true;
    submit(p, 'settings-form');
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'erased');
    const body = JSON.parse(p.calls.find(c => c.url === '/api/settings' && c.method === 'POST').body);
    assert.equal(body.clear_webhook, true);
    assert.ok(!('webhook_url' in body));
    assert.ok(!('webhook_headers' in body));
    assert.ok(!('alpaca_key' in body));
    assert.match(p.document.querySelector('#webhook-badge').textContent, /未配置/);
  } finally { p.close(); }
});


test('offline status refresh marks old results stale but keeps dirty settings', async () => {
  let unavailable = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') {
      if (unavailable) throw new Error('fixture offline');
      return { status: 200, body: { ...status(), last_results: [{ rule_id: 'fixture-rule', status: 'warming_up' }] } };
    }
  }, { ...settings(), markets: populated().markets });
  try {
    await waitFor(() => p.document.querySelector('#result-list')?.children.length, 'status available');
    setInput(p, '#poll-interval', '42s');
    unavailable = true;
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#status-message').hidden, 'offline error');
    assert.match(p.document.querySelector('#status-message').textContent, /上次成功/);
    assert.match(p.document.querySelector('#result-list').textContent, /fixture-rule/);
    assert.equal(p.document.querySelector('#poll-interval').value, '42s');
    assert.equal(p.document.querySelector('#app-view').hidden, false);
  } finally { p.close(); }
});


test('initial settings failure is visible above the form and retry recovers without fake live warning', async () => {
  let failing = true;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && failing) throw new Error('fixture offline');
  });
  try {
    await waitFor(() => p.document.querySelector('#page-message')?.textContent.includes('配置'), 'top-level settings error');
    assert.equal(p.document.querySelector('#page-message').hidden, false);
    assert.equal(p.document.querySelector('#retry-settings').hidden, false);
    assert.equal(p.document.querySelector('#mode-warning').hidden, true);
    failing = false;
    p.document.querySelector('#retry-settings').click();
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled, 'retry succeeds');
    assert.equal(p.document.querySelector('#retry-settings').hidden, true);
    assert.equal(p.document.querySelector('#page-message').hidden, true);
  } finally { p.close(); }
});


test('structured strategies use explicit draft defaults, validate durations and save with revision', async () => {
  const initial = settings();
  let stored = initial;
  let releaseSave;
  const p = await authenticatedPage(async call => {
    if (call.url === '/api/settings' && call.method === 'POST') {
      await new Promise(resolve => { releaseSave = resolve; });
      stored = { ...JSON.parse(call.body), revision: 'rev-2', webhook_configured: false, alpaca_configured: false };
      return { status: 200, body: { revision: 'rev-2', message: '配置已保存' } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  });
  try {
    await waitFor(() => p.document.querySelector('#settings-form'), 'settings surface');
    validStrategy(p);
    const field = name => p.document.querySelector(`[data-field="${name}"]`);
    assert.equal(field('window').value, '1h');
    assert.equal(field('threshold_percent').value, '5');
    assert.equal(field('cooldown').value, '1h');
    assert.equal(field('reset_ratio').value, '0.8');
    assert.equal(field('anchor_tolerance').value, '2m');
    assert.equal(field('max_price_age').value, '2m');
    setInput(p, '#poll-interval', '500ms');
    submit(p, 'settings-form');
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(p.calls.filter(c => c.url === '/api/settings' && c.method === 'POST').length, 0);
    assert.match(p.document.querySelector('#save-message').textContent, /1s|1 秒/);
    setInput(p, '#poll-interval', '1m30s');
    submit(p, 'settings-form');
    await waitFor(() => releaseSave, 'save request');
    assert.equal(p.document.querySelector('#save-button').disabled, true);
    const call = p.calls.find(c => c.url === '/api/settings' && c.method === 'POST');
    const body = JSON.parse(call.body);
    assert.equal(body.revision, 'rev-1');
    assert.equal(body.poll_interval, '1m30s');
    assert.equal(body.dry_run, true);
    assert.equal(body.markets.binance.strategies.length, 1);
    assert.deepEqual(body.markets.binance.symbols, ['BTCUSDT']);
    assert.ok(!('rules' in body));
    assert.equal(typeof body.markets.binance.strategies[0].threshold_percent, 'number');
    assert.equal(call.headers['X-CSRF-Token'], 'memory-token');
    assert.equal(call.headers['Content-Type'], 'application/json');
    assert.ok(!('webhook_url' in body));
    assert.ok(!('webhook_configured' in body));
    releaseSave();
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'saved and read back');
    assert.equal(p.document.querySelector('#save-button').disabled, true);
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-2/);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});


test('empty and nonempty pools save without fabricated strategies', async () => {
  let stored = populated();
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-empty' }; return { status: 200, body: { revision: 'rev-empty' } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    assert.equal(cards(p, 'alpaca').length, 0, 'no hidden stock preset');
    assert.equal(p.document.querySelector('#alpaca-symbols').value, '');
    setInput(p, '#binance-symbols', '');
    cards(p)[0].querySelector('[data-action="remove-strategy"]').click();
    submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'empty save');
    assert.deepEqual(JSON.parse(posts(p)[0].body).markets, settings().markets);
    assert.equal(p.document.querySelectorAll('.result-card').length, 0);
    setInput(p, '#binance-symbols', 'BTCUSDT');
    submit(p);
    await waitFor(() => posts(p).length === 2, 'symbol without strategy saves');
    await waitFor(() => !p.document.querySelector('#settings-fields').disabled);
    p.document.querySelector('#add-binance-strategy').click();
    assert.equal(field(p, 'threshold_percent').value, '5');
    assert.equal(cards(p)[0].querySelector('[data-role="draft-note"]').hidden, false);
    assert.equal(cards(p, 'alpaca').length, 0, 'adding crypto does not create stock strategy');
    setInput(p, '#binance-symbols', '');
    setField(p, 'threshold_percent', '0');
    submit(p);
    assert.equal(posts(p).length, 2, 'empty pool templates still validate every field');
    assert.match(p.document.querySelector('#save-message').textContent, /阈值/);
  } finally { p.close(); }
});

test('watchlist shares one strategy across added symbols without duplicating editors', async () => {
  const p = await authenticatedPage(() => undefined, populated());
  try {
    await waitFor(() => p.document.querySelector('#binance-symbols'), 'market watchlist exists');
    await loaded(p);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTCUSDT');
    const original = cards(p)[0];
    assert.ok(original, 'one reusable strategy editor');
    assert.equal(cards(p).length, 1);
    assert.equal(p.document.querySelector('[data-field="market"]'), null);
    assert.equal(p.document.querySelector('[data-field="symbol"]'), null);
    setInput(p, '#binance-symbols', 'BTCUSDT, ETHUSDT\nSOLUSDT');
    assert.equal(cards(p).length, 1);
    assert.equal(cards(p)[0], original, 'editing symbols preserves strategy DOM/focus');
    assert.equal(p.document.querySelector('#binance-symbol-count').textContent, '3');
    assert.equal(p.document.querySelector('#binance-strategy-count').textContent, '1');
    assert.equal(p.document.querySelector('#binance-condition-count').textContent, '3');
    assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});

test('saves independent market arrays with original windows and thresholds, not flat rules', async () => {
  let stored = populated();
  stored.alpaca_configured = true;
  stored.markets.alpaca = { symbols: ['AAPL', 'BRK.B'], strategies: [{ ...realStrategy(), window: '7d', direction: 'down', threshold_percent: 2.75 }] };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'rev-2' }; return { status: 200, body: { revision: 'rev-2', message: '配置已保存' } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    assert.equal(field(p, 'threshold_percent', 'alpaca').value, '2.75');
    assert.equal(field(p, 'window', 'alpaca').value, '7d');
    setInput(p, '#binance-symbols', 'BTCUSDT，ETHUSDT SOLUSDT');
    setField(p, 'threshold_percent', '8.25');
    setField(p, 'window', '1h30m0s');
    submit(p);
    await waitFor(() => posts(p).length, 'grouped POST');
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent), 'verified grouped save');
    const body = JSON.parse(posts(p)[0].body);
    assert.deepEqual(Object.keys(body).sort(), ['dry_run', 'markets', 'poll_interval', 'revision']);
    assert.deepEqual(body.markets.binance.symbols, ['BTCUSDT', 'ETHUSDT', 'SOLUSDT']);
    assert.equal(body.markets.binance.strategies.length, 1);
    assert.equal(body.markets.binance.strategies[0].threshold_percent, 8.25);
    assert.equal(body.markets.binance.strategies[0].window, '1h30m0s');
    assert.deepEqual(body.markets.alpaca, { symbols: ['AAPL', 'BRK.B'], strategies: [{ ...realStrategy(), window: '7d', direction: 'down', threshold_percent: 2.75 }] });
    assert.ok(!('market' in body.markets.binance.strategies[0]));
    assert.ok(!('symbol' in body.markets.binance.strategies[0]));
    assert.equal(posts(p)[0].headers['X-CSRF-Token'], 'memory-token');
    assert.equal(posts(p)[0].credentials, 'same-origin');
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-2/);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});
