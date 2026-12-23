'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Synthetic inputs only. The bridge exposes existing closure functions inside this test realm.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const windows = ['1m', '5m', '1h', '4h', '24h'];
const pause = () => new Promise(resolve => setTimeout(resolve, 0));
async function until(check, name) {
  const deadline = performance.now() + 10000;
  while (!check() && performance.now() < deadline) await pause();
  assert.ok(check(), 'Timed out: ' + name);
}
function inputs(count = 3, conditions = 2) {
  const symbols = Array.from({ length: count }, (_, i) => `SYN${i}USDT`);
  const now = new Date().toISOString();
  const strategies = i => Array.from({ length: conditions }, (_, j) => ({ id: `condition_${i}_${j}`, window: windows[j], direction: 'both', threshold_percent: 2, cooldown: '30m', reset_ratio: .8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' }));
  const settings = { revision: 'render-fixture', equity_source: 'binance_stocks', dry_run: true, poll_interval: '30s',
    telegram: { configured: false, enabled: false, sync_all: true }, markets: { binance: { symbols }, alpaca: { symbols: [] } },
    alerts: symbols.map((symbol, i) => ({ market: 'binance', symbol, strategies: strategies(i) })),
    webhooks: [{ id: 'default', name: 'Synthetic notification target', configured: true, headers_configured: false }], templates: [] };
  const status = { running: true, dry_run: true, last_tick: now,
    last_results: symbols.flatMap((symbol, i) => strategies(i).map((rule, j) => ({ rule_id: rule.id, market: 'binance', symbol, window: rule.window,
      status: 'observed', price: 12345.6789012345 + i, anchor_price: 12000 + i, change_percent: 2.88065751,
      quote_time: now, anchor_time: new Date(Date.now() - 3600000).toISOString(), feed: 'synthetic' }))),
    watch_quotes: symbols.map((symbol, i) => ({ market: 'binance', symbol, price: 12345.6789012345 + i, quote_time: now, status: 'watching', feed: 'synthetic' })),
    recent_events: Array.from({ length: Math.min(50, count) }, (_, i) => ({ event_id: 'synthetic-event-' + i, rule_id: 'synthetic-rule-' + i, symbol: symbols[i], market: 'binance', created_at: now, quote_time: now, price: 12345.6789012345, change_percent: 3.2, threshold_percent: 2, webhook_status: 'not_queued' })) };
  return { settings, status };
}
async function boot({ directory = assets, count = 3, conditions = 2 } = {}) {
  const fixture = inputs(count, conditions), errors = [], unexpected = [], calls = [], gates = { status: null };
  const console = new VirtualConsole(); console.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(fs.readFileSync(path.join(directory, 'index.html'), 'utf8'), { url: 'https://render.fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: console });
  const w = dom.window, $ = selector => w.document.querySelector(selector);
  const setTimeout = w.setTimeout.bind(w);
  w.setTimeout = (fn, ms, ...args) => ms === 5000 ? 0 : setTimeout(fn, ms, ...args);
  w.confirm = () => true;
  let authenticated = true;
  w.fetch = async (url, options) => {
    calls.push({ url, ...options });
    let body, status = 200;
    const pathname = new URL(url, w.location.href).pathname;
    switch (pathname) {
      case '/api/session': body = authenticated ? { csrf: 'synthetic-render-csrf' } : {}; status = authenticated ? 200 : 401; break;
      case '/api/settings': body = fixture.settings; break;
      case '/api/status': if (gates.status) await gates.status; body = fixture.status; break;
      case '/api/logout': authenticated = false; body = {}; break;
      case '/api/login': authenticated = true; body = { csrf: 'synthetic-render-relogin' }; break;
      default:
        body = options.method === 'GET' && marketResponses[pathname];
        if (!body) { unexpected.push(url); body = {}; status = 404; }
    }
    return { ok: status === 200, status, json: async () => structuredClone(body) };
  };
  const source = fs.readFileSync(path.join(directory, 'app.js'), 'utf8');
  const bridged = source.replace(/\}\)\(\);\s*$/, 'window.__renderBench = {displayNumber, renderStatus, renderAlertHistory, updateView, state};\n})();');
  assert.notEqual(bridged, source, 'test bridge attached to the actual bundle');
  w.eval(bridged);
  await until(() => $('#status-updated')?.textContent.startsWith('状态读取于'), 'initial status');
  $('[data-scope="watch"]').click();
  return { w, $, fixture, gates, errors, unexpected, calls, close: async () => { await pause(); w.close(); }, check: () => { assert.deepEqual(errors, []); assert.deepEqual(unexpected, []); } };
}
module.exports = { boot, inputs, until, pause };
