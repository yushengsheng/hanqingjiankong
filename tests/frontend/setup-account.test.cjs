'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM, VirtualConsole } = require('jsdom');

const assets = path.resolve(__dirname, '../../internal/webpanel/assets');
const setupToken = 'a'.repeat(64);

async function until(check) {
  for (let attempt = 0; attempt < 100; attempt++) {
    if (check()) return;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.fail('Timed out waiting for setup page');
}

async function page(t, token = setupToken) {
  const errors = [];
  const console = new VirtualConsole();
  console.on('jsdomError', error => errors.push(error.message));
  const dom = new JSDOM(fs.readFileSync(path.join(assets, 'setup.html'), 'utf8'), {
    url: `https://setup.test/${token ? '#setup=' + token : ''}`,
    runScripts: 'outside-only', virtualConsole: console
  });
  t.after(() => dom.window.close());
  const requests = [];
  dom.window.fetch = async (url, options = {}) => {
    requests.push({ url, ...options });
    return { ok: true, status: options.method === 'POST' ? 201 : 200,
      json: async () => options.method === 'POST' ? { setup_complete: true } : { enabled: true } };
  };
  dom.window.eval(fs.readFileSync(path.join(assets, 'setup.js'), 'utf8'));
  assert.equal(dom.window.location.hash, '', 'private link fragment is cleared synchronously');
  await until(() => !dom.window.document.getElementById('setup-message').textContent.includes('正在检查'));
  const $ = id => dom.window.document.getElementById(id);
  const submit = (username, password, confirmation = password) => {
    $('username').value = username;
    $('password').value = password;
    $('password-confirm').value = confirmation;
    $('setup-form').dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true }));
  };
  return { dom, $, requests, errors, submit };
}

for (const [name, username, password] of [
  ['Chinese symbols and a one-character password', '  本地账号 @你好！  ', 'x'],
  ['a username longer than the former setup and login limits', '账户'.repeat(150), '短'],
  ['a password longer than the former byte limit', 'owner', '密码'.repeat(150)]
]) {
  test(`setup accepts ${name} without changing the submitted credentials`, async t => {
    const p = await page(t);
    assert.equal(p.$('setup-fields').disabled, false);
    p.submit(username, password);
    await until(() => p.requests.some(request => request.method === 'POST'));
    const post = p.requests.find(request => request.method === 'POST');
    assert.deepEqual(JSON.parse(post.body), { username, password, password_confirm: password });
    assert.equal(post.headers['X-Market-Setup-Token'], setupToken);
    assert.equal(post.credentials, 'omit');
    assert.equal(post.cache, 'no-store');
    assert.equal(post.redirect, 'error');
    await until(() => p.$('password').value === '' && p.$('password-confirm').value === '');
    assert.ok(!p.dom.window.document.body.textContent.includes(setupToken));
    assert.ok(!p.dom.window.document.body.textContent.includes(password));
    assert.equal(p.$('username').hasAttribute('pattern'), false);
    assert.equal(p.$('username').hasAttribute('maxlength'), false);
    assert.deepEqual(p.errors, []);
  });
}

for (const [name, username, password, confirmation] of [
  ['an empty username', '', 'x', 'x'],
  ['an empty password', 'owner', '', ''],
  ['different password confirmations', 'owner', 'x', 'y']
]) {
  test(`setup still rejects ${name} before sending credentials`, async t => {
    const p = await page(t);
    p.submit(username, password, confirmation);
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.equal(p.requests.filter(request => request.method === 'POST').length, 0);
    assert.match(p.$('setup-message').textContent, /请输入用户名和密码.*两次密码一致/);
    assert.equal(p.$('setup-fields').disabled, false);
    assert.deepEqual(p.errors, []);
  });
}

test('setup without the private link stays locked and sends no credentials', async t => {
  const p = await page(t, '');
  assert.equal(p.$('setup-fields').disabled, true);
  assert.equal(p.$('setup-submit').disabled, true);
  p.submit('本地账号', 'x');
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(p.requests.filter(request => request.method === 'POST').length, 0);
  assert.deepEqual(p.errors, []);
});
