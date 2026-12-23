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
const tick = () => new Promise(resolve => setImmediate(resolve));
const snapshot = {
  updated: '2026-11-26T03:01:12Z', checked: '2026-11-26T03:02:30Z',
  stale: true, sources: [{ name: '示例来源', ok: true, count: 3 }, { name: '另一来源', ok: false }],
  items: [
    { cat: 'VPS', name: 'KVM', brand: 'Hosting', kind: '长期优惠', url: 'https://host.fixture.test/' },
    { cat: 'AI 创作', brand: 'S', name: 'S Music', kind: '待核实', url: 'javascript:void(0)' },
    { cat: 'AI 订阅', brand: 'Vendor', name: 'Pro', price: '$49', orig: '$99', code: 'HOLIDAY', url: 'https://deals.fixture.test/', note: '<em>新客</em>', spec: '年付', region: '英国', expires: '2026-11-30', expiresAt: '2026-11-27T01:00:00Z', verified: '2026-11-26', source: '示例来源' },
    { cat: 'AI 订阅', brand: 'B', name: 'Lite', expires: '2026-11-29', kind: '限时优惠', official: true },
    { cat: 'AI API', name: 'expired', expiresAt: '2026-11-26T03:59:59Z', expires: '2026-11-30' }
  ]
};

async function start(t, view) {
  const { window: w } = new JSDOM(html, { runScripts: 'outside-only', pretendToBeVisual: true, url: 'https://panel.fixture.test/' });
  t.after(() => w.close());
  if (view) w.history.replaceState(view, '');
  w.Date.now = () => w.Date.parse('2026-11-26T04:00:00Z');
  const $ = selector => w.document.querySelector(selector);
  const control = { get: () => structuredClone(snapshot), calls: [], status: 200 };
  w.fetch = async (url, options) => {
    if (url !== '/api/black-friday') return { ok: true, json: async () => responseFor(url, panelStatus()) };
    control.calls.push(options.method);
    return { ok: control.status === 200, status: control.status, json: control.get,
      headers: { get: name => name === 'Date' ? control.httpDate : null } };
  };
  w.eval(script);
  await tick();
  return { $, w, control };
}

test('deals load on demand, prioritize AI, combine filters and never interpret external markup', async t => {
  const { $, w, control } = await start(t);
  assert.deepEqual(control.calls, []);
  $('#tab-black-friday').click();
  await tick();
  assert.deepEqual(control.calls, ['GET']);
  assert.equal($('.page-heading h1').textContent, '黑色星期五');
  assert.equal($('#deals-total').textContent, '4 条优惠 · 3 家 AI 厂商');
  assert.equal($('#deals-countdown').textContent, '距黑五还有 1 天');
  assert.match($('#deals-updated').textContent, /2026-11-26 11:01/);
  assert.match($('#deals-sources summary').textContent, /1\/2/);
  assert.match($('#deals-sources ul').textContent, /另一来源.*未更新/);
  assert.equal($('#deals-message').hidden, false);
  assert.equal($('.deal-card h3').textContent, 'Vendor Pro');
  assert.equal($('.deal-card s').textContent, '$99');
  assert.equal($('.deal-note').textContent, '<em>新客</em>');
  assert.equal($('.deal-note em'), null);
  assert.match($('.deal-meta').textContent, /2026-11-27 09:00/);
  assert.match($('.deal-footer').textContent, /示例来源.*2026-11-26/);
  assert.equal($('.deal-card a').rel, 'external noopener noreferrer');
  assert.equal($('#deals-grid').lastElementChild.querySelector('a'), null);
  assert.equal($('#deals-grid').textContent.includes('expired'), false);

  $('[data-category="AI"]').click();
  assert.equal($('#deals-grid').childElementCount, 3);
  $('[data-category="AI 订阅"] span').click();
  assert.equal($('#deals-grid').childElementCount, 2);
  assert.equal($('#deals-brand').options.length, 3);
  $('[data-deals-filter="limited"]').click();
  $('[data-deals-filter="official"]').click();
  assert.equal($('#deals-grid').childElementCount, 1);
  assert.equal($('.deal-card h3').textContent, 'B Lite');
  $('[data-deals-filter="limited"]').click();
  $('[data-deals-filter="official"]').click();
  $('[data-deals-filter="soon"]').click();
  assert.equal($('#deals-grid').childElementCount, 1);
  $('[data-deals-filter="code"]').click();
  $('#deals-search').value = '英国 holiDAY';
  $('#deals-search').dispatchEvent(new w.Event('input'));
  let copied;
  w.navigator.clipboard = { writeText: async value => { copied = value; } };
  $('.deal-code button').click();
  await tick();
  assert.equal(copied, 'HOLIDAY');
  assert.equal($('.deal-code button').textContent, '已复制');
  $('#deals-brand').value = 'B';
  $('#deals-brand').dispatchEvent(new w.Event('change'));
  assert.equal($('#deals-empty').hidden, false);
  $('#deals-reset').click();
  assert.equal($('#deals-grid').childElementCount, 4);
  assert.equal($('#deals-reset').hidden, true);
  assert.equal($('.save-bar').hidden, true);
  assert.deepEqual(control.calls, ['GET']);
});

test('restored page reads once, refresh tolerates errors, expired session discards the page', async t => {
  const { $, control } = await start(t, { tab: 'black-friday' });
  assert.deepEqual(control.calls, ['GET']);
  assert.equal($('#black-friday-panel').hidden, false);
  control.status = 503;
  $('#refresh-status').click();
  await tick();
  assert.equal($('#deals-retry').hidden, false);
  assert.equal($('#deals-grid').childElementCount, 4);
  control.get = () => ({ checked: snapshot.checked, items: [] });
  control.status = 200;
  $('#deals-retry').click();
  await tick();
  assert.equal($('#deals-grid').childElementCount, 0);
  assert.equal($('#deals-empty').hidden, false);
  control.status = 401;
  $('#refresh-status').click();
  await tick();
  assert.equal($('#login-view').hidden, false);
  assert.equal($('#black-friday-panel'), null);
});

test('late reads cannot replace a newer snapshot after navigation', async t => {
  const { $, control } = await start(t);
  let release;
  control.get = () => new Promise(resolve => { release = resolve; });
  $('#tab-black-friday').click();
  await tick();
  $('#tab-monitor').click();
  control.get = () => ({ items: [{ name: '新活动', cat: 'AI Agent' }] });
  $('#tab-black-friday').click();
  await tick();
  release(snapshot);
  await tick();
  assert.equal($('.deal-card h3').textContent, '新活动');
  assert.deepEqual(control.calls, ['GET', 'GET']);
});

test('filtering and unchanged reads retain matching cards in order, price changes invalidate them', async t => {
  const { $, w, control } = await start(t, { tab: 'black-friday' });
  const grid = $('#deals-grid'), original = [...grid.children];
  const input = $('#deals-search');
  input.value = 'music';
  input.dispatchEvent(new w.Event('input'));
  assert.equal(grid.childElementCount, 1);
  assert.equal(grid.firstElementChild, original.at(-1));
  $('#deals-reset').click();
  assert.equal(grid.childElementCount, original.length);
  assert.equal(grid.lastElementChild, original.at(-1));
  assert.deepEqual([...grid.children].map(card => card.textContent), original.map(card => card.textContent));
  const retained = grid.firstElementChild;
  $('#refresh-status').click();
  await tick();
  assert.equal(grid.firstElementChild, retained);
  control.get = () => ({ checked: snapshot.checked, items: [{ ...snapshot.items[2], price: '$23' }] });
  $('#refresh-status').click();
  await tick();
  assert.equal(grid.childElementCount, 1);
  assert.equal($('.deal-offer strong').textContent, '$23');
  assert.deepEqual(control.calls, ['GET', 'GET', 'GET']);
});

test('the same-origin HTTP clock governs Beijing dates and exact deadlines through an outage', async t => {
  const { $, w, control } = await start(t);
  // Local clock is a week ahead. The cutoff is the first instant of the following Beijing day.
  w.Date.now = () => w.Date.parse('2026-12-03T15:59:31Z');
  control.httpDate = 'Thu, 26 Nov 2026 15:59:31 GMT';
  control.get = () => ({ checked: snapshot.checked, items: [
    { ...snapshot.items[3], expires: '2026-11-26' },
    { ...snapshot.items[2], expiresAt: '2026-11-26T16:00:00Z' }
  ] });
  $('#tab-black-friday').click();
  await tick();
  assert.equal($('#deals-countdown').textContent, '距黑五还有 1 天');
  $('[data-deals-filter="soon"]').click();
  assert.equal($('#deals-grid').childElementCount, 2);
  control.status = 503;
  control.httpDate = null;
  w.Date.now = () => w.Date.parse('2026-12-03T16:00:00Z');
  $('#refresh-status').click();
  await tick();
  assert.equal($('#deals-grid').childElementCount, 0);
  assert.equal($('#deals-countdown').textContent, '今天是黑色星期五');
});

test('a slow or failed refresh cannot keep expired offers or defer the next local deadline', async t => {
  const { $, w, control } = await start(t);
  const schedule = w.setTimeout;
  let nextRead;
  w.setTimeout = (task, delay, ...args) => {
    if (task.name === 'read') nextRead = { task, delay };
    return schedule(task, delay, ...args);
  };
  control.get = () => ({ checked: snapshot.checked, items: [
    { ...snapshot.items[2], expiresAt: '2026-11-26T04:01:00Z' },
    { ...snapshot.items[3], expiresAt: '2026-11-26T04:02:00Z' }
  ] });
  $('#tab-black-friday').click();
  await tick();
  assert.equal(nextRead.delay, 60001);
  control.status = 503;
  w.Date.now = () => w.Date.parse('2026-11-26T04:01:00Z');
  const reading = nextRead.task();
  assert.equal($('#deals-grid').childElementCount, 1);
  assert.equal($('#deals-brand').options.length, 2);
  await reading;
  assert.equal($('#deals-total').textContent, '1 条优惠 · 1 家 AI 厂商');
  assert.equal(nextRead.delay, 60001);
  w.Date.now = () => w.Date.parse('2026-11-26T04:02:00Z');
  await nextRead.task();
  assert.equal($('#deals-grid').childElementCount, 0);
  assert.equal($('#deals-empty').hidden, false);
  assert.equal($('#deals-retry').hidden, false);
});

test('first empty snapshot is retried while visible and the countdown follows Beijing dates', async t => {
  const { $, w, control } = await start(t);
  const schedule = w.setTimeout;
  let nextRead;
  w.setTimeout = (task, delay, ...args) => {
    if (task.name === 'read' && delay === 15000) nextRead = task;
    return schedule(task, delay, ...args);
  };
  control.get = () => ({ items: [], refreshing: false, checked: '' });
  $('#tab-black-friday').click();
  await tick();
  assert.equal($('#deals-empty').hidden, true);
  assert.equal(typeof nextRead, 'function');
  w.Date.now = () => w.Date.parse('2026-11-26T16:00:00Z');
  control.get = () => structuredClone(snapshot);
  await nextRead();
  assert.equal($('#deals-countdown').textContent, '今天是黑色星期五');
  assert.equal($('#deals-grid').childElementCount, 4);
  w.Date.now = () => w.Date.parse('2026-11-30T09:00:00Z');
  $('#refresh-status').click();
  await tick();
  assert.equal($('#deals-countdown').textContent, '今天是网络星期一');
  assert.equal($('#deals-grid').childElementCount, 2);
});
