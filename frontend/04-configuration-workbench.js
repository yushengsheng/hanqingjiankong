  // Keep only navigation choices on this history entry. Data and form values come from fresh reads.
  function restoreView() {
    const view = window.history.state || {};
    const tabs = document.querySelectorAll('[data-tab]');
    state.tab = [...tabs].some(button => button.dataset.tab === view.tab) ? view.tab : 'monitor';
    state.market = 'binance';
    if (markets.includes(view.market) && (view.scope === 'watch' || view.scope === 'alerts' || (view.market === 'binance' && view.scope === 'all'))) {
      state.market = view.market;
      board.scope = view.scope;
      board.details = view.details === true && view.scope !== 'all';
      if (Number.isSafeInteger(view.page) && view.page > 0) board.page = view.page;
    }
    state.historyFilter = markets.includes(view.historyFilter) ? view.historyFilter : 'all';
    $('#alert-history-details').open = state.tab === 'history' && view.collapsed !== true;
    $('#result-details').open = state.tab === 'status' && view.results === true;
    $('#runtime-diagnostics').open = state.tab === 'status' && view.diagnostics === true;
  }

  function rememberView() {
    const view = { tab: state.tab, market: state.market, scope: board.scope };
    if (board.page) view.page = board.page;
    if (board.details) view.details = true;
    if (state.tab === 'alerts' && !$('#strategies-panel').hidden && !state.alertEditor) view.templates = true;
    if (state.tab === 'history') {
      if (state.historyFilter !== 'all') view.historyFilter = state.historyFilter;
      if (!$('#alert-history-details').open) view.collapsed = true;
    }
    if (state.tab === 'status') {
      if ($('#result-details').open) view.results = true;
      if ($('#runtime-diagnostics').open) view.diagnostics = true;
    }
    const current = window.history.state;
    const keys = Object.keys(view);
    if (current && Object.keys(current).length === keys.length && keys.every(key => current[key] === view[key])) return;
    window.history.replaceState(view, '');
  }

  function mountConfiguration() {
    $('.market-actions').replaceChildren();
    $('#configuration-slot').replaceChildren($('#configuration-template').content.cloneNode(true));
    document.querySelectorAll('.page-heading .subnav').forEach(el => el.remove());
    $('.page-heading').append($('#alert-tabs'), $('#settings-tabs'));
    $('#navigation-slot').replaceChildren($('#configuration-slot .section-nav'));
    $('#status-slot').replaceChildren($('#configuration-slot .status-tools'));
    state.baseline = null;
    state.dirty = false;
    state.conflict = false;
    mountDiagnostics();
    mountBoard(navigate);
    restoreView();
    mountAlertCenter();
    mountDrawers();
    invalidateRuntimeStatus();
    state.statusOffline = false;
    mountWatchlist();
    $('#connections-panel').append($('#named-webhooks'), $('#telegram-section'));
    $('.market-actions').prepend($('#market-switch'));
    mountTelegram();
    mountWebhooks();
    mountExternalLinks(navigate);
    mountBlackFriday();
    mountTemplates();
    mountConditions();
    mountStatusDetails();
    mountSettingsForm();

    function navigate(page) {
      state.tab = page;
      if ($('#page-message').classList.contains('success')) message($('#page-message'), '');
      closeNavigation();
      if (state.tab === 'history') $('#alert-history-details').open = true;
      updateView();
      $('.page-heading h1').focus({ preventScroll: true });
      if (window.scrollY) window.scrollTo(0, 0);
    }
    $('#nav-alerts').addEventListener('click', () => navigate('alerts'));
    $('#nav-settings').addEventListener('click', () => navigate('connections'));
    for (const tab of document.querySelectorAll('[data-tab]')) tab.addEventListener('click', () => navigate(tab.dataset.tab));
    document.querySelectorAll('[data-market-switch]').forEach(button => button.addEventListener('click', () => {
      if (state.market === button.dataset.marketSwitch) return;
      state.market = button.dataset.marketSwitch;
      board.scope = state.market === 'binance' ? 'all' : 'watch';
      board.page = 0;
      board.details = false;
      state.sort = '';
      $('#watch-search').value = '';
      showWatchTools(false);
      updateView();
    }));
    updateView();
    $('#refresh-status').addEventListener('click', () => { syncBoard(true); refreshStatus(); });
    updateFormState();
  }

  function updateView() {
    const active = $(`[data-tab="${state.tab}"]`);
    const inAlerts = Boolean(active.closest('#alert-tabs'));
    const inSettings = Boolean(active.closest('#settings-tabs'));
    $('#alert-tabs').hidden = !inAlerts;
    $('#settings-tabs').hidden = !inSettings;
    const main = inAlerts ? $('#nav-alerts') : inSettings ? $('#nav-settings') : active;
    for (const button of document.querySelectorAll('[data-tab], [data-section]')) {
      if (button === active || button === main) button.setAttribute('aria-current', 'page');
      else button.removeAttribute('aria-current');
      if (button.dataset.tab) document.getElementById(button.getAttribute('aria-controls')).hidden = button !== active;
    }
    if (state.tab !== 'history') $('#alert-history-details').open = false;
    if (state.tab !== 'status') $('#result-details').open = false;
    if (state.tab !== 'status' && $('#runtime-diagnostics').open) {
      $('#runtime-diagnostics').open = false;
      invalidateDiagnostics();
    }
    const picker = $('#market-switch');
    picker.querySelectorAll('[data-market-switch]').forEach(button => {
      button.setAttribute('aria-pressed', String(state.market === button.dataset.marketSwitch));
    });
    picker.hidden = state.tab !== 'monitor';
    for (const market of markets) $(`#${market}-watchlist`).hidden = state.market !== market;
    $('#equity-source-badge').hidden = state.tab !== 'monitor' || state.market !== 'alpaca' || !state.baseline;
    $('#market-source-hint').hidden = state.tab !== 'monitor';
    if (state.market === 'alpaca') $('#market-source-hint').textContent = equityStocks() ? '实时监控使用币安股票公开流的买卖报价中间价，非永续、非 bStocks 代币。收盘和分时仅供查看。' : '股票/ETF：币安 USDT 永续合约实际成交价，非美股现货；可能全天交易，与现货有价差。';
    $('#stock-history-note').hidden = !equityStocks() || state.market !== 'alpaca' || state.tab !== 'monitor';
    if ($('.save-bar')) $('.save-bar').hidden = (!state.dirty && !hasIndependentDrafts() && !state.savingRuntime && !state.conflict);
    $('.page-heading h1').textContent = main.textContent;
    syncBlackFriday();
    $('#watch-messages').dataset.market = state.market;
    renderWatchTable();
    if (state.tab === 'history') renderAlertHistory();
    if (state.tab === 'status') renderResultDetails();
    if (state.tab === 'alerts') renderAlertCenter();
    if (state.tab === 'connections' && state.baseline) renderEndpointCounts();
    rememberView();
  }
