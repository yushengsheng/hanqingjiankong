'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');
const { responseFor } = require('./panel-status-fixture.cjs');
const { inputs, until } = require('./render-performance-fixture.cjs');
const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const fakeToken = ['12345', 'x'.repeat(35)].join(':');
const fakeChat = '-12345';

async function page(t, configured = true) {
  const { settings, status } = inputs(1, 1);
  settings.telegram = { configured, enabled: false, sync_all: true };
  const errors = [], posts = [], confirmations = [], virtualConsole = new VirtualConsole();
  virtualConsole.on('jsdomError', error => errors.push(error.name));
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'index.html'), 'utf8'), {
    url: 'https://telegram.fixture.test/', runScripts: 'outside-only', pretendToBeVisual: true, virtualConsole
  });
  const w = dom.window, $ = selector => w.document.querySelector(selector);
  const p = { $, w, posts, settings, confirmations, confirm: true, testResult: 'accepted', http: 200 };
  t.after(() => { w.close(); assert.deepEqual(errors, []); });
  p.input = (selector, value) => {
    $(selector).value = value;
    $(selector).dispatchEvent(new w.Event('input', { bubbles: true }));
  };
  p.dirty = () => !w.dispatchEvent(new w.Event('beforeunload', { cancelable: true }));
  p.settled = () => until(() => $('#settings-fields')?.disabled === false, 'settings settled');
  w.confirm = text => { confirmations.push(text); return p.confirm; };
  w.fetch = async (url, options) => {
    let body, code = 200;
    if (options.method === 'GET') {
      body = url === '/api/settings' ? settings : responseFor(url, status);
      if (!body) errors.push('unexpected GET');
    } else {
      if (options.method !== 'POST' || options.headers['X-CSRF-Token'] !== responseFor('/api/session').csrf ||
          options.credentials !== 'same-origin' || options.cache !== 'no-store') errors.push('invalid POST');
      const request = JSON.parse(options.body);
      if (request.revision !== settings.revision) errors.push('stale revision');
      posts.push({ url, request });
      code = p.http;
      if (code !== 200) body = { error: fakeToken };
      else if (url === '/api/telegram/test') body = { status: p.testResult };
      else if (url === '/api/telegram') {
        settings.revision = 'rev-' + posts.length;
        settings.telegram = { configured: !request.clear, enabled: request.enabled, sync_all: request.sync_all };
        if (p.mismatch) settings.telegram.sync_all = !request.sync_all;
        body = { revision: settings.revision, message: fakeToken };
      } else errors.push('unexpected POST');
    }
    return { status: code, ok: code === 200, json: async () => structuredClone(body) };
  };
  w.eval(fs.readFileSync(path.join(assets, 'app.js'), 'utf8'));
  await p.settled();
  $('#nav-settings').click();
  $('#tab-connections').click();
  assert.equal($('#telegram-section').closest('[hidden]'), null);
  return p;
}

test('Telegram credentials stay write-only and independent from existing settings', async t => {
  const p = await page(t, false), { $, posts } = p;
  assert.equal($('#telegram-enabled').checked, false);
  assert.equal($('#telegram-sync-all').checked, true);
  assert.equal($('#test-telegram').disabled, true);
  assert.equal($('#clear-telegram').hidden, true);
  for (const field of ['#telegram-token', '#telegram-chat-id']) {
    assert.equal($(field).type, 'password');
    assert.equal($(field).name, '');
  }
  p.input('#telegram-token', fakeToken);
  assert.equal(p.dirty(), true);
  assert.equal($('#save-button').hidden, true);
  p.input('#telegram-chat-id', 'invalid');
  $('#save-telegram').click();
  assert.equal(posts.length, 0);
  assert.match($('#telegram-message').textContent, /Chat ID/);
  p.input('#telegram-chat-id', fakeChat);
  p.confirm = false;
  $('#reload-button').click();
  assert.match(p.confirmations.at(-1), /放弃/);
  $('#save-telegram').click();
  $('#save-telegram').click();
  await p.settled();
  assert.equal(posts.length, 1);
  assert.equal(posts[0].url, '/api/telegram');
  assert.ok(posts[0].request.bot_token === fakeToken && posts[0].request.chat_id === fakeChat);
  assert.equal(posts[0].request.enabled, false);
  assert.equal($('#telegram-token').value, '');
  assert.equal($('#telegram-chat-id').value, '');
  assert.ok(!p.w.document.body.textContent.includes(fakeToken));
  assert.equal(p.dirty(), false);
  assert.equal($('#test-telegram').disabled, false);
  $('#telegram-enabled').click();
  $('#telegram-sync-all').click();
  assert.equal($('#test-telegram').disabled, true);
  $('#save-telegram').click();
  await p.settled();
  assert.deepEqual(posts[1].request, { revision: 'rev-1', enabled: true, sync_all: false });
  p.input('#telegram-chat-id', '12345');
  $('#save-telegram').click();
  await p.settled();
  assert.deepEqual(posts[2].request, { revision: 'rev-2', enabled: true, sync_all: false, chat_id: '12345' });
  $('#clear-telegram').click();
  assert.equal(posts.length, 3);
  p.confirm = true;
  $('#clear-telegram').click();
  await p.settled();
  assert.deepEqual(posts[3].request, { revision: 'rev-3', enabled: false, sync_all: true, clear: true });
  assert.equal($('#clear-telegram').hidden, true);
  assert.equal($('#test-telegram').disabled, true);
  assert.equal($('#telegram-sync-all').checked, true);
});

test('Telegram test requires confirmation, uses only saved credentials, and blocks duplicates', async t => {
  const p = await page(t), { $, posts } = p;
  const send = $('#test-telegram');
  p.confirm = false;
  send.click();
  assert.equal(posts.length, 0);
  assert.match(p.confirmations.at(-1), /真实测试/);
  p.confirm = true;
  send.click();
  send.click();
  await p.settled();
  assert.deepEqual(posts, [{ url: '/api/telegram/test', request: { revision: 'render-fixture', confirm: true } }]);
  assert.match($('#telegram-message').textContent, /已接收/);
  assert.equal(send.disabled, true);
  assert.equal(p.dirty(), false);
});

for (const [http, status, notice] of [[200, 'unknown', /可能已送达/], [200, 'failed', /失败/],
  [200, 'rate_limited', /受限/], [429, '', /受限/], [409, '', /重新载入/]]) {
  test('Telegram test handles ' + (status || http) + ' without leaking details or resending', async t => {
    const p = await page(t), { $ } = p;
    p.http = http;
    p.testResult = status;
    $('#test-telegram').click();
    await p.settled();
    assert.match($('#telegram-message').textContent, notice);
    assert.ok(!p.w.document.body.textContent.includes(fakeToken));
    assert.equal($('#conflict-reload').hidden, http !== 409);
    $('#test-telegram').click();
    assert.equal(p.posts.length, 1);
  });
}

test('Telegram save rejects mismatched readback and clears submitted credentials', async t => {
  const p = await page(t), { $ } = p;
  p.mismatch = true;
  p.input('#telegram-token', fakeToken);
  $('#save-telegram').click();
  await p.settled();
  assert.equal($('#telegram-token').value, '');
  assert.equal($('#conflict-reload').hidden, false);
  assert.equal($('#test-telegram').disabled, true);
  assert.equal($('#save-telegram').disabled, true);
  assert.match($('#telegram-message').textContent, /重新载入/);
});

test('Telegram credentials are discarded when the page is hidden or the session expires', async t => {
  const p = await page(t), { $, w } = p;
  p.input('#telegram-token', fakeToken);
  p.input('#telegram-chat-id', fakeChat);
  w.dispatchEvent(new w.Event('pagehide'));
  assert.equal($('#telegram-chat-id').value, '');
  assert.equal($('#telegram-token').value, '');
  p.http = 401;
  p.input('#telegram-token', fakeToken);
  const tokenField = $('#telegram-token');
  $('#save-telegram').click();
  await until(() => !$('#login-view').hidden, 'session expiry');
  assert.equal(tokenField.value, '');
  assert.equal($('#telegram-section'), null);
  assert.ok(!w.document.body.textContent.includes(fakeToken));
});
