'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM } = require('jsdom');
const { panelStatus, responseFor } = require('./panel-status-fixture.cjs');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const html = fs.readFileSync(path.join(assets, 'index.html'), 'utf8');
const script = fs.readFileSync(path.join(assets, 'app.js'), 'utf8');
const settled = () => new Promise(resolve => setImmediate(resolve));

async function boot(t, view, responses = {}) {
  const { window: w } = new JSDOM(html, { runScripts: 'outside-only', pretendToBeVisual: true, url: 'https://market.test/' });
  t.after(() => w.close());
  if (view) w.history.replaceState(structuredClone(view), '');
  const requests = [];
  let signedOut = false;
  w.fetch = async url => {
    const route = new URL(url, w.location.href).pathname;
    requests.push(route);
    if (route === '/api/logout') signedOut = true;
    const expired = signedOut && route === '/api/session';
    return { ok: !expired, status: expired ? 401 : 200, json: async () => responses[route] || responseFor(route, panelStatus()) || {} };
  };
  w.eval(script);
  await settled();
  const $ = selector => w.document.querySelector(selector);
  assert.equal($('#settings-fields').disabled, false);
  return { $, requests, history: w.history };
}

test('refresh restores the selected market and list before loading quotes, without extra navigation', async t => {
  let page = await boot(t);
  for (const [market, scope] of [['alpaca', 'watch'], ['alpaca', 'alerts'], ['binance', 'alerts'], ['binance', 'watch'], ['binance', 'all']]) {
    page.$(`[data-market-switch="${market}"]`).click();
    page.$(`[data-scope="${scope}"]`).click();
    assert.deepEqual(structuredClone(page.history.state), { tab: 'monitor', market, scope });
    assert.equal(page.history.length, 1);
    page = await boot(t, page.history.state);
    assert.equal(page.$('[data-market-switch][aria-pressed="true"]').dataset.marketSwitch, market);
    assert.equal(page.$('[data-scope][aria-pressed="true"]').dataset.scope, scope);
    if (market === 'alpaca') assert.ok(!page.requests.includes('/api/markets'));
  }
});

test('invalid equity scope falls back to spot and logout clears the selected list', async t => {
  const { $, history } = await boot(t, { market: 'alpaca', scope: 'all' });
  assert.equal($('[data-market-switch="binance"]').getAttribute('aria-pressed'), 'true');
  assert.equal($('[data-scope="all"]').getAttribute('aria-pressed'), 'true');
  $('[data-market-switch="alpaca"]').click();
  $('#logout-button').click();
  await settled();
  assert.equal($('#login-view').hidden, false);
  assert.equal(history.state, null);
});

test('settings keep their own page and previous market, not drafts, across independent browser tabs', async t => {
  const stock = await boot(t);
  stock.$('[data-market-switch="alpaca"]').click();
  stock.$('[data-scope="alerts"]').click();
  stock.$('#watch-view').click();
  stock.$('#mode-indicator').click();
  stock.$('#poll-interval-amount').value = '88';
  const other = await boot(t);
  other.$('#nav-settings').click();
  assert.deepEqual(structuredClone(stock.history.state), { tab: 'runtime', market: 'alpaca', scope: 'alerts', details: true });
  const updated = { ...responseFor('/api/settings'), poll_interval: '45s' };
  const page = await boot(t, stock.history.state, { '/api/settings': updated });
  assert.equal(page.$('#runtime-section').hidden, false);
  assert.equal(page.$('#poll-interval-amount').value, '45');
  assert.equal(page.requests.includes('/api/markets'), false);
  page.$('#tab-monitor').click();
  assert.equal(page.$('#watch-view').getAttribute('aria-pressed'), 'true');
  assert.equal(page.$('[data-market-switch="alpaca"]').getAttribute('aria-pressed'), 'true');
  assert.equal(page.$('[data-scope="alerts"]').getAttribute('aria-pressed'), 'true');
  const connections = await boot(t, other.history.state);
  assert.equal(connections.$('#connections-panel').hidden, false);
  assert.equal(connections.history.length, 1);
});

test('refresh reopens the template list or filtered history with newly loaded data', async t => {
  const first = await boot(t);
  first.$('#nav-alerts').click();
  first.$('#tab-strategies').click();
  const templates = await boot(t, first.history.state);
  assert.equal(templates.$('#alerts-panel').hidden, false);
  assert.equal(templates.$('#strategies-panel').hidden, false);
  templates.$('#close-template-manager').click();
  assert.equal(templates.history.state.templates, undefined);
  templates.$('#tab-history').click();
  templates.$('[data-history-filter="alpaca"]').click();
  const history = await boot(t, templates.history.state);
  assert.equal(history.$('#alert-history-details').open, true);
  assert.equal(history.$('[data-history-filter="alpaca"]').getAttribute('aria-pressed'), 'true');
  assert.ok(history.requests.includes('/api/status'));
});

test('system status restores expanded sections, rereads diagnostics only when open and clears state on logout', async t => {
  const page = await boot(t);
  page.$('#tab-status').click();
  assert.equal(page.requests.includes('/api/diagnostics'), false);
  page.$('#result-details').open = page.$('#runtime-diagnostics').open = true;
  await new Promise(resolve => setTimeout(resolve, 0));
  const current = await boot(t, page.history.state);
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(current.$('#results-section').hidden, false);
  assert.equal(current.$('#result-details').open, true);
  assert.equal(current.$('#runtime-diagnostics').open, true);
  assert.equal(current.requests.filter(url => url === '/api/diagnostics').length, 1);
  current.$('#logout-button').click();
  await settled();
  assert.equal(current.history.state, null);
});

test('pagination waits for fresh rows before clamping a restored page', async t => {
  const many = { market: 'binance', items: Array.from({ length: 42 }, (_, i) => ({ symbol: 'DEMO' + i + 'USDT', price: 1, volume: 100 - i })) };
  const first = await boot(t, null, { '/api/markets': many });
  first.$('#monitor-panel').scrollIntoView = () => {};
  first.$('#next-page').click();
  first.$('#next-page').click();
  const third = await boot(t, first.history.state, { '/api/markets': many });
  assert.equal(third.$('#page-number').textContent, '3 / 3');
  const shrunk = await boot(t, third.history.state);
  assert.equal(shrunk.$('#page-number').textContent, '1 / 1');
  assert.equal(shrunk.history.state.page, undefined);
});

test('unknown view names cannot select a hidden dialog or break navigation', async t => {
  const page = await boot(t, { tab: 'strategies"]', market: 'alpaca', scope: 'watch', page: -1, diagnostics: true, templates: true });
  assert.equal(page.$('#monitor-panel').hidden, false);
  assert.equal(page.$('#strategies-panel').hidden, true);
  assert.equal(page.requests.includes('/api/diagnostics'), false);
  assert.deepEqual(structuredClone(page.history.state), { tab: 'monitor', market: 'alpaca', scope: 'watch' });
});
