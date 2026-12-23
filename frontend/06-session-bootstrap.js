  function message(element, text, kind = '') {
    element.textContent = text;
    element.className = `notice ${kind}`.trim();
    element.hidden = !text;
  }

  async function api(path, { method = 'GET', body, onHeaders } = {}) {
    const controller = new AbortController();
    const headers = { Accept: 'application/json' };
    if (method !== 'GET') {
      headers['Content-Type'] = 'application/json';
      if (state.csrf) headers['X-CSRF-Token'] = state.csrf;
    }
    const timeout = window.setTimeout(() => controller.abort(), 15000);
    try {
      const response = await fetch(path, {
        method, headers, credentials: 'same-origin', cache: 'no-store',
        signal: controller.signal, ...(body === undefined ? {} : { body: JSON.stringify(body) })
      });
      let data;
      try { data = await response.json(); } catch { data = {}; }
      if (!response.ok) {
        const error = new Error(typeof data.error === 'string' ? data.error : `请求失败（${response.status}），请稍后重试。`);
        error.status = response.status;
        throw error;
      }
      onHeaders?.(response.headers);
      return data;
    } catch (error) {
      if (error.status) throw error;
      throw new Error(error.name === 'AbortError' ? '请求超时，请检查网络后重试。' : '无法连接服务器，请检查网络后重试。');
    } finally { window.clearTimeout(timeout); }
  }

  // Session checks can overlap before either response establishes a new authenticated epoch.
  let sessionAttempt = 0;

  function showLogin(text = '', kind = '') {
    sessionAttempt++;
    if (window.history.state) window.history.replaceState(null, '');
    clearTelegramInputs();
    invalidateDiagnostics();
    state.csrf = '';
    state.authenticated = false;
    syncBlackFriday();
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    state.statusBusy = false;
    state.webhookTesting = false;
    state.loading = false;
    state.pending = '';
    state.baseline = null;
    state.externalLinks = null;
    state.lastStatus = null;
    state.alertEditor = null; state.alertDrafts.clear(); state.templateEditor = null; state.endpointDirty = false; state.endpointTests.clear(); state.historyFilter = 'all'; state.recentEvents = [];
    state.templateEdits.clear(); state.templateEditorInitial = '';
    state.dirty = false;
    state.conflict = false;
    $('.page-heading').inert = $('#app-view .topbar').inert = false;
    $('#app-view').hidden = true;
    closeNavigation();
    $('#login-view').hidden = false;
    board = null;
    $('.market-actions').replaceChildren();
    document.querySelectorAll('.page-heading .subnav').forEach(el => el.remove());
    $('#navigation-slot').replaceChildren();
    $('#status-slot').replaceChildren();
    $('#configuration-slot').replaceChildren();
    $('#password').value = '';
    $('#login-fields').disabled = false;
    $('#login-button').textContent = '登录';
    message($('#login-message'), text, kind);
  }

  async function loadAuthenticated(csrf) {
    invalidateDiagnostics();
    if (typeof csrf !== 'string' || !csrf) throw new Error('服务器未返回安全令牌，请重新登录。');
    state.csrf = csrf;
    state.authenticated = true;
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    state.statusBusy = false;
    state.lastStatus = null;
    state.recentEvents = [];
    $('#password').value = '';
    $('#login-view').hidden = true;
    $('#app-view').hidden = false;
    $('#retry-settings').hidden = true;
    message($('#page-message'), '');
    const restoreTemplates = window.history.state?.templates === true;
    const epoch = state.epoch;
    mountConfiguration();
    await reloadSettings(false);
    if (epoch !== state.epoch) return;
    if (restoreTemplates && state.tab === 'alerts') openTemplateManager();
    if (state.authenticated) await refreshStatus();
  }

  async function restoreSession() {
    const attempt = ++sessionAttempt;
    $('#login-fields').disabled = true;
    $('#session-retry').hidden = true;
    message($('#login-message'), '正在检查登录状态…');
    try {
      const data = await api('/api/session');
      if (attempt !== sessionAttempt) return;
      await loadAuthenticated(data.csrf);
    } catch (error) {
      if (attempt !== sessionAttempt) return;
      showLogin(error.status === 401 ? '' : error.message, error.status === 401 ? '' : 'error');
      $('#session-retry').hidden = error.status === 401;
    }
  }

  $('#login-form').addEventListener('submit', async event => {
    event.preventDefault();
    if (!$('#login-form').reportValidity()) return;
    const attempt = ++sessionAttempt;
    $('#login-fields').disabled = true;
    $('#login-button').textContent = '正在登录…';
    message($('#login-message'), '');
    try {
      const data = await api('/api/login', { method: 'POST', body: { username: $('#username').value, password: $('#password').value } });
      if (attempt !== sessionAttempt) return;
      $('#password').value = '';
      await loadAuthenticated(data.csrf);
    } catch (error) {
      if (attempt !== sessionAttempt) return;
      $('#password').value = '';
      showLogin(error.message, 'error');
      $('#password').focus();
    } finally { if (attempt === sessionAttempt) $('#login-fields').disabled = false; }
  });

  $('#logout-button').addEventListener('click', async () => {
    if (state.pending || state.loggingOut) return;
    if (hasUnsavedChanges() && !window.confirm('退出登录将放弃所有未保存的更改，包括新填写的凭据。继续退出吗？')) return;
    state.loggingOut = true;
    window.clearTimeout(state.statusTimer);
    updateFormState();
    const epoch = state.epoch;
    try {
      await api('/api/logout', { method: 'POST', body: {} });
      let invalidated = false;
      try { await api('/api/session'); } catch (error) {
        if (error.status === 401) invalidated = true;
        else throw error;
      }
      if (epoch !== state.epoch) return;
      if (!invalidated) throw new Error('服务器仍返回有效会话，未能确认退出。');
      showLogin('已退出登录。');
      $('#username').focus();
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) showLogin('登录已过期，请重新登录。');
      else message($('#page-message'), `${error.message} 尚未确认退出，请重试。`, 'error');
    } finally {
      state.loggingOut = false;
      $('#logout-button').disabled = false;
      if (state.authenticated) { updateFormState(); refreshStatus(); }
    }
  });
  window.addEventListener('beforeunload', event => {
    if (!hasUnsavedChanges() && !state.pending) return;
    event.preventDefault();
    event.returnValue = '';
  });
  document.addEventListener('visibilitychange', () => {
    syncBlackFriday();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStatusLastRead();
    if (!document.hidden && state.authenticated) refreshStatus();
  });
  window.addEventListener('pagehide', () => {
    syncBlackFriday(false);
    clearTelegramInputs();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStatusLastRead();
    $('#password').value = '';
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted) restoreSession();
  });
  $('#retry-settings').addEventListener('click', () => reloadSettings(false));
  const menuToggle = $('#menu-toggle');
  const navigationSlot = $('#navigation-slot');
  function inNavigation(target) {
    return menuToggle.contains(target) || navigationSlot.contains(target);
  }
  function closeNavigation() {
    menuToggle.setAttribute('aria-expanded', 'false');
  }
  menuToggle.addEventListener('click', () => {
    if (menuToggle.getAttribute('aria-expanded') === 'true') return closeNavigation();
    menuToggle.setAttribute('aria-expanded', 'true');
    navigationSlot.scrollTop = 0;
    const current = navigationSlot.querySelector('[aria-current]');
    current?.focus({ preventScroll: true });
    if (current && current.offsetTop + current.offsetHeight > navigationSlot.clientHeight) {
      navigationSlot.scrollTop = current.offsetTop;
    }
  });
  document.addEventListener('click', event => {
    if (menuToggle.getAttribute('aria-expanded') === 'true' &&
        (!inNavigation(event.target) || event.target.closest('a'))) closeNavigation();
  });
  $('.topbar').addEventListener('keydown', event => {
    if (event.key === 'Escape' && menuToggle.getAttribute('aria-expanded') === 'true') {
      closeNavigation();
      menuToggle.focus();
    }
  });
  $('.topbar').addEventListener('focusout', event => {
    if (event.relatedTarget && !inNavigation(event.relatedTarget)) closeNavigation();
  });
  document.addEventListener('keydown', event => {
    if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || event.target.closest('input,textarea,select,[contenteditable]') ||
        state.tab !== 'monitor' || !state.authenticated || state.alertEditor || $('#settings-form')?.inert) return;
    event.preventDefault();
    closeNavigation();
    $('#watch-search')?.focus();
  });
  $('#session-retry').addEventListener('click', restoreSession);
  restoreSession();
})();
