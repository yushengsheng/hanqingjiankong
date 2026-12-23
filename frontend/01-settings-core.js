'use strict';
// GENERATED: edit frontend/*.js in the fixed scripts/build_frontend.py source list.
// See frontend/README.md; regenerate with python3 scripts/build_frontend.py.
(() => {
  const $ = selector => /^#[a-z][\w-]*$/i.test(selector)
    ? document.getElementById(selector.slice(1)) : document.querySelector(selector);
  const state = {
    csrf: '', authenticated: false, epoch: 0, baseline: null, alertEditor: null, alertDrafts: new Map(), templateEditor: null, endpointDirty: false, endpointTests: new Map(),
    get revision() { return this.baseline?.revision ?? ''; },
    pending: '', externalLinks: null,
    get savingRuntime() { return this.pending === 'runtime'; },
    get sectionBusy() { return Boolean(this.pending && !this.savingRuntime); },
    dirty: false, loading: false, conflict: false, strategySerial: 0,
    webhookTesting: false,
    statusTimer: null, statusBusy: false, loggingOut: false, tab: 'monitor', market: 'binance', lastStatus: null, statusGeneration: 0, statusCurrent: false, statusOffline: false, sort: '', sortDirection: 1,
    historyFilter: 'all', recentEvents: [], templateEdits: new Map(), templateEditorInitial: '',
  };
  const markets = ['binance', 'alpaca'];
  const marketLabels = { binance: '数字货币', alpaca: '美股', binance_futures: '币安合约' };
  const equityFutures = () => state.baseline?.equity_source === 'binance_futures';
  const equityStocks = () => state.baseline?.equity_source === 'binance_stocks';

  const alertMutationBlocked = () => !state.baseline || state.pending || state.loading || state.loggingOut || state.conflict || state.webhookTesting;

  function mountSettingsForm() {
    $('#settings-form').addEventListener('submit', saveSettings);
    $('#settings-form').addEventListener('input', event => {
      if (event.target.id === 'watch-search') return;
      if (event.target.setCustomValidity) event.target.setCustomValidity('');
      event.target.removeAttribute('aria-invalid');
      for (const market of markets) {
        if (event.target.id !== `${market}-symbols`) continue;
        const tokens = symbolTokens(event.target.value, market);
        const duplicates = tokens.length - new Set(tokens).size;
        message($(`#${market}-symbol-message`), duplicates ? `已合并重复 ${duplicates} 项；保存时使用规范代码。` : '', 'success');
      }
      updateFormState();
    });
    $('#settings-form').addEventListener('change', updateFormState);
    $('#reload-button').addEventListener('click', () => reloadSettings());
    $('#conflict-reload').addEventListener('click', () => reloadSettings());
  }

  function basePayload() {
    return {
      poll_interval: canonicalDuration($('#poll-interval').value) ?? $('#poll-interval').value,
      dry_run: $('#dry-run').checked,
      default_webhook_id: $('#default-channel').value,
      markets: Object.fromEntries(markets.map(market => [market, { symbols: symbols(market) }]))
    };
  }

  function hasIndependentDrafts() {
    if ([...state.templateEdits.values()].some(edit => edit.dirty) || ($('#template-dialog') && !$('#template-dialog').hidden && templateEditorFingerprint() !== state.templateEditorInitial)) return true;
    if (!state.baseline) return false;
    if (state.endpointDirty || telegramDirty()) return true;
    for (const [key, strategies] of state.alertDrafts) {
      const saved = state.baseline.alerts.find(alert => alertKey(alert.market, alert.symbol) === key)?.strategies || [];
      if (!sameConditions(strategies, saved)) return true;
    }
    if (state.alertEditor) {
      if ($('#save-as-template').checked || !$('#inline-channel').hidden) return true;
      const { market, symbol, example } = state.alertEditor;
      const strategies = readConditions('alert');
      if (example && example === JSON.stringify(strategies)) return false;
      const saved = alertGroup({ market, symbol }).strategies;
      if (!sameConditions(strategies, saved)) return true;
    }
    return false;
  }

  function hasUnsavedChanges() {
    return state.dirty || hasIndependentDrafts() || linkDraftDirty();
  }

  function updateFormState() {
    if (!$('#settings-form')) return;
    const baseline = state.baseline;
    const payload = basePayload();
    const baselinePayload = baseline ? { poll_interval: baseline.poll_interval, dry_run: baseline.dry_run, default_webhook_id: baseline.default_webhook_id, markets: baseline.markets } : null;
    state.dirty = Boolean(baseline && JSON.stringify(payload) !== JSON.stringify(baselinePayload));
    $('#save-button').disabled = !baseline || !state.dirty || state.pending || state.loggingOut || state.loading || state.conflict;
    $('#save-button').textContent = state.savingRuntime ? '正在保存…' : '保存配置';
    $('#save-button').hidden = !state.dirty && !state.savingRuntime;
    $('#settings-fields').disabled = !baseline || state.pending || state.loggingOut || state.loading;
    $('#reload-button').disabled = state.pending || state.loggingOut || state.loading;
    $('#link-fields').disabled = !state.externalLinks || $('#settings-fields').disabled;
    endpointState();
    const drafts = hasIndependentDrafts();
    $('#reload-button').textContent = state.dirty || drafts ? '放弃更改' : '重新载入';
    $('#conflict-reload').disabled = state.pending || state.loggingOut || state.loading;
    $('#conflict-reload').hidden = !state.conflict;
    $('#logout-button').disabled = state.pending || state.loggingOut;
    $('#dirty-label').textContent = state.savingRuntime ? '正在保存，请稍候' : state.conflict ? '配置需要重新载入' : state.dirty ? '有未保存的更改' : baseline ? '配置已同步' : '配置尚未载入';
    $('#mode-warning').hidden = !baseline || $('#dry-run').checked;
    $('.save-bar').hidden = (!state.dirty && !drafts && !state.savingRuntime && !state.conflict);
    for (const market of markets) {
      $(`#${market}-symbol-count`).textContent = String(payload.markets[market].symbols.length);
      $(`#${market}-add-button`).disabled = state.pending || state.loading || state.conflict || state.webhookTesting;
    }
    renderDraftSymbols(payload.markets);
    renderWatchTable();
    updateTelegramState();
    renderSavedRuntime();
    if (state.tab === 'alerts') renderAlertCenter();
    $('#template-fields').disabled = $('#confirm-template-btn').disabled = alertMutationBlocked();
    $('#save-symbol-alerts').disabled = alertMutationBlocked() || !$('#inline-channel').hidden;
    if (!state.dirty && !state.conflict && drafts) $('#dirty-label').textContent = '有独立草稿，请在对应编辑器保存';
    $('#add-template-button').disabled = state.pending || state.loading || state.loggingOut || state.conflict;
  }

  function applySettings(data) {
    const settings = safeSettings(data);
    // Cached evaluations belong to the previous saved rules, even if their windows match.
    acceptSettings(settings, state.revision && state.revision !== settings.revision);
    applyTelegram(settings.telegram);
    applyExternalLinks(data.external_links);
    state.alertDrafts.clear();
    state.alertEditor = null;
    $('#alert-dialog').hidden = true;
    $('#strategies-panel').hidden = true;
    $('#inline-channel-fields').replaceChildren();
    syncDrawers();
    if ($('#template-dialog')) $('#template-dialog').hidden = true;
    $('#app-view .topbar').inert = false;
    $('.status-tools').inert = false;
    $('#settings-form').inert = false;
    $('.section-nav').inert = false;
    $('#market-switch').inert = false;
    state.templateEdits.clear(); state.templateEditor = null; state.templateEditorInitial = '';
    renderEndpoints();
    renderTemplates();
    fillChannelOptions($('#default-channel'), settings.default_webhook_id, '自动选择唯一可用渠道');
    marketLabels.alpaca = equityStocks() ? '币安美股（股票）' : '币安美股永续';
    $('[data-market-switch="alpaca"]').textContent = marketLabels.alpaca;
    $('#equity-source-badge').textContent = equityStocks() ? '币安 · 股票 · USD' : '币安 · USDT 股票/ETF永续';
    $('#alpaca-add-symbol').placeholder = equityFutures() ? 'QQQ / AAPL；QQQUSDT 同义' : '完整代码，如 QQQ、AAPL';
    const stockHint = equityStocks() ? '股票代码如 QQQ、AAPL；支持显式 QQQ/USDT 输入为 QQQ，不自动剥除普通代码的 USDT 后缀。保留点与短横线，大小写及全角同义；逗号、分号、空白或换行分隔，重复合并。' : 'QQQ、qqq、QQQUSDT、QQQ/USDT、QQQ USDT、QQQ-USDT 及全角同义，保存为 QQQ。仅观察币安实际支持的股票/ETF USDT 永续合约，不是美股现货。';
    $('#alpaca-symbols-hint').textContent = stockHint;
    $('#alpaca-watchlist .quick-add .field-hint').textContent = stockHint;
    $('#alpaca-watchlist .batch-tools .field-hint').textContent = stockHint;
    updateView();
    state.conflict = false;
    fillRuntimeSettings(settings);
    updateFormState();
  }

  function fillRuntimeSettings(settings) {
    const interval = $('#poll-interval');
    interval.value = settings.poll_interval;
    interval.parentElement.querySelector('.duration-editor')?.remove();
    enhanceDuration(interval, 'poll_interval');
    $('#dry-run').checked = settings.dry_run;
    for (const market of markets) $(`#${market}-symbols`).value = settings.markets[market].symbols.join('\n');
  }

  function renderSavedRuntime() {
    const summary = $('#runtime-saved-summary');
    const saved = state.baseline;
    const text = saved ? `已保存：${saved.dry_run ? '安全演练' : '正式通知'} · 轮询 ${readableDuration(saved.poll_interval)}` : '保存状态未知';
    if (summary.textContent !== text) summary.textContent = text;
    summary.classList.toggle('warning', saved?.dry_run === false);
  }

  function rejectInput(input, text) {
    if (input) {
      if (input.closest('.watchlist-panel')) {
        state.tab = 'monitor';
        state.market = input.id.startsWith('alpaca-') ? 'alpaca' : 'binance';
        board.scope = 'watch';
        showWatchTools(true);
      }
      else state.tab = input.closest('#runtime-section') ? 'runtime' : 'connections';
      updateView();
      if (input.hidden) {
        input.hidden = false;
        const unit = document.getElementById(`${input.id}-unit`);
        const amount = document.getElementById(`${input.id}-amount`);
        if (unit) unit.value = 'custom';
        if (amount) amount.hidden = true;
      }
      input.setCustomValidity(text);
      input.setAttribute('aria-invalid', 'true');
      const details = input.closest('details');
      if (details) details.open = true;
      input.focus();
      input.reportValidity();
    }
    message($('#save-message'), text, 'error');
    return false;
  }

  function validateForm() {
    const durationHint = '支持大小写、空格、全角及中英文单位；天(d)仅可独立使用，不支持与小时等混合。';
    const interval = seconds($('#poll-interval').value);
    if (!Number.isFinite(interval) || interval < 1 || interval > 3600) return rejectInput($('#poll-interval'), `行情轮询间隔必须在 1s 至 1h 之间，并带有效时长单位。${durationHint}`);
    for (const market of markets) {
      if (symbols(market).length > 100) return rejectInput($(`#${market}-symbols`), `${marketLabels[market]}关注列表最多 100 个标的。`);
      for (const symbol of symbols(market)) {
        if (!/^[A-Z0-9][A-Z0-9.-]{0,31}$/.test(symbol)) return rejectInput($(`#${market}-symbols`), `${marketLabels[market]}标的规范化后须为 1–32 位英文或数字，可含点和短横线；请检查非法字符。`);
      }
    }
    return true;
  }

  async function reloadSettings(ask = true) {
    if (state.pending || state.loggingOut || state.loading) return;
    if (ask && hasUnsavedChanges() && !window.confirm('重新载入会放弃所有未保存更改，包括新填写的凭据。继续吗？')) return;
    const epoch = state.epoch;
    state.loading = true;
    $('#watch-table tbody').replaceChildren();
    $('#retry-settings').disabled = true;
    updateFormState();
    message($('#save-message'), '正在载入配置…');
    try {
      const data = await api('/api/settings');
      if (epoch !== state.epoch) return;
      applySettings(data);
      message($('#save-message'), '已载入服务器配置。', 'success');
      message($('#page-message'), '');
    } catch (error) {
      if (epoch !== state.epoch) return;
      if (error.status === 401) { showLogin('登录已过期，请重新登录。', 'error'); return; }
      message($('#save-message'), error.message, 'error');
      if (!state.baseline) message($('#page-message'), `配置读取失败：${error.message}`, 'error');
    } finally {
      if (epoch === state.epoch) {
        state.loading = false;
        $('#retry-settings').hidden = Boolean(state.baseline);
        $('#retry-settings').disabled = false;
        updateFormState();
      }
    }
  }

  async function saveSettings(event) {
    event.preventDefault();
    if (!state.baseline || !state.dirty || state.pending || state.loading || state.loggingOut || state.conflict) return;
    for (const input of document.querySelectorAll('#settings-form input, #settings-form textarea, #settings-form select')) { input.setCustomValidity(''); input.removeAttribute('aria-invalid'); }
    if (!validateForm()) return;
    const payload = basePayload();
    const telegram = state.baseline.telegram;
    const reminder = telegram?.enabled && telegram.sync_all ? '正式警报也会同步到 Telegram。' : '';
    if (!payload.dry_run && !window.confirm('即将保存正式通知配置。达到阈值时可能发送 Webhook 并触发电话。' + reminder + '修改规则也可能立即重新触发。确认继续？')) return;
    return saveVerified({
      path: '/api/settings', payload, changes: payload, scope: 'runtime', notice: $('#save-message'),
      progress: '正在保存并核对服务器配置…',
      saved(result) {
        fillRuntimeSettings(state.baseline);
        message($('#page-message'), '运行设置保存成功 · 已读回核对。', 'success');
        return typeof result.message === 'string' ? result.message : '配置已保存。';
      },
      failure(error, accepted) {
        if (error.status === 409) return `${error.message} 本地更改仍保留；请重新载入最新配置，避免覆盖他人修改。`;
        if (!state.conflict) return error.message;
        const outcome = accepted ? '服务器已接受保存，但未能核对最新配置。' : '尚不能确认服务器是否已保存。';
        return `${error.message} ${outcome}请重新载入确认，暂不重复提交。`;
      }
    });
  }
