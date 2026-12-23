const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const source = fs.readFileSync(__dirname + '/setup.js', 'utf8');
function fixture(hash, replies = [{enabled: true}]) {
  const els = {};
  for (const id of ['setup-form', 'setup-fields', 'setup-message', 'setup-submit', 'username', 'password', 'password-confirm']) els[id] = {value: '', hidden: false, disabled: true, textContent: '', handlers: {}, addEventListener(name, fn) { this.handlers[name] = fn; }};
  els['setup-form'].reset = () => { for (const id of ['username', 'password', 'password-confirm']) els[id].value = ''; };
  const calls = [], replaced = [], events = {};
  const location = {hash, pathname: '/', search: '', replace: path => replaced.push(path)};
  const context = {document: {getElementById: id => els[id]}, location, history: {replaceState: (_, __, path) => {location.hash = '';replaced.push('clear:' + path);}}, URLSearchParams, TextEncoder, addEventListener: (name, fn) => events[name] = fn,
    fetch: async (path, options = {}) => {calls.push({path, options, hash: location.hash});const next = replies.shift();if (next instanceof Error) throw next;return {ok: true, status: 200, json: async () => next};},
    localStorage: {setItem() {throw Error('persistent token storage');}}, sessionStorage: {setItem() {throw Error('persistent token storage');}}};
  vm.runInNewContext(source, context);
  return {els, calls, replaced, events, async flush() {await new Promise(resolve => setImmediate(resolve));}, async submit() {await els['setup-form'].handlers.submit({preventDefault(){}});}};
}
test('fragment is cleared before GET, token only goes in POST header, success wipes secrets and returns to login', async () => {
 const token = 'a'.repeat(64), f = fixture('#setup=' + token, [{enabled:true}, {setup_complete:true}]);
 assert.equal(f.replaced[0], 'clear:/'); await f.flush();
 assert.equal(f.calls.length, 1); assert.equal(f.calls[0].path, '/api/setup');assert.equal(f.calls[0].hash, '');
 assert.equal(JSON.stringify(f.calls[0]).includes(token), false);assert.equal(f.els['setup-submit'].disabled, false);
 f.els.username.value='owner';f.els.password.value='a-private-password-123';f.els['password-confirm'].value='a-private-password-123';await f.submit();
 assert.equal(f.calls[1].options.headers['X-Market-Setup-Token'],token);
 assert.deepEqual(JSON.parse(f.calls[1].options.body),{username:'owner',password:'a-private-password-123',password_confirm:'a-private-password-123'});
 assert.equal(f.els.password.value,'');assert.equal(f.els['password-confirm'].value,'');assert.equal(f.replaced.at(-1),'/');
});
test('missing token cannot submit or present open registration', async () => {
 const f=fixture('');await f.flush();assert.match(f.els['setup-message'].textContent,/从服务器安装输出打开一次性设置链接/);assert.equal(f.els['setup-submit'].disabled,true);
 await f.submit();assert.equal(f.calls.length,1);
});
test('setup rejects empty or mismatched passwords before POST and accepts matching values of any length', async () => {
  for (const value of ['短', '密'.repeat(86)]) {
    const f = fixture('#setup=' + 'a'.repeat(64), [{enabled: true}, {ok: true}]);
    await f.flush();
    f.els.username.value = '例';
    await f.submit();
    f.els.password.value = value;
    await f.submit();
    assert.equal(f.calls.length, 1);
    f.els['password-confirm'].value = value;
    await f.submit();
    assert.equal(f.calls.length, 2);
    assert.equal(f.calls[1].options.method, 'POST');
    assert.equal(JSON.parse(f.calls[1].options.body).password, value);
  }
});
test('ambiguous POST clears drafts, uses fixed error, disables blind retries',async()=>{
 const f=fixture('#setup='+'a'.repeat(64),[{enabled:true},new Error('secret-upstream-password')]);await f.flush();f.els.username.value='owner';f.els.password.value='a-private-password-123';f.els['password-confirm'].value=f.els.password.value;await f.submit();
 assert.equal(f.els.password.value,'');assert.equal(f.els['password-confirm'].value,'');assert.equal(f.els['setup-submit'].disabled,true);assert.equal(f.els['setup-message'].textContent.includes('secret-upstream-password'),false);
 await f.submit();assert.equal(f.calls.length,2);
});
test('already initialized replaces setup page with login',async()=>{const f=fixture('#setup='+'a'.repeat(64),[{enabled:false}]);await f.flush();assert.equal(f.replaced.at(-1),'/');});
test('pagehide wipes input and in-memory submission capability',async()=>{const f=fixture('#setup='+'a'.repeat(64));await f.flush();f.els.password.value='a-private-password-123';f.events.pagehide();assert.equal(f.els.password.value,'');await f.submit();assert.equal(f.calls.length,1);});
