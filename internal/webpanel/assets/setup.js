(() => {
  'use strict';
  // Clear the fragment synchronously, before any fetch or asynchronous work.
  let token = new URLSearchParams(location.hash.slice(1)).get('setup') || '';
  history.replaceState(null, '', location.pathname + location.search);
  if (!/^[a-f0-9]{64}$/.test(token)) token = '';
  const byId = id => document.getElementById(id);
  const form = byId('setup-form'), fields = byId('setup-fields');
  const message = byId('setup-message'), submit = byId('setup-submit');
  const username = byId('username'), password = byId('password'), confirm = byId('password-confirm');
  let enabled = false, busy = false;
  const wipe = () => { password.value = ''; confirm.value = ''; };
  const lock = () => { enabled = false; fields.disabled = true; submit.disabled = true; };
  addEventListener('pagehide', () => { token = ''; wipe(); lock(); });
  form.addEventListener('submit', async event => {
    event.preventDefault();
    if (!enabled || !token || busy) return;
    const length = new TextEncoder().encode(password.value).length;
    if (!/^[A-Za-z0-9_-]{1,40}$/.test(username.value) || length < 16 || length > 256 || password.value !== confirm.value) {
      message.textContent = '请检查用户名；密码需16至256字节，两次输入必须一致。';
      return;
    }
    busy = true;
    lock();
    let body = JSON.stringify({username: username.value, password: password.value, password_confirm: confirm.value});
    try {
      const response = await fetch('/api/setup', {
        method: 'POST', credentials: 'omit', cache: 'no-store', redirect: 'error',
        headers: {'Content-Type': 'application/json', 'X-Market-Setup-Token': token}, body
      });
      body = '';
      wipe();
      if (response.status === 409) { token = ''; location.replace('/'); return; }
      if (!response.ok) throw new Error('setup rejected');
      const result = await response.json();
      if (result.setup_complete !== true) throw new Error('setup outcome uncertain');
      token = '';
      form.reset();
      message.textContent = '账户已保存，请使用刚设置的账户重新登录。';
      location.replace('/');
    } catch (_) {
      // Never render upstream errors or retry an uncertain write automatically.
      message.textContent = '设置未确认完成。请刷新检查：若已完成会进入登录；否则重新打开安装终端的一次性设置链接。';
      token = '';
    } finally { body = ''; wipe(); busy = false; }
  });
  lock();
  (async () => {
    try {
      const response = await fetch('/api/setup', {credentials: 'omit', cache: 'no-store', redirect: 'error'});
      if (!response.ok) throw new Error('status unavailable');
      const status = await response.json();
      if (status.enabled === false) { token = ''; location.replace('/'); return; }
      if (status.enabled !== true) throw new Error('status invalid');
      if (!token) { message.textContent = '从服务器安装输出打开一次性设置链接'; return; }
      message.textContent = '请设置你的用户名和密码。此链接只能使用一次。';
      enabled = true;
      fields.disabled = false;
      submit.disabled = false;
    } catch (_) { message.textContent = '无法检查设置状态，请确认HTTPS连接后刷新。'; }
  })();
})();
