  function message(element, text, kind = '') {
    element.textContent = text;
    element.className = `notice ${kind}`.trim();
    element.hidden = !text;
  }

  async function api(path, { method = 'GET', body, controller = new AbortController() } = {}) {
    const headers = { Accept: 'application/json' };
    if (method === 'GET' && path === '/api/status') headers['X-Market-Watch-View'] = 'panel';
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
      return data;
    } catch (error) {
      if (error.status) throw error;
      throw new Error(error.name === 'AbortError' ? '请求超时，请检查网络后重试。' : '无法连接服务器，请检查网络后重试。');
    } finally { window.clearTimeout(timeout); }
  }

  function showLogin(text = '', kind = '') {
    resetEquation();
    invalidateDiagnostics();
    state.csrf = '';
    state.authenticated = false;
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    window.clearTimeout(stockRankExpiryTimer);
    state.statusBusy = false;
    state.webhookStatus = null;
    state.webhookStatusBusy = false;
    state.webhookStatusError = '';
    state.webhookTesting = false;
    state.webhookAttempt = null;
    state.webhookNotice = '';
    state.loading = false;
    state.saving = false;
    state.watchSaving = false;
    state.baseline = null;
    state.modern = false; state.alertEditor = null; state.alertDrafts.clear(); state.symbolAppliedTemplate.clear(); state.templateDrafts = []; state.templateEditor = null; state.templateDirty = false; state.endpointDirty = false; state.endpointTests.clear(); state.historyFilter = 'all'; state.recentEvents = [];
    state.extremeMarket = state.extremeCrypto = 'binance'; state.extremeWindow = {}; state.extremeStatus = state.stockExtremeStatus = null;
    state.stockRankNeedsRefresh = true;
    state.stockWatchDisplay = null;
    state.stockWatchDisplayCurrent = false;
    state.extremeEdits = {}; state.extremeNotices = {}; state.extremeSaving = null;
    resetStockDirectory();
    resetSpotDirectory();
    resetBinanceCatalogEditor();
    state.templateEdits.clear(); state.templateEditorInitial = '';
    state.revision = '';
    state.dirty = false;
    state.conflict = false;
    $('#app-view').hidden = true;
    $('#runtime-control').hidden = true;
    renderSavedRuntime();
    $('#runtime-toggle').inert = false;
    $('#runtime-toggle').setAttribute('aria-expanded', 'false');
    $('#login-view').hidden = false;
    $('#configuration-slot').replaceChildren();
    $('#password').value = '';
    $('#login-fields').disabled = false;
    $('#login-button').textContent = '登录';
    message($('#login-message'), text, kind);
  }

  async function loadAuthenticated(csrf) {
    resetEquation();
    invalidateDiagnostics();
    if (typeof csrf !== 'string' || !csrf) throw new Error('服务器未返回安全令牌，请重新登录。');
    state.csrf = csrf;
    state.authenticated = true;
    state.epoch += 1;
    window.clearTimeout(state.statusTimer);
    state.statusBusy = false;
    state.stockRankNeedsRefresh = true;
    state.stockWatchDisplay = null;
    state.stockWatchDisplayCurrent = false;
    resetStockDirectory();
    resetSpotDirectory();
    resetBinanceCatalogEditor();
    $('#password').value = '';
    $('#login-view').hidden = true;
    $('#app-view').hidden = false;
    $('#connection-badge').textContent = '已登录';
    $('#retry-settings').hidden = true;
    message($('#page-message'), '');
    mountConfiguration();
    await reloadSettings(false);
    if (state.authenticated) await refreshStatus();
  }

  async function restoreSession() {
    $('#login-fields').disabled = true;
    $('#session-retry').hidden = true;
    message($('#login-message'), '正在检查登录状态…');
    try {
      const data = await api('/api/session');
      await loadAuthenticated(data.csrf);
    } catch (error) {
      showLogin(error.status === 401 ? '' : error.message, error.status === 401 ? '' : 'error');
      $('#session-retry').hidden = error.status === 401;
    }
  }

  $('#login-form').addEventListener('submit', async event => {
    event.preventDefault();
    if (!$('#login-form').reportValidity()) return;
    $('#login-fields').disabled = true;
    $('#login-button').textContent = '正在登录…';
    message($('#login-message'), '');
    try {
      const data = await api('/api/login', { method: 'POST', body: { username: $('#username').value.trim(), password: $('#password').value } });
      $('#password').value = '';
      await loadAuthenticated(data.csrf);
    } catch (error) {
      $('#password').value = '';
      showLogin(error.message, 'error');
      $('#password').focus();
    } finally { $('#login-fields').disabled = false; }
  });

  $('#logout-button').addEventListener('click', async () => {
    if (state.saving || state.watchSaving || state.extremeSaving || state.binanceCatalogSaving || state.loggingOut) return;
    if ((state.dirty || hasIndependentDrafts()) && !window.confirm('退出登录将放弃所有未保存的更改，包括新填写的凭据。继续退出吗？')) return;
    state.loggingOut = true;
    invalidateEquation();
    invalidateSpotDirectory();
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
      if (state.authenticated) { updateFormState(); refreshStatus(); syncEquationVisibility(); }
    }
  });
  window.addEventListener('beforeunload', event => {
    if (!state.dirty && !hasIndependentDrafts() && !state.saving && !state.watchSaving && !state.extremeSaving && !state.binanceCatalogSaving) return;
    event.preventDefault();
    event.returnValue = '';
  });
  document.addEventListener('visibilitychange', () => {
    invalidateEquation();
    syncEquationVisibility();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStockRankLastRead();
    if (document.hidden) invalidateSpotDirectory();
    else if (state.authenticated) refreshStatus();
  });
  window.addEventListener('pagehide', () => {
    invalidateEquation();
    invalidateDiagnostics();
    window.clearTimeout(state.statusTimer);
    markStockRankLastRead();
    invalidateSpotDirectory();
    $('#password').value = '';
    if ($('#binance-catalog-key')) $('#binance-catalog-key').value = '';
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted) restoreSession();
  });
  $('#retry-settings').addEventListener('click', () => reloadSettings(false));
  $('#runtime-toggle').addEventListener('click', () => {
    if (state.tab !== 'connections' || !$('#runtime-section')) return;
    const open = $('#runtime-section').hidden;
    showRuntimeEditor(open);
    if (open) $('#dry-run').focus();
  });
  $('#session-retry').addEventListener('click', restoreSession);
  restoreSession();
})();
