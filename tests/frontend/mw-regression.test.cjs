'use strict';
const { marketResponses } = require('./panel-status-fixture.cjs');
// Real bundled assets. Every network call is synthetic; unknown routes fail closed.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const strategy = () => ({ id: 's1', window: '1h', direction: 'both', threshold_percent: 5, cooldown: '1h', reset_ratio: 0.8, anchor_tolerance: '2m', max_price_age: '2m', webhook_id: 'default' });
const settings = () => ({ revision: 'r1', equity_source: 'binance_stocks', poll_interval: '30s', dry_run: true, telegram: { configured: false, enabled: false, sync_all: true }, markets: { binance: { symbols: ['BTCUSDT'] }, alpaca: { symbols: [] } }, alerts: [], webhooks: [{ id: 'default', name: 'Saved target', configured: true, headers_configured: true }], templates: [{ id: 'tpl_one', name: 'Template', strategies: [strategy()] }] });
const status = () => ({ running: true, dry_run: true, last_results: [], recent_events: [] });
const wait = async (check, label = 'condition') => { for (let i = 0; i < 200; i++) { if (check()) return; await new Promise(r => setTimeout(r, 5)); } assert.fail('Timed out: ' + label); };
async function page(custom = () => undefined, initial = settings(), initialStatus = status()) {
  const fixture = { stored: structuredClone(initial), status: structuredClone(initialStatus), calls: [], errors: [], confirmations: [], confirm: true };
  const vc = new VirtualConsole(); vc.on('jsdomError', error => fixture.errors.push(error.message));
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'), { url: 'https://fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: vc });
  const w = dom.window, d = w.document;
  fixture.window = w; fixture.document = d; fixture.$ = selector => d.querySelector(selector); fixture.close = () => w.close();
  fixture.input = (selector, value) => { const el = fixture.$(selector); el.value = value; el.dispatchEvent(new w.Event('input', { bubbles: true })); };
  fixture.unload = () => { const event = new w.Event('beforeunload', { cancelable: true }); w.dispatchEvent(event); return event.defaultPrevented; };
  fixture.refresh = async () => { fixture.$('#refresh-status').click(); await wait(() => !fixture.$('#refresh-status')?.disabled); };
  w.confirm = text => { fixture.confirmations.push(text); return fixture.confirm; };
  w.fetch = async (url, options = {}) => {
    const call = { url, ...options }; fixture.calls.push(call);
    let result = await custom(call, fixture);
    if (!result) {
      if (url === '/api/session') result = { status: 200, body: { csrf: 'fake-csrf' } };
      else if (url === '/api/settings' && options.method === 'GET') result = { status: 200, body: structuredClone(fixture.stored) };
      else if (url === '/api/status') result = { status: 200, body: structuredClone(fixture.status) };
      else if (options.method === 'GET' && marketResponses[url.split('?')[0]]) result = { status: 200, body: marketResponses[url.split('?')[0]] };
      else throw new Error('Unexpected fixture route: ' + url);
    }
    return { ok: result.status >= 200 && result.status < 300, status: result.status, json: async () => structuredClone(result.body) };
  };
  w.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
  await wait(() => fixture.$('#settings-fields') && !fixture.$('#settings-fields').disabled, 'settings loaded');
  await wait(() => fixture.calls.some(c => c.url === '/api/status') && !fixture.$('#refresh-status').disabled, 'status settled');
  fixture.$('[data-scope="watch"]').click();
  return fixture;
}

async function openDetails(p, selector) {
  p.$(selector === '#result-details' ? '#nav-settings' : '#nav-alerts').click();
  p.$(selector === '#result-details' ? '#tab-status' : '#tab-history').click();
  if (selector === '#result-details') p.$(selector + ' > summary').click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(p.$(selector).open, true);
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
    await openDetails(p, '#result-details');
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

test('history shows rolling 24h windows and actual anchor time', async () => {
  const p = await page();
  try {
    const base = { market: 'binance', symbol: 'BTCUSDT', window: '24h', change_percent: 81, threshold_percent: 80, created_at: '2026-11-15T01:00:00Z', anchor_time: '2026-11-14T13:23:45Z', price: 181, anchor_price: 100 };
    p.status.recent_events = [{ ...base, rule_id: 'day-watch' }];
    await p.refresh();
    await openDetails(p, '#alert-history-details');
    const entries = [...p.document.querySelectorAll('.history-card')];
    assert.match(entries[0].textContent, /滚动窗口/);
    assert.ok(entries[0].textContent.includes('参考时间：2026-11-14 21:23:45 北京时间'));
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW16 history filters crypto, labels last-50 sample and separates trigger from delivery', async () => {
  const p = await page();
  try {
    p.status.recent_events = ['accepted', 'pending', 'failed', 'cancelled', 'expired', 'not_queued', undefined].map((webhook_status, i) => ({ event_id: 'event-' + i, market: 'binance', symbol: 'BTCUSDT', window: '5m', change_percent: 21, threshold_percent: 20, test: false, created_at: new Date().toISOString(), ...(webhook_status ? { webhook_status } : {}) }));
    await p.refresh();
    assert.equal(p.$('#alert-history-details').open, false);
    await openDetails(p, '#alert-history-details');
    p.$('[data-history-filter="binance"]').click();
    assert.equal(p.document.querySelectorAll('.history-card').length, 7);
    assert.match(p.$('#alert-history-section').textContent, /最近.*50.*不.*全部/);
    assert.match(p.$('#alert-history-count').textContent, /最近.*7/);
    const text = p.$('#alert-history-list').textContent;
    assert.match(text, /HTTP.*接受.*不代表.*送达/); assert.match(text, /待发送/); assert.match(text, /发送失败/); assert.match(text, /已取消/); assert.match(text, /已过期/); assert.match(text, /未入队/); assert.match(text, /投递状态未知/);
    assert.match(text, /触发.*不代表.*Telegram.*送达/); assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW15 active template edits guard unload and survive close, Escape and reopen without confirming', async () => {
  const writes = [];
  const p = await page((call, fixture) => {
    if (call.url !== '/api/alert-templates' || call.method !== 'POST') return;
    const body = JSON.parse(call.body);
    if (body.revision !== fixture.stored.revision) return { status: 409, body: {} };
    writes.push(body);
    fixture.stored.templates = body.templates;
    fixture.stored.revision = 'r' + (writes.length + 1);
    return { status: 200, body: { revision: fixture.stored.revision } };
  });
  try {
    p.$('#nav-alerts').click();
    p.$('#tab-strategies').click(); p.$('[data-edit-template="tpl_one"]').click();
    p.input('#template-name-input', 'Unconfirmed template'); p.input('#template-conditions [data-field="threshold_percent"]', '99');
    assert.equal(p.unload(), true);
    p.$('#close-template-dialog').click(); assert.equal(p.unload(), true);
    p.$('[data-edit-template="tpl_one"]').click();
    assert.equal(p.$('#template-name-input').value, 'Unconfirmed template'); assert.equal(p.$('#template-conditions [data-field="threshold_percent"]').value, '99');
    p.$('#template-dialog').dispatchEvent(new p.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    p.$('[data-edit-template="tpl_one"]').click(); assert.equal(p.$('#template-name-input').value, 'Unconfirmed template');
    assert.deepEqual(writes, []);
    p.$('#confirm-template-btn').click();
    await wait(() => p.$('#template-dialog').hidden && !p.unload(), 'confirmed template saved and verified');
    assert.match(p.$('#template-list').textContent, /Unconfirmed template/);
    assert.equal(p.stored.templates[0].strategies[0].threshold_percent, 99);
    p.$('[data-remove-template="tpl_one"]').click();
    await wait(() => !p.$('#template-list').children.length && !p.unload(), 'template deletion verified');
    assert.deepEqual(writes.map(body => body.revision), ['r1', 'r2']);
    assert.deepEqual(p.stored.templates, []);
    assert.deepEqual(p.calls.filter(call => call.url === '/api/settings' || call.url === '/api/alert-templates').map(call => call.method),
      ['GET', 'POST', 'GET', 'POST', 'GET']);
    p.$('#close-template-manager').click();
    p.$('#tab-monitor').click(); p.$('[data-alert-symbol="BTCUSDT"]').click();
    assert.equal(p.$('#apply-template-select').options.length, 1, 'deleting the last template must leave an empty picker');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('MW15 unconfirmed new template survives backdrop closing and global reload cancellation', async () => {
  const p = await page();
  try {
    p.$('#nav-alerts').click();
    p.$('#tab-strategies').click(); p.$('#add-template-button').click(); p.input('#template-name-input', 'New draft');
    p.input('#template-conditions [data-field="threshold_percent"]', 'not numeric');
    p.$('#template-dialog').dispatchEvent(new p.window.MouseEvent('click', { bubbles: true }));
    assert.equal(p.unload(), true);
    p.$('#close-template-manager').click();
    p.confirm = false; p.$('#reload-button').click(); assert.equal(p.confirmations.length, 1);
    p.$('#tab-strategies').click();
    p.$('#add-template-button').click(); assert.equal(p.$('#template-name-input').value, 'New draft'); assert.equal(p.$('#template-conditions [data-field="threshold_percent"]').value, 'not numeric');
    p.$('#close-template-dialog').click(); p.$('#close-template-manager').click();
    p.confirm = true; p.$('#reload-button').click(); await wait(() => /已载入/.test(p.$('#save-message').textContent));
    assert.equal(p.unload(), false); p.$('#tab-strategies').click(); p.$('#add-template-button').click(); assert.equal(p.$('#template-name-input').value, '');
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});

test('a mismatched template readback keeps the editor draft and blocks duplicate submissions', async () => {
  const p = await page((call, fixture) => {
    if (call.url !== '/api/alert-templates' || call.method !== 'POST') return;
    fixture.stored.revision = 'r2';
    return { status: 200, body: { revision: 'r2' } };
  });
  try {
    p.$('#nav-alerts').click();
    p.$('#tab-strategies').click();
    p.$('[data-edit-template="tpl_one"]').click();
    p.input('#template-name-input', 'Unsaved revision');
    p.$('#confirm-template-btn').click();
    await wait(() => /未能核对|冲突/.test(p.$('#template-message').textContent), 'mismatched template readback');
    assert.equal(p.$('#template-dialog').hidden, false);
    assert.equal(p.$('#template-name-input').value, 'Unsaved revision');
    assert.equal(p.unload(), true);
    p.$('#confirm-template-btn').click();
    assert.equal(p.calls.filter(call => call.method === 'POST').length, 1);
    assert.deepEqual(p.errors, []);
  } finally { p.close(); }
});
