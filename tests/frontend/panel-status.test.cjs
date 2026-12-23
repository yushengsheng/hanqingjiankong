'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const { JSDOM, VirtualConsole } = require('jsdom');
const { now, panelStatus, responseFor } = require('./panel-status-fixture.cjs');
const { diagnosticsFixture } = require('./diagnostics-fixture.cjs');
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
    const body = target.pathname === '/api/diagnostics' ? diagnosticsFixture() : responseFor(target.pathname, status);
    if (target.origin !== w.location.origin || options.method !== 'GET' || body === undefined) unexpected.push(`${options.method} ${target.href}`);
    return { ok: true, status: 200, json: async () => structuredClone(body ?? {}) };
  };
  w.eval(script);
  await until(() => $('#status-updated')?.textContent.startsWith('状态读取于') && !$('#refresh-status').disabled, 'initial status');
  return { $, w, calls };
}
test('workspace navigation and manual refresh use only read-only routes and request diagnostics on demand', async t => {
  const { $, w, calls } = await boot(t, panelStatus());
  const buttons = [...w.document.querySelectorAll('[data-tab]:not([hidden])')];
  const diagnosticReads = () => calls.filter(call => call.url === '/api/diagnostics').length;
  assert.equal(diagnosticReads(), 0);
  for (const button of [...buttons, $('#tab-monitor')]) {
    button.click();
    assert.equal(button.getAttribute('aria-current'), 'page');
    assert.equal(w.document.querySelectorAll('.section-nav [aria-current="page"]').length, 1);
    const visible = buttons.filter(item => !w.document.getElementById(item.getAttribute('aria-controls')).closest('[hidden]'));
    assert.deepEqual(visible.map(item => item.id), [button.id]);
    assert.equal(w.document.activeElement, $('.page-heading h1'));
    if (button.dataset.tab === 'status') {
      assert.equal(diagnosticReads(), 0);
      $('#runtime-diagnostics > summary').click();
      await until(() => diagnosticReads() === 1, 'diagnostics on demand');
    }
  }
  assert.equal(diagnosticReads(), 1);
  assert.equal($('#board').hidden, false);
  $('[data-scope="watch"]').click();
  assert.equal($('#watch-table .quote-price').textContent, '123.45');
  $('#refresh-status').click();
  await until(() => calls.filter(call => call.url === '/api/status').length === 2 && !$('#refresh-status').disabled, 'manual refresh');
  for (const call of calls) {
    assert.equal(call.method, 'GET');
    assert.equal(call.credentials, 'same-origin');
    assert.equal(call.cache, 'no-store');
    assert.equal(call.body, undefined);
    assert.equal(call.headers.Accept, 'application/json');
    assert.ok(call.signal);
    assert.deepEqual(Object.keys(call.headers), ['Accept']);
    const route = new URL(call.url, 'https://panel.fixture.test').pathname;
    assert.ok(['/api/session', '/api/settings', '/api/status', '/api/markets', '/api/market-meta', '/api/market-history', '/api/equity-history', '/api/diagnostics', '/api/black-friday'].includes(route));
    if (route === '/api/status') assert.equal(call.url, '/api/status');
  }
});

test('navigation restores focus on Escape and closes after a destination is selected', async t => {
  const { $, w } = await boot(t, panelStatus());
  const menu = $('#menu-toggle');
  menu.click();
  assert.equal(menu.getAttribute('aria-expanded'), 'true');
  assert.equal(w.document.activeElement, $('#tab-monitor'));
  w.document.activeElement.dispatchEvent(new w.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  assert.equal(menu.getAttribute('aria-expanded'), 'false');
  assert.equal(w.document.activeElement, menu);
  menu.click();
  $('#nav-settings').click();
  assert.equal(menu.getAttribute('aria-expanded'), 'false');
  assert.equal(w.document.activeElement, $('.page-heading h1'));
  menu.click();
  assert.equal(w.document.activeElement, $('#nav-settings'));
  $('.topbar .brand').focus();
  assert.equal(menu.getAttribute('aria-expanded'), 'false');
  menu.click();
  $('.topbar').click();
  assert.equal(menu.getAttribute('aria-expanded'), 'false');
  $('#tab-runtime').click();
  assert.equal($('#runtime-section').closest('[hidden]'), null);
  assert.equal(w.document.activeElement, $('.page-heading h1'));
});
