'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Actual bundled DOM + JS; API responses below are synthetic fixtures, not live data.
// Run with jsdom available via NODE_PATH; no production dependencies are needed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const realStrategy = () => ({ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m' });
const settings = () => ({
  revision: 'rev-1', poll_interval: '30s', dry_run: true, equity_source: 'binance_stocks',
  markets: { binance: { symbols: [] }, alpaca: { symbols: [] } },
  alerts: [], webhooks: [], templates: [], telegram: { configured: false, enabled: false, sync_all: true }
});
function populated(...symbols) {
  const data = channelSettings();
  data.markets.binance.symbols = ['BTCUSDT', ...symbols];
  data.alerts = data.markets.binance.symbols.map(symbol => ({
    market: 'binance', symbol, strategies: [{ ...realStrategy(), webhook_id: 'default' }]
  }));
  return data;
}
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
    const market = options.method === 'GET' && marketResponses[url.split('?')[0]];
    const response = market ? { status: 200, body: market } : await handler(call);
    return { ok: response.status >= 200 && response.status < 300, status: response.status, json: async () => response.body };
  };
  dom.window.confirm = () => true;
  dom.window.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
  await new Promise(resolve => setTimeout(resolve, 0));
  dom.window.document.querySelector('[data-scope="watch"]')?.click();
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
    if (call.url === '/api/session') return { status: 200, body: { csrf: 'memory-token' } };
    if (call.url === '/api/settings' && (!call.method || call.method === 'GET')) return { status: 200, body: latest };
    if (call.url === '/api/status') return { status: 200, body: status() };
    throw new Error('Unexpected URL ' + call.url);
  });
}
async function loaded(p) { await waitFor(() => p.document.querySelector('#settings-fields') && !p.document.querySelector('#settings-fields').disabled, 'loaded settings'); }
async function openResultDetails(p) {
  p.document.querySelector('#tab-status').click();
  const details = p.document.querySelector('#result-details');
  if (!details.open) details.querySelector('summary').click();
  await new Promise(resolve => setTimeout(resolve, 0));
}
function submit(p, id = 'settings-form') { p.document.getElementById(id).dispatchEvent(new p.window.Event('submit', { bubbles: true, cancelable: true })); }
function setInput(p, selector, value) {
  const input = p.document.querySelector(selector); assert.ok(input, selector);
  if (typeof value === 'boolean') input.checked = value; else input.value = value;
  input.dispatchEvent(new p.window.Event('input', { bubbles: true }));
  input.dispatchEvent(new p.window.Event('change', { bubbles: true }));
  return input;
}
const posts = p => p.calls.filter(call => call.url === '/api/settings' && call.method === 'POST');
const webhookPosts = p => p.calls.filter(call => call.url === '/api/webhook/test' && call.method === 'POST');
const watchPosts = p => p.calls.filter(call => call.url === '/api/watchlist' && call.method === 'POST');

test('external links reject unsafe URLs, render names as text and preserve drafts on conflict', async () => {
  const item = { name: '<b>资讯</b>', url: 'https://example.org/news' };
  const initial = { ...settings(), external_links: { revision: 'links-1', items: [item] } };
  const p = await authenticatedPage(call => {
    if (call.url === '/api/external-links') return { status: 409, body: { error: '链接已被修改，请刷新后再保存' } };
  }, initial);
  try {
    await loaded(p);
    const el = selector => p.document.querySelector(selector);
    assert.equal(el('#custom-nav-links a').textContent, item.name);
    assert.equal(el('#custom-nav-links b'), null);
    el('#add-nav-link').click();
    setInput(p, '#link-name', '日历');
    for (const url of ['javascript:alert(1)', '//example.org', 'https://example.org/invalid path']) {
      setInput(p, '#link-url', url);
      submit(p, 'link-form');
      assert.equal(p.document.activeElement, el('#link-url'));
    }
    assert.equal(p.calls.filter(call => call.method === 'POST').length, 0);
    setInput(p, '#link-url', 'https://example.org/calendar');
    submit(p, 'link-form');
    await waitFor(() => el('#link-message').textContent.includes('请刷新'));
    assert.equal(el('#link-name').value, '日历');
    assert.equal(el('#link-fields').disabled, false);
    assert.equal(p.document.querySelectorAll('#custom-nav-links a').length, 1);
    assert.equal(posts(p).length, 0);
    el('#cancel-link').click();
    assert.equal(el('#link-url').value, '');
  } finally { p.close(); }
});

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
    p.document.querySelector('#tab-runtime').click();
    const summary = p.document.querySelector('#runtime-saved-summary');
    assert.equal(summary.textContent, '已保存：安全演练 · 轮询 47 秒');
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

test('v4 instant observer verifies narrow write without saving runtime or Telegram drafts', async () => {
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
    setInput(p, '#telegram-chat-id', 'draft');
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
    assert.equal(p.document.querySelector('#telegram-chat-id').value, 'draft');
    assert.equal(p.document.querySelector('#dry-run').checked, false);
    assert.equal(p.document.querySelector('#alpaca-symbols').value, 'MSFT');
    assert.match(p.document.querySelector('#revision-label').textContent, /rev-watch/);
    assert.match(p.document.querySelector('#dirty-label').textContent, /未保存/);
    assert.match(p.document.querySelector('.row-status').textContent, /仅观察.*未配置警报/);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

const channelSettings = () => ({ ...settings(), alerts: [], webhooks: [{ id: 'default', name: '原有通知', configured: true, headers_configured: true }] });
const futuresSettings = () => ({ ...channelSettings(), equity_source: 'binance_futures' });
const stocksSettings = () => ({ ...channelSettings(), equity_source: 'binance_stocks' });
const templateSettings = () => {
  const data = stocksSettings();
  data.markets = {
    binance: { symbols: ['BTCUSDT'] },
    alpaca: { symbols: ['QQQ', 'AAPL', 'TSLA'] }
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
    p.document.querySelector('[data-market-switch="binance"]').click(); p.document.querySelector('[data-scope="watch"]').click();
    assert.equal(details().open, false, 'identical ticker on another market is independent');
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
    const heading = [...p.document.querySelectorAll('#watch-table thead th')];
    assert.deepEqual(heading.map(cell => cell.dataset.col || cell.dataset.column),
      ['rank', 'asset', 'price', 'hour', 'day', 'week', 'trend', 'bid', 'ask', 'spread', 'phase', 'time', 'state', 'change', 'change', 'status', 'actions']);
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
    assert.deepEqual([...p.document.querySelectorAll('#watch-table thead [data-sort]')].map(button => button.dataset.sort),
      ['symbol', 'price', 'bid', 'ask', 'spread', 'phase', 'time', 'state', 'change:0', 'change:1', 'status']);
  } finally { p.close(); }
});

test('v070 status compresses duplicate history while keeping every warning visible ahead of healthy observations', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: ['1h','4h','1d'].map((window, index) => ({ ...realStrategy(), id: `s${index}`, window, webhook_id: 'default' })) }];
  let mode = 'warming_up'; let offline = false;
  const quote = { market: 'alpaca', symbol: 'QQQ', price: 110, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: offline ? 503 : 200, body: { ...status(), watch_quotes: [{ ...quote, status: mode === 'warming_up' ? 'watching' : mode }], last_results: ['1h','4h','1d'].flatMap(window => mode === 'warming_up' ? [{ ...quote, window, status: mode }] : [{ ...quote, window, status: 'observed', price: 110, anchor_price: 100, change_percent: 10 }, { ...quote, window, status: 'triggered', price: 111, anchor_price: 99, change_percent: 12 }, { ...quote, window, status: 'stale' }]) } } : undefined, initial);
  try {
    await loaded(p); showStocks(p); await openResultDetails(p); await waitFor(() => p.document.querySelector('.result-card'));
    p.document.querySelector('#tab-monitor').click();
    assert.equal(p.document.querySelector('#monitor-panel').hidden, false);
    const rowStatus = () => p.document.querySelector('.row-status');
    assert.ok(rowStatus().querySelector('.status-primary'), 'visible hierarchy, not original unbounded status text');
    const visible = () => [...rowStatus().querySelectorAll('.status-primary, .status-secondary')].map(node => node.textContent).filter(Boolean).join(' / ');
    assert.equal(visible(), '积累历史：1小时、4小时、1天');
    assert.match(rowStatus().querySelector('.sr-only').textContent, /积累股票历史（需 1 小时）.*积累股票历史（需 4 小时）.*积累股票历史（需 1 天）/);
    for (const [kind, label] of [['disconnected','行情连接已断开'],['market_halted','市场停牌或暂停'],['market_closed','市场休市'],['stale','行情过期或无效'],['unavailable','行情暂不可用'],['unexpected','观察状态未知']]) {
      if (kind === 'market_halted') p.document.querySelector('.quote-warning').focus();
      mode = kind; p.document.querySelector('#refresh-status').click(); await waitFor(() => !p.document.querySelector('#refresh-status').disabled);
      if (kind === 'market_halted') assert.equal(p.document.activeElement, p.document.querySelector('.quote-warning'));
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
  const p = await authenticatedPage(() => undefined, channelSettings());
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
  const initial = channelSettings(); initial.markets.binance.symbols = ['BTCUSDT','ETHUSDT'];
  initial.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), last_results: [{ market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 100, anchor_price: 100, change_percent: 0 }] } } : undefined, initial);
  try {
    await loaded(p); await openResultDetails(p); await waitFor(() => p.document.querySelector('.result-card'));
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
    p.document.querySelector('#nav-alerts').click();
    p.document.querySelector('#tab-strategies').click();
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
    p.document.querySelector('#nav-alerts').click();
    p.document.querySelector('#tab-strategies').click();
    p.document.querySelector('#add-template-button').click();
    assert.equal(p.document.querySelector('#template-dialog').hidden, false);

    p.document.querySelector('#confirm-template-btn').click();
    assert.match(p.document.querySelector('#template-message').textContent, /模板名称/);

    setInput(p, '#template-name-input', '新短线模板 3%');
    setInput(p, '#template-conditions [data-field="threshold_percent"]', '3');
    p.document.querySelector('#confirm-template-btn').click();
    await waitFor(() => p.document.querySelector('#template-dialog').hidden);

    const cards = p.document.querySelectorAll('#template-list .template-card');
    assert.equal(cards.length, 2);
    assert.equal(cards[1].querySelector('.template-card-title').textContent, '新短线模板 3%');
    assert.equal(p.calls.filter(c => c.url === '/api/alert-templates').length, 1);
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
    p.document.querySelector('#nav-alerts').click();
    p.document.querySelector('#tab-strategies').click();
    p.document.querySelector('#add-template-button').click();
    setInput(p, '#template-name-input', '新模板');
    p.document.querySelector('#confirm-template-btn').click();
    await waitFor(() => /保存成功|已保存/.test(p.document.querySelector('#templates-message').textContent));
    assert.equal(p.calls.filter(c => c.url === '/api/alert-templates').length, 1);
    assert.equal(p.document.querySelector('#template-dialog').hidden, true);
  } finally { p.close(); }
});

test('templates: deleting template prompts confirmation and updates list', async () => {
  const p = await authenticatedPage(() => undefined, templateSettings());
  try {
    await loaded(p);
    p.document.querySelector('#nav-alerts').click();
    p.document.querySelector('#tab-strategies').click();
    let confirmed = false;
    p.window.confirm = () => { confirmed = true; return true; };
    p.document.querySelector('[data-remove-template="tpl_std"]').click();
    assert.ok(confirmed);
    await waitFor(() => p.document.querySelectorAll('#template-list .template-card').length === 0);
    assert.equal(p.document.querySelector('#templates-empty').hidden, false);
    assert.equal(p.calls.filter(c => c.url === '/api/alert-templates').length, 1);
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

test('templates: newly saved template is immediately selectable and applicable without a separate save step', async () => {
  const init = stocksSettings();
  init.markets = {
    binance: { symbols: ['BTCUSDT'] },
    alpaca: { symbols: ['QQQ', 'AAPL'] }
  };
  const p = await authenticatedPage(() => undefined, init);
  try {
    await loaded(p);
    // Create from the alert center.
    p.document.querySelector('#nav-alerts').click();
    p.document.querySelector('#tab-strategies').click();
    p.document.querySelector('#add-template-button').click();
    setInput(p, '#template-name-input', '急跌防范5%');
    p.document.querySelector('#confirm-template-btn').click();
    await waitFor(() => p.document.querySelector('#template-dialog').hidden);

    p.document.querySelector('#close-template-manager').click();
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

test('history: menu opens triggered events immediately and supports filtering', async () => {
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
    assert.equal(p.document.querySelector('#alert-history-section').hidden, true);
    const details = p.document.querySelector('#alert-history-details');
    assert.ok(details, 'alert-history-details must exist');
    assert.equal(details.open, false, 'alert history must be collapsed by default');
    assert.equal(p.document.querySelector('#alert-history-toggle-hint').textContent, '点击展开');

    p.document.querySelector('#tab-history').click();
    assert.equal(p.document.querySelector('#alert-history-section').hidden, false);
    await new Promise(resolve => setTimeout(resolve, 20));
    assert.equal(details.open, true, 'history must expand on entry');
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
    await waitFor(() => p.document.querySelector('[data-alert-symbol="QQQ"].unconfigured')?.textContent === '添加警报');
    assert.ok(p.document.querySelector('tbody [data-symbol="QQQ"]'));
  } finally { p.close(); }
});

test('clearing one alert rejects an unexpected template change at the acknowledged revision', async () => {
  const initial = templateSettings();
  let stored = initial;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') {
      stored = { ...initial, revision: 'changed', alerts: [], templates: [] };
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, initial);
  try {
    await loaded(p);
    showStocks(p);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    p.document.querySelector('#clear-symbol-alerts').click();
    await waitFor(() => !p.document.querySelector('#conflict-reload').hidden || p.document.querySelector('#alert-dialog').hidden);
    assert.equal(p.document.querySelector('#alert-dialog').hidden, false);
    assert.equal(p.document.querySelector('#conflict-reload').hidden, false);
    assert.equal(p.document.querySelectorAll('#alert-conditions .strategy-card').length, 2);
    assert.equal(alertPosts(p).length, 1);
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
    await waitFor(() => p.document.querySelector('[data-alert-symbol="QQQ"].unconfigured')?.textContent === '添加警报');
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
    assert.equal(cards[0].querySelector('[data-role="strategy-editor"]').hidden, false);

    const toggleBtn = cards[0].querySelector('[data-action="toggle-edit"]');
    assert.equal(toggleBtn.textContent, '收起');
    toggleBtn.click();
    assert.equal(cards[0].querySelector('[data-role="strategy-editor"]').hidden, true);
    toggleBtn.click();
    assert.equal(cards[0].querySelector('[data-role="strategy-editor"]').hidden, false);
    assert.equal(toggleBtn.textContent, '收起');

    setInput(p, '#alert-conditions .condition-card:first-child [data-field="threshold_percent"]', '9.2');
    assert.match(cards[0].querySelector('[data-role="pill-move"]').textContent, /双向 ≥ 9.2%/);

    const collapseBtn = toggleBtn;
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

test('endpoints: connection cards display readable summary with expandable edit', async () => {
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
    assert.equal(p.document.querySelector('.endpoint-card:nth-child(3)').querySelector('.endpoint-card-editor').hidden, true);
    assert.equal(p.document.querySelector('.endpoint-card:nth-child(3)').querySelector('.endpoint-name-text').textContent, '飞书群通知');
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
    assert.equal(p.document.querySelector('#alpaca-credentials, #alpaca-key, #alpaca-secret'), null);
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
      await openResultDetails(p);
      const result = p.document.querySelector('.result-card');
      assert.match(result.textContent, /买卖报价中间价.*543.21 USD/);
      assert.match(result.textContent, /买价.*543.2 USD.*卖价.*543.22 USD/);
      assert.doesNotMatch(result.textContent, /成交时间|USDT/);
      assert.match(result.textContent, new RegExp('市场阶段' + label));
    } finally { p.close(); }
  }
});

test('stock grid keeps exact symbols, sorts bid prices and never fills gaps from the spot board', async () => {
  const initial = stocksSettings();
  initial.markets.alpaca.symbols = ['QQQUSDT', 'AAPL', 'BRK.B'];
  const quote = { market: 'alpaca', status: 'watching', phase: 'O', quote_time: new Date().toISOString(), feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [
    { ...quote, symbol: 'QQQUSDT', price: 201, bid: 200.99, ask: 201.01 },
    { ...quote, symbol: 'AAPL', price: 101, bid: 100.99, ask: 101.01 }
  ] } } : undefined, initial);
  try {
    await loaded(p); showStocks(p);
    const rows = () => [...p.document.querySelectorAll('#watch-table .coin-title strong')].map(el => el.textContent);
    await waitFor(() => p.document.querySelector('#watch-table [data-symbol="AAPL"] [data-col="bid"]')?.textContent === '100.99');
    assert.deepEqual(rows(), ['QQQUSDT', 'AAPL', 'BRK.B']);
    const stock = p.document.querySelector('#watch-table [data-symbol="AAPL"]');
    assert.equal(stock.querySelector('[data-col="ask"]').textContent, '101.01');
    assert.equal(stock.querySelector('[data-col="spread"]').textContent, '0.02%');
    assert.equal(stock.querySelector('[data-col="phase"]').textContent, '盘中');
    assert.equal(stock.querySelector('[data-col="time"] time').dateTime, quote.quote_time);
    for (const key of ['ask', 'bid', 'spread', 'time']) {
      assert.equal(p.document.querySelector(`#watch-table [data-symbol="BRK.B"] [data-col="${key}"]`).textContent, '—');
    }
    p.document.querySelector('[data-sort="bid"]').click();
    assert.deepEqual(rows(), ['AAPL', 'QQQUSDT', 'BRK.B']);
    p.document.querySelector('[data-sort="bid"]').click();
    assert.deepEqual(rows(), ['QQQUSDT', 'AAPL', 'BRK.B']);
    setInput(p, '#watch-search', 'Apple');
    assert.deepEqual(rows(), ['AAPL']);
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('v060 stocks warming windows show required history and never fake change percentages', async () => {
  const initial = stocksSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  initial.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: ['1h','1d','7d'].map((window, index) => ({ ...realStrategy(), id: 's' + index, window, webhook_id: 'default' })) }];
  const quote = { market: 'alpaca', symbol: 'QQQ', price: 543.21, quote_time: '2026-01-02T15:30:00Z', feed: 'binance-stock-midpoint' };
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ ...quote, status: 'watching' }], last_results: ['1h','1d','7d'].map(window => ({ ...quote, window, status: 'warming_up', change_percent: 0, detail: 'historical reference unavailable' })) } } : undefined, initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    await openResultDetails(p); await waitFor(() => p.document.querySelectorAll('.result-card').length === 3);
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
      await openResultDetails(p); await waitFor(() => p.document.querySelector('.result-card'));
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

test('v060 stock no-key modal saves after readback and runtime saves separately', async () => {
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
    setInput(p, '[data-endpoint-field="url"]', 'https://fixture.test/unsaved?SECRET');
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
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
    await openResultDetails(p); await waitFor(() => p.document.querySelector('.result-card'));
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
      if (action === 'alerts') { p.document.querySelector('[data-alert-symbol="QQQ"]').click();  setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click(); selector = '#alert-message'; }
      if (action === 'endpoints') { setInput(p, '[data-endpoint-field="name"]', '股票通知'); p.document.querySelector('#save-endpoints').click(); selector = '#endpoints-message'; }
      await waitFor(() => /未能核对|冲突/.test(p.document.querySelector(selector).textContent));
      assert.equal(p.document.querySelector('[data-market-switch="alpaca"]').textContent, '币安美股（股票）');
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
      await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click(); await openResultDetails(p); await waitFor(() => p.document.querySelector('.result-card'));
      const values = Object.fromEntries([...p.document.querySelectorAll('.result-values > div')].map(pair => [pair.querySelector('dt').textContent, pair.querySelector('dd').textContent]));
      assert.equal(values['参考价格'], valid ? '543.21 USD' : '—');
      assert.equal(values['买价'], '—'); assert.equal(values['卖价'], '—');
      assert.equal(values['窗口涨跌幅'], valid ? '0%' : '—');
      assert.equal(p.document.querySelector('td[data-column="change"]').textContent, valid ? '0%' : '—');
    } finally { p.close(); }
  }
});

test('v051 futures source labels actual USDT equity perpetuals and omits the broker credential block', async () => {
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
    assert.equal(p.document.querySelector('#alpaca-credentials, #alpaca-key, #alpaca-secret'), null);
    assert.equal(p.document.querySelectorAll('[name="equity_source"], select#equity-source').length, 0);
    assert.deepEqual(p.consoleErrors, []);
  } finally { p.close(); }
});

test('v051 futures aliases use plain stock keys in quick batch and full-list inputs without changing crypto or stock class symbols', async () => {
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

test('v051 futures alerts use the chosen channel without broker credentials', async () => {
  let stored = futuresSettings(); stored.markets.alpaca.symbols = ['QQQ','AAPL'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'futures-alert', alerts: [{ market: body.market, symbol: body.symbol, strategies: body.strategies }] }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'futures-runtime' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /unconfigured/);
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click();
    await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    assert.doesNotMatch(p.document.querySelector('#alert-message').textContent, /Alpaca|凭据|公开参考/);
    assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /\bconfigured\b/);
    assert.match(p.document.querySelector('[data-alert-symbol="AAPL"]').className, /unconfigured/);
    assert.equal(p.document.querySelector('#alert-dialog').hidden, true); assert.equal(p.document.activeElement.dataset.alertSymbol, 'QQQ');
    setInput(p, '#poll-interval', '45s'); submit(p);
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
        const body = JSON.parse(call.body); wrote = true; stored = { ...stored, revision: 'wrong-source', equity_source: 'binance_stocks' };
        if (action === 'watch') stored.markets = { ...stored.markets, alpaca: { ...stored.markets.alpaca, symbols: body.symbols } };
        if (action === 'runtime') stored = { ...stored, ...body, revision: 'wrong-source', equity_source: 'binance_stocks' };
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
      if (action === 'alerts') { p.document.querySelector('[data-alert-symbol="QQQ"]').click();  setInput(p, '#alert-dialog [data-field="webhook_id"]', 'default'); p.document.querySelector('#save-symbol-alerts').click(); selector = '#alert-message'; }
      if (action === 'endpoints') { setInput(p, '[data-endpoint-field="name"]', '改名'); p.document.querySelector('#save-endpoints').click(); selector = '#endpoints-message'; }
      await waitFor(() => wrote && /未能核对|冲突/.test(p.document.querySelector(selector).textContent), action + ' source mismatch');
      assert.match(p.document.querySelector('#equity-source-badge').textContent, /币安/);
      assert.equal(p.document.querySelector('#save-button').disabled, true);
      if (action === 'watch') assert.equal(p.document.querySelectorAll('#watch-table tbody tr').length, 1);
      if (action === 'alerts') assert.match(p.document.querySelector('[data-alert-symbol="QQQ"]').className, /unconfigured/);
      assert.equal(webhookPosts(p).length, 0);
    } finally { p.close(); }
  }
});

test('saved symbol identities survive edits alongside new aliases in both watchlists', async () => {
  let stored = futuresSettings();
  stored.markets.alpaca.symbols = ['QQQUSDT', 'QQQ'];
  stored.markets.binance.symbols = ['BTC-USDT', 'BTCUSDT'];
  stored.alerts = [{ market: 'binance', symbol: 'BTC-USDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => {
    if (call.url !== '/api/settings') return;
    if (call.method === 'POST') {
      stored = { ...stored, ...JSON.parse(call.body), revision: 'watchlists-edited' };
      return { status: 200, body: { revision: stored.revision } };
    }
    return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    assert.equal(p.document.querySelector('#binance-symbols').value, 'BTC-USDT\nBTCUSDT');
    assert.ok(p.document.querySelector('[data-alert-symbol="BTC-USDT"].configured'));
    setInput(p, '#binance-batch-input', 'eth/usdt');
    p.document.querySelector('#binance-batch-add').click();
    setInput(p, '#alpaca-batch-input', 'aaplUSDT');
    p.document.querySelector('#alpaca-batch-add').click();
    submit(p);
    await waitFor(() => /配置已保存/.test(p.document.querySelector('#save-message').textContent));
    const { markets } = JSON.parse(posts(p)[0].body);
    assert.deepEqual(markets.binance.symbols, ['BTC-USDT', 'BTCUSDT', 'ETHUSDT']);
    assert.deepEqual(markets.alpaca.symbols, ['QQQUSDT', 'QQQ', 'AAPL']);
  } finally { p.close(); }
});

test('copy alert selects the exact saved symbol before interpreting a futures alias', async () => {
  const stored = futuresSettings();
  stored.markets.alpaca.symbols = ['QQQ', 'QQQUSDT'];
  stored.alerts = [{ market: 'alpaca', symbol: 'QQQ', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/alert-batch') {
      stored.alerts.push(...JSON.parse(call.body).alerts);
      stored.revision = 'copy-exact';
      return { status: 200, body: { revision: stored.revision } };
    }
  }, stored);
  try {
    await loaded(p);
    p.document.querySelector('#nav-alerts').click();
    p.document.querySelector('#alerts-list [data-alert-menu]').click();
    p.document.querySelector('[data-alert-action="copy"]').click();
    setInput(p, '#alerts-copy-symbol', 'QQQUSDT');
    p.document.querySelector('#alerts-copy-confirm').click();
    const writes = p.calls.filter(call => call.url === '/api/alert-batch');
    assert.equal(writes.length, 1);
    const body = JSON.parse(writes[0].body);
    assert.equal(body.alerts[0].symbol, 'QQQUSDT');
    assert.equal(body.add_to_watchlist, undefined);
    await waitFor(() => p.document.querySelector('#alerts-list tr[data-symbol="QQQUSDT"]'));
  } finally { p.close(); }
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
  let stored = channelSettings(); stored.markets.binance.symbols = ['BTCUSDT', 'ETHUSDT'];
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
    assert.equal(p.document.querySelector('[data-tab="strategies"]'), null);
    assert.equal(p.document.querySelector('#manage-templates').textContent, '管理模板');
    button().click();
    const dialog = p.document.querySelector('#alert-dialog');
    assert.equal(dialog.hidden, false); assert.equal(dialog.getAttribute('aria-modal'), 'true');
    assert.match(dialog.textContent, /BTC\/USDT/);
    assert.equal(p.window.location.href, 'https://monitor.test/');
    assert.equal(dialog.querySelectorAll('.condition-card').length, 1);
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
    assert.equal(dialog.hidden, true); assert.equal(p.document.activeElement.dataset.alertSymbol, 'BTCUSDT');
    assert.equal(posts(p).length, 0); assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v5 named targets save write-only secrets independently and test exact saved target once', async () => {
  let stored = channelSettings();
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
    const savedCard = p.document.querySelector('[data-endpoint-id="target-2"]');
    savedCard.querySelector('.endpoint-more').click();
    savedCard.querySelector('[data-test-endpoint]').click();
    await waitFor(() => /通知服务已接受HTTP请求/.test(savedCard.textContent));
    assert.equal(confirms, 1);
    assert.equal(webhookPosts(p).length, 1);
    assert.equal(JSON.parse(webhookPosts(p)[0].body).webhook_id, 'target-2');
    assert.ok(p.calls.some(call => call.url === '/api/webhook/status?webhook_id=target-2'));
    assert.match(savedCard.textContent, /电话是否拨通请自行确认/);
    assert.equal(posts(p).length, 0);
  } finally { p.close(); }
});

test('v5 independent drafts survive observation, runtime save and guarded discard', async () => {
  let stored = channelSettings(); stored.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/settings' && call.method === 'POST') { stored = { ...stored, ...JSON.parse(call.body), revision: 'runtime-saved' }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
    if (call.url === '/api/watchlist') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'watch-saved', markets: { ...stored.markets, [body.market]: { ...stored.markets[body.market], symbols: body.symbols } } }; return { status: 200, body: { revision: stored.revision } }; }
  }, stored);
  try {
    await loaded(p);
    setInput(p, '[data-endpoint-field="url"]', 'https://fixture.test/draft?SECRET');
    p.document.querySelector('[data-alert-symbol="BTCUSDT"]').click();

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
    assert.deepEqual(Object.keys(JSON.parse(posts(p)[0].body).markets.binance), ['symbols']);
  } finally { p.close(); }
});

test('v5 watch removal verifies other alerts and drops only removed symbol configuration', async () => {
  let stored = channelSettings(); stored.markets.binance.symbols = ['BTCUSDT','ETHUSDT'];
  stored.alerts = stored.markets.binance.symbols.map(symbol => ({ market: 'binance', symbol, strategies: [{ ...realStrategy(), webhook_id: 'default' }] }));
  const p = await authenticatedPage(call => {
    if (call.url === '/api/watchlist') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'removed', markets: { ...stored.markets, binance: { symbols: body.symbols } }, alerts: stored.alerts.filter(alert => body.symbols.includes(alert.symbol)) }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    let confirms = 0; p.window.confirm = () => { confirms++; return true; };
    p.document.querySelector('#watch-table [data-remove-symbol="BTCUSDT"]').click();
    await waitFor(() => p.document.querySelectorAll('#watch-table tbody tr').length === 1);
    assert.equal(confirms, 0);
    assert.equal(p.document.querySelector('[data-alert-symbol="ETHUSDT"]').textContent, '编辑警报');
    assert.equal(posts(p).length, 0); assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('v5 endpoint references block removal and malformed new targets never write', async () => {
  const initial = channelSettings(); initial.markets.binance.symbols = ['BTCUSDT']; initial.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
  const p = await authenticatedPage(() => undefined, initial);
  try {
    await loaded(p);
    p.document.querySelector('[data-remove-endpoint]').click();
    assert.match(p.document.querySelector('#endpoints-message').textContent, /仍被警报或模板使用/);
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
    const initial = channelSettings(); initial.markets.binance.symbols = ['BTCUSDT'];
    let wrote = false;
    const p = await authenticatedPage(call => {
      if (call.url === '/api/symbol-alerts') { wrote = true; if (outcome === 'network') throw new Error('SECRET'); return { status: outcome === 'conflict' ? 409 : outcome === '401' ? 401 : 200, body: { revision: 'new-revision', error: 'SECRET' } }; }
      if (wrote && call.url === '/api/settings') return { status: 200, body: { ...initial, revision: 'new-revision' } };
    }, initial);
    try {
      await loaded(p); p.document.querySelector('[data-alert-symbol]').click();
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
    const initial = channelSettings(); let result = null; let didPost = false;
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
  const initial = channelSettings(); let cooldown = 20; let resolvePost; let result = null;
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
  const initial = channelSettings(); initial.markets.binance.symbols = ['BTCUSDT','ETHUSDT']; initial.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), webhook_id: 'default' }] }];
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
    let stored = channelSettings(); let wrote = false;
    const p = await authenticatedPage(call => {
      if (call.url === '/api/watchlist') { wrote = true; return { status: code === 'mismatch' ? 200 : code, body: { revision: 'new', error: 'SECRET' } }; }
      if (wrote && call.url === '/api/settings') return { status: 200, body: { ...stored, revision: 'new', markets: { ...stored.markets, binance: { symbols: ['BTCUSDT'] } }, webhooks: [] } };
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
    let stored = channelSettings(); let wrote = false;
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
  const initial = channelSettings(); initial.webhooks = []; initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(() => undefined,initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    p.document.querySelector('[data-alert-symbol="QQQ"]').click();
    assert.equal(p.document.querySelector('#alert-target-guidance').hidden,false);
    p.document.querySelector('#save-symbol-alerts').click();
    assert.equal(p.document.querySelector('#inline-channel').hidden, false);
    assert.equal(p.document.querySelector('#save-symbol-alerts').disabled, true);
    assert.equal(p.document.activeElement.dataset.endpointField, 'name');
    assert.match(p.document.querySelector('#alert-target-guidance').textContent, /通知渠道/);
    assert.equal(p.calls.filter(call => call.url === '/api/symbol-alerts').length,0);
    p.document.querySelector('#alert-dialog').dispatchEvent(new p.window.KeyboardEvent('keydown',{ key: 'Escape', bubbles: true }));
    assert.equal(p.document.querySelector('#alert-dialog').hidden,true);
    assert.equal(p.document.activeElement.dataset.alertSymbol,'QQQ');
    assert.equal(p.window.location.href,'https://monitor.test/');
  } finally { p.close(); }
});

test('notification setup runs inline without leaving the stock or losing edits', async () => {
  const initial = channelSettings(); initial.webhooks = []; initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(() => undefined, initial);
  try {
    await loaded(p);
    const get = selector => p.document.querySelector(selector);
    get('[data-market-switch="alpaca"]').click();
    assert.equal(get('[data-market-switch="alpaca"]').getAttribute('aria-pressed'), 'true');
    get('[data-alert-symbol="QQQ"]').click();
    assert.equal(get('#alert-conditions').children.length, 1);
    setInput(p, '#alert-conditions [data-field="threshold_percent"]', '4.25');
    get('#choose-connection').click();
    assert.equal(get('#alert-dialog').hidden, false);
    assert.equal(get('#inline-channel').hidden, false);
    assert.equal(get('#save-symbol-alerts').disabled, true);
    get('#cancel-inline-channel').click();
    assert.equal(get('#save-symbol-alerts').disabled, false);
    assert.equal(get('#tab-monitor').getAttribute('aria-current'), 'page');
    assert.equal(get('#alert-dialog').hidden, false);
    assert.match(get('#alert-dialog-title').textContent, /QQQ/);
    assert.equal(get('#alert-conditions [data-field="threshold_percent"]').value, '4.25');
    assert.equal(p.calls.some(call => call.method === 'POST'), false);
  } finally { p.close(); }
});

test('v5 stale preflight cannot test a target after saved revision changes', async () => {
  let stored = channelSettings(); let resolvePreflight; let pending = false;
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
  },channelSettings());
  try {
    await loaded(p); setInput(p,'[data-endpoint-field="url"]','https://fixture.test/private'); setInput(p,'[data-endpoint-field="headers"]','{"X-Token":"private"}');
    p.document.querySelector('#save-endpoints').click(); await waitFor(() => resolveRead);
    assert.equal(p.document.querySelector('[data-endpoint-field="url"]').value,'');
    assert.equal(p.document.querySelector('[data-endpoint-field="headers"]').value,'');
    resolveRead(); await waitFor(() => /未能核对/.test(p.document.querySelector('#endpoints-message').textContent));
    assert.equal(p.document.querySelector('#save-endpoints').disabled,true);
  } finally { p.close(); }
});

test('incomplete settings, old rule lists and shared market strategies cannot replace saved alerts', async () => {
  for (const invalid of [{ alerts: null }, { webhooks: null }, { templates: null }, { rules: [] },
      { markets: { binance: { symbols: [], strategies: [] }, alpaca: { symbols: [] } } }]) {
    let bad = false;
    const p = await authenticatedPage(call => call.url === '/api/settings' && bad ? { status: 200, body: { ...channelSettings(), ...invalid } } : undefined, channelSettings());
    try {
      await loaded(p); bad = true; p.document.querySelector('#reload-button').click();
      await waitFor(() => p.document.querySelector('#save-message').classList.contains('error'));
      assert.equal(p.document.querySelector('[data-tab="strategies"]'), null);
      assert.equal(p.document.querySelector('#tab-alerts').hidden,false);
      assert.equal(p.document.querySelectorAll('.endpoint-card').length,1);
    } finally { p.close(); }
  }
});

test('v5 modal uses exact duration and symbol-specific empty save removes only that alert', async () => {
  let stored = channelSettings(); stored.markets.binance.symbols = ['BTCUSDT','ETHUSDT'];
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
  let stored = channelSettings(); stored.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'renamed', webhooks: body.webhooks.map(target => ({ id: target.id, name: target.name, configured: true, headers_configured: true })) }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
  },stored);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol]').click();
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
    const p = await authenticatedPage(call => call.url.startsWith('/api/webhook/status?') ? { status: kind === '401' ? 401 : 200, body: { webhook_id: kind === 'wrong-target' ? 'other' : 'default', configured: true, dry_run: true, revision: 'rev-1', cooldown_seconds: kind === 'malformed' ? -1 : 0, last_test: null } } : undefined,channelSettings());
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
  let stored = channelSettings(); stored.webhooks[0].configured = false;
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
  const initial = channelSettings(); initial.markets.alpaca.symbols = ['QQQ'];
  const p = await authenticatedPage(call => call.url === '/api/status' ? { status: 200, body: { ...status(), watch_quotes: [{ market: 'alpaca', symbol: 'QQQ', feed: 'binance-stock-midpoint', status: 'unavailable' }] } } : undefined,initial);
  try {
    await loaded(p); p.document.querySelector('[data-market-switch="alpaca"]').click();
    assert.match(p.document.querySelector('.row-status').textContent,/暂不可用/);
    assert.match(p.document.querySelector('td[data-column="price"]').textContent,/^—/);
  } finally { p.close(); }
});

test('v5 runtime save canonical readback updates only runtime controls and becomes clean', async () => {
  let stored = channelSettings();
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
  const initial = channelSettings(); initial.dry_run = false; initial.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => call.url.startsWith('/api/webhook/status?') ? { status: 200, body: { webhook_id: 'default', configured: true, dry_run: false, revision: 'rev-1', cooldown_seconds: 0, last_test: { webhook_id: 'wrong-target', request_id: 'wrong', event_id: 'wrong', revision: 'rev-1', status: 'accepted', http_status: 200 } } } : undefined,initial);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol]').click();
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
  let stored = channelSettings(); stored.markets.binance.symbols = ['BTCUSDT'];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') { const body = JSON.parse(call.body); stored = { ...stored, revision: 'normalized', alerts: [{ market: body.market, symbol: body.symbol, strategies: body.strategies.map(strategy => ({ ...strategy, window: '1h0m0s', cooldown: '1h0m0s', anchor_tolerance: '2m0s', max_price_age: '2m0s' })) }] }; return { status: 200, body: { revision: stored.revision } }; }
    if (call.url === '/api/settings') return { status: 200, body: stored };
    if (call.url.startsWith('/api/webhook/status?')) return { status: 200, body: { webhook_id: 'default', revision: stored.revision, configured: true, dry_run: true, cooldown_seconds: 0, last_test: null } };
  },stored);
  try {
    await loaded(p); p.document.querySelector('[data-alert-symbol]').click();  setInput(p,'#alert-dialog [data-field="webhook_id"]','default');
    p.document.querySelector('#save-symbol-alerts').click(); await waitFor(() => /保存成功/.test(p.document.querySelector('#alert-message').textContent));
    p.document.querySelector('#close-alert-dialog').click();
    assert.equal(p.document.querySelector('[data-test-endpoint]').disabled,false);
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
  const initial = populated();
  initial.markets.alpaca.symbols = ['BRK.B', 'BRK-B'];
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

test('v3 same-window aggregation prefers valid observations independent of result order for display and sorting', async () => {
  for (const reverse of [false, true]) {
    const initial = populated('ETHUSDT');
    initial.alerts[0].strategies.push({ ...realStrategy(), webhook_id: 'default', id: 's2', anchor_tolerance: '5m' });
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
    const initial = populated('ETHUSDT');
    initial.alerts[0].strategies.push({ ...realStrategy(), webhook_id: 'default', id: 's2', anchor_tolerance: '5m' });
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

test('v3 watch table formats percentages for scanning without erasing tiny signed moves', async () => {
  const initial = populated('ETHUSDT');
 const p=await authenticatedPage(call=>call.url==='/api/status'?{status:200,body:{...status(),last_results:[
  {market:'binance',symbol:'BTCUSDT',window:'1h',status:'observed',price:100,anchor_price:99,change_percent:0.1201258623},
  {market:'binance',symbol:'ETHUSDT',window:'1h',status:'observed',price:100,anchor_price:100,change_percent:-0.004}
 ]}}:undefined,initial);
 try {await loaded(p);await waitFor(()=>!p.document.querySelector('#refresh-status').disabled,'status complete');
 assert.equal(p.document.querySelector('[data-symbol="BTCUSDT"] td[data-column="change"]').textContent,'+0.12%');
 assert.equal(p.document.querySelector('[data-symbol="ETHUSDT"] td[data-column="change"]').textContent,'-<0.01%');
 }finally{p.close();}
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
  const initial = populated('ETHUSDT');
  initial.alerts[0].strategies.push({ ...realStrategy(), webhook_id: 'default', id: 's2', window: '7d' });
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
  const initial = populated('ETHUSDT', 'SOLUSDT');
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
  const initial = populated(); initial.alerts[0].strategies.push({ ...realStrategy(), webhook_id: 'default', id: 's2', window: '7d' });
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

test('result headings show symbol and readable window without exposing internal IDs', async () => {
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') return { status: 200, body: { ...status(), last_results: [
      { rule_id: 'generated-hash-hidden', market: 'binance', symbol: 'BTCUSDT', window: '1h0m0s', status: 'observed', price: 100, anchor_price: 98 },
      { rule_id: 'stock-hash-hidden', market: 'alpaca', symbol: 'BRK.B', window: '168h0m0s', status: 'warming_up' },
      { rule_id: 'internal-result', status: 'warming_up' }
    ] } };
  });
  try {
    await openResultDetails(p); await waitFor(() => p.document.querySelectorAll('.result-card').length === 3, 'result metadata');
    const headings = [...p.document.querySelectorAll('.result-card h3')].map(heading => heading.textContent);
    assert.match(headings[0], /BTCUSDT.*1\s*小时/);
    assert.match(headings[1], /BRK\.B.*7\s*天/);
    assert.equal(headings[2], '未知标的');
    assert.ok(!headings[0].includes('generated-hash-hidden'));
    assert.ok(!headings[1].includes('stock-hash-hidden'));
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
    const username = `  账号 @${'名称'.repeat(130)}！  `;
    setInput(p, '#username', username); setInput(p, '#password', 'x');
    submit(p, 'login-form');
    await waitFor(() => !p.document.querySelector('#app-view').hidden, 'authenticated view');
    const login = p.calls.find(call => call.url === '/api/login');
    assert.deepEqual(JSON.parse(login.body), { username, password: 'x' });
    assert.equal(p.document.querySelector('#username').hasAttribute('maxlength'), false);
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


test('renders real snake_case results safely and refresh never replaces dirty form', async () => {
  const initial = { ...settings(), markets: populated().markets };
  const rawDetail = '<img src=x onerror=alert(1)>';
  let statusCalls = 0;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') {
      statusCalls += 1;
      return { status: 200, body: { running: true, dry_run: true, last_tick: '2026-10-18T02:30:00Z', last_results: [{ rule_id: 'btc-1h', market: 'binance', symbol: 'BTCUSDT', window: '1h', status: 'observed', price: 62000, anchor_price: 62000, quote_time: '2026-10-18T02:29:59Z', anchor_time: '2026-10-18T01:29:00Z', feed: 'spot', detail: rawDetail }] } };
    }
  }, initial);
  try {
    await openResultDetails(p);
    await waitFor(() => p.document.querySelector('#result-list')?.children.length, 'real result rendered');
    const result = p.document.querySelector('#result-list');
    assert.match(result.textContent, /BTCUSDT/);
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


test('offline status refresh marks old results stale but keeps dirty settings', async () => {
  let unavailable = false;
  const p = await authenticatedPage(call => {
    if (call.url === '/api/status') {
      if (unavailable) throw new Error('fixture offline');
      return { status: 200, body: { ...status(), last_results: [{ rule_id: 'fixture-rule', market: 'binance', symbol: 'ETHUSDT', window: '1h', status: 'warming_up' }] } };
    }
  }, { ...settings(), markets: populated().markets });
  try {
    await openResultDetails(p);
    await waitFor(() => p.document.querySelector('#result-list')?.children.length, 'status available');
    setInput(p, '#poll-interval', '42s');
    unavailable = true;
    p.document.querySelector('#refresh-status').click();
    await waitFor(() => !p.document.querySelector('#status-message').hidden, 'offline error');
    assert.match(p.document.querySelector('#status-message').textContent, /上次成功/);
    assert.match(p.document.querySelector('#result-list').textContent, /ETHUSDT/);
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


test('paused rules remain editable while the watch table only waits for active windows', async () => {
  const stored = channelSettings();
  stored.markets.binance.symbols = ['BTCUSDT'];
  stored.alerts = [{ market: 'binance', symbol: 'BTCUSDT', strategies: [{ ...realStrategy(), paused: true, webhook_id: 'default' }] }];
  const p = await authenticatedPage(call => {
    if (call.url === '/api/symbol-alerts') {
      stored.alerts[0].strategies = JSON.parse(call.body).strategies;
      stored.revision = 'paused-after-edit';
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    const get = selector => p.document.querySelector(selector);
    assert.match(get('.row-status').textContent, /警报已暂停/);
    assert.doesNotMatch(get('.row-status').textContent, /部分窗口待采集|未配置警报/);
    get('[data-alert-symbol="BTCUSDT"]').click();
    get('[data-quick="short"]').click();
    get('#save-symbol-alerts').click();
    await waitFor(() => get('#alert-dialog').hidden);
    assert.equal(stored.alerts[0].strategies[0].paused, true);
    assert.equal(stored.alerts[0].strategies[0].window, '5m');
    get('#nav-alerts').click();
    assert.equal(get('[data-alert-toggle]').getAttribute('aria-pressed'), 'false');
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});

test('deleting the unused default channel accepts an empty default without changing notification mode', async () => {
  const stored = channelSettings();
  stored.default_webhook_id = 'default';
  const p = await authenticatedPage(call => {
    if (call.url === '/api/webhooks') {
      assert.deepEqual(JSON.parse(call.body).webhooks, []);
      stored.webhooks = [];
      stored.default_webhook_id = '';
      stored.revision = 'no-default';
      return { status: 200, body: { revision: stored.revision } };
    }
    if (call.url === '/api/settings' && call.method === 'GET') return { status: 200, body: stored };
  }, stored);
  try {
    await loaded(p);
    const get = selector => p.document.querySelector(selector);
    get('#nav-settings').click();
    assert.equal(get('#default-channel').value, 'default');
    get('.endpoint-more').click();
    p.window.confirm = () => true;
    get('[data-remove-endpoint]').click();
    await waitFor(() => get('#endpoints-message').classList.contains('success'));
    assert.equal(get('#default-channel').value, '');
    assert.equal(get('#dry-run').checked, stored.dry_run);
    assert.equal(get('#conflict-reload').hidden, true);
    assert.equal(posts(p).length, 0);
    assert.equal(webhookPosts(p).length, 0);
  } finally { p.close(); }
});
