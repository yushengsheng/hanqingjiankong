'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM, VirtualConsole } = require('jsdom');
const { now, fullStatus, panelStatus, responseFor } = require('./panel-status-fixture.cjs');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const html = fs.readFileSync(path.join(assets, 'index.html'), 'utf8');
const script = fs.readFileSync(path.join(assets, 'app.js'), 'utf8');

async function until(condition, label) {
  for (let i = 0; i < 200; i++) {
    if (condition()) return;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.fail(`Timed out waiting for ${label}`);
}
async function boot(t, status) {
  const errors = [], calls = [], unexpected = [];
  const console = new VirtualConsole();
  console.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(html, { url: 'https://panel.fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole: console });
  const w = dom.window, $ = selector => w.document.querySelector(selector);
  const RealDate = w.Date;
  w.Date = class extends RealDate { constructor(...args) { super(...(args.length ? args : [now])); } static now() { return RealDate.parse(now); } };
  t.after(() => { w.close(); assert.deepEqual(unexpected, []); assert.deepEqual(errors, []); });
  w.fetch = async (url, options) => {
    const target = new URL(url, w.location.href);
    calls.push({ url, ...options });
    const body = responseFor(target.pathname, status);
    if (target.origin !== w.location.origin || options.method !== 'GET' || body === undefined) unexpected.push(`${options.method} ${target.href}`);
    return { ok: true, status: 200, json: async () => structuredClone(body ?? {}) };
  };
  w.eval(script);
  await until(() => $('#status-updated')?.textContent.startsWith('状态读取于') && !$('#refresh-status').disabled, 'initial status');
  return { $, w, calls };
}
const symbols = ($, side) => [...$(`#extreme-${side}-list`).querySelectorAll('.rank-symbol')].map(el => el.textContent);
const snapshot = $ => ({ up: symbols($, 'gainers'), down: symbols($, 'losers'), markup: [...$('#extreme-panel').querySelectorAll('.ranking-board')].map(el => el.outerHTML) });

test('panel GET /api/status uses its explicit header, unchanged URL and read-only fetch policy', async t => {
  const { $, calls } = await boot(t, panelStatus());
  $('#refresh-status').click();
  await until(() => calls.filter(call => call.url === '/api/status').length === 2 && !$('#refresh-status').disabled, 'manual refresh');
  for (const call of calls) {
    assert.equal(call.method, 'GET');
    assert.equal(call.credentials, 'same-origin');
    assert.equal(call.cache, 'no-store');
    assert.equal(call.body, undefined);
    assert.equal(call.headers.Accept, 'application/json');
    assert.ok(call.signal);
    if (new URL(call.url, 'https://panel.fixture.test').pathname === '/api/status') {
      assert.equal(call.url, '/api/status', 'no query-string or alternate status route');
      assert.equal(call.headers['X-Market-Watch-View'], 'panel');
      assert.deepEqual(Object.keys(call.headers).sort(), ['Accept', 'X-Market-Watch-View']);
    } else assert.equal(call.headers['X-Market-Watch-View'], undefined, 'header only opts status into panel serialization');
  }
});

test('removing only legacy crypto boards leaves dedicated spot/futures UI byte-identical', async t => {
  const full = await boot(t, fullStatus()), reduced = await boot(t, panelStatus());
  for (const view of [full, reduced]) view.$('#tab-extreme').click();
  assert.deepEqual(snapshot(full.$), snapshot(reduced.$));
  for (const view of [full, reduced]) {
    assert.deepEqual(symbols(view.$, 'gainers'), ['SPOTUPUSDT']);
    assert.deepEqual(symbols(view.$, 'losers'), ['SPOTDOWNUSDT']);
    view.$('[data-extreme-crypto="binance_futures"]').click();
    assert.deepEqual(symbols(view.$, 'gainers'), ['FUTUREUPUSDT']);
    assert.deepEqual(symbols(view.$, 'losers'), ['FUTUREDOWNUSDT']);
  }
  assert.deepEqual(snapshot(full.$), snapshot(reduced.$));
  for (const view of [full, reduced]) {
    view.$('[data-extreme-crypto="binance"]').click();
    assert.deepEqual(symbols(view.$, 'gainers'), ['SPOTUPUSDT']);
  }
});

test('partial dedicated boards never mix legacy rows or the other crypto market', async t => {
  const status = fullStatus();
  delete status.extreme_status.spot_gainers;
  delete status.extreme_status.futures_gainers;
  status.extreme_status.futures_losers = { '24h': [] };
  status.extreme_status.spot_losers['24h'].push({ symbol: 'WRONGMARKETUSDT', market: 'binance_futures', price: 1, change: -1 });
  const { $ } = await boot(t, status);
  $('#tab-extreme').click();
  assert.deepEqual(symbols($, 'gainers'), []);
  assert.deepEqual(symbols($, 'losers'), ['SPOTDOWNUSDT']);
  $('[data-extreme-crypto="binance_futures"]').click();
  assert.deepEqual(symbols($, 'gainers'), []);
  assert.deepEqual(symbols($, 'losers'), []);
  assert.doesNotMatch($('#extreme-panel').textContent, /LEGACY|WRONGMARKET/);
});

test('legacy-only fixtures remain spot-compatible without reusing mixed boards for futures', async t => {
  const status = fullStatus();
  for (const prefix of ['spot', 'futures']) for (const side of ['gainers', 'losers']) delete status.extreme_status[`${prefix}_${side}`];
  const { $ } = await boot(t, status);
  $('#tab-extreme').click();
  assert.deepEqual(symbols($, 'gainers'), ['LEGACYSPOTUSDT']);
  assert.deepEqual(symbols($, 'losers'), ['LEGACYDOWNUSDT']);
  $('[data-extreme-crypto="binance_futures"]').click();
  assert.deepEqual(symbols($, 'gainers'), []);
  assert.deepEqual(symbols($, 'losers'), []);
});
