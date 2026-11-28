const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {JSDOM} = require('jsdom');
const html = fs.readFileSync(__dirname + '/setup.html', 'utf8');
const source = fs.readFileSync(__dirname + '/setup.js', 'utf8');
function domFixture(hash, replies = [{enabled:true}]) {
 const dom = new JSDOM(html, {url:'https://panel.example/' + hash, runScripts:'outside-only'});
 const w = dom.window, calls = [];
 w.TextEncoder = TextEncoder;
 w.fetch = async (path, options = {}) => {calls.push({path,options,hash:w.location.hash}); const result=replies.shift();return {ok:true,status:200,json:async()=>result};};
 w.eval(source);
 return {dom,w,calls,async flush(){await new Promise(resolve=>setImmediate(resolve));}};
}
test('real setup HTML defaults locked and script removes fragment before status fetch',async()=>{
 const f=domFixture('#setup='+'a'.repeat(64));
 try {
  assert.equal(f.w.location.hash,'');assert.equal(f.calls[0].hash,'');
  assert.equal(f.w.document.querySelectorAll('input[type="password"]').length,2);
  assert.equal(f.w.document.querySelector('script:not([src])'),null);
  assert.equal(f.w.document.querySelector('style'),null);
  await f.flush();assert.equal(f.w.document.getElementById('setup-fields').disabled,false);
  assert.equal(f.w.document.getElementById('setup-submit').disabled,false);
  assert.equal(f.w.localStorage.length,0);assert.equal(f.w.sessionStorage.length,0);
 } finally {f.dom.window.close();}
});
test('real DOM without token is locked and refuses submitted form',async()=>{
 const f=domFixture('');
 try {await f.flush();const d=f.w.document;
  assert.equal(d.getElementById('setup-fields').disabled,true);assert.equal(d.getElementById('setup-submit').disabled,true);
  assert.match(d.getElementById('setup-message').textContent,/从服务器安装输出打开一次性设置链接/);
  d.getElementById('setup-form').dispatchEvent(new f.w.Event('submit',{bubbles:true,cancelable:true}));await f.flush();assert.equal(f.calls.length,1);
 } finally {f.dom.window.close();}
});
test('real DOM pagehide wipes secrets and locks submission',async()=>{
 const f=domFixture('#setup='+'a'.repeat(64));
 try {await f.flush();const d=f.w.document;d.getElementById('password').value='synthetic-private-password';d.getElementById('password-confirm').value='synthetic-private-password';f.w.dispatchEvent(new f.w.Event('pagehide'));assert.equal(d.getElementById('password').value,'');assert.equal(d.getElementById('password-confirm').value,'');assert.equal(d.getElementById('setup-fields').disabled,true);}finally{f.dom.window.close();}
});
